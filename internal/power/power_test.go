package power

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/server"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

type nopLog struct{}

func (nopLog) Log(level, module, msg string, kv ...any) {}

func testEnv(t *testing.T) core.Env {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "sentinel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	st, err := server.OpenSettings(db, dir)
	if err != nil {
		t.Fatal(err)
	}
	return core.Env{DB: db, Bus: core.NewBus(), Settings: st, DataDir: dir, Log: nopLog{}, Prune: core.NewBudget()}
}

// oldConsumo arma una carpeta de consumo-pc sintética (valores inventados).
func oldConsumo(t *testing.T) string {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "data"), 0o755)
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"puerto":8787,"intervalo_seg":5,"retencion_minutos_dias":30,
		"hosts_permitidos":["srv","srv.example.ts.net","host.docker.internal"],"escuchar":["192.0.2.1"]}`), 0o644)
	os.WriteFile(filepath.Join(dir, "tuya.json"), []byte(`{"device_id":"dev-main","local_key":"0123456789abcdef","ip":"192.0.2.10","version":"3.5",
		"otros":[{"nombre":"PC main","device_id":"dev-pc","local_key":"fedcba9876543210","ip":"192.0.2.11","version":"3.4"}]}`), 0o600)
	db, err := store.Open(filepath.Join(dir, "data", "consumo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cols := `(ts INTEGER PRIMARY KEY, n INTEGER, cpu REAL, ram REAL, gpu REAL, gpu_temp REAL,
		cpu_w REAL, gpu_w REAL, wall_w REAL, wh REAL, rx REAL, tx REAL) WITHOUT ROWID`
	for _, tb := range []string{"minute", "hour", "minute_pc_main", "hour_pc_main"} {
		if _, err := db.Exec(`CREATE TABLE ` + tb + cols); err != nil {
			t.Fatal(err)
		}
	}
	base := int64(1_764_000_000) / 3600 * 3600
	for i := range int64(120) {
		ts := base + i*60
		db.Exec(`INSERT INTO minute VALUES(?,12,10,50,5,40,15,20,60,1,0,0)`, ts)
		db.Exec(`INSERT INTO minute_pc_main VALUES(?,12,0,0,0,0,0,0,120,2,0,0)`, ts)
	}
	for i := range int64(2) {
		db.Exec(`INSERT INTO hour VALUES(?,720,10,50,5,40,15,20,60,60,0,0)`, base+i*3600)
		db.Exec(`INSERT INTO hour_pc_main VALUES(?,720,0,0,0,0,0,0,120,120,0,0)`, base+i*3600)
	}
	return dir
}

func TestImportConsumo(t *testing.T) {
	env := testEnv(t)
	dir := oldConsumo(t)
	var stats ImportStats
	var err error
	for range 2 { // idempotente
		if stats, err = Import(env.DB, env.Settings, dir); err != nil {
			t.Fatal(err)
		}
	}
	if fmt.Sprint(stats.Plugs) != "[server pc_main]" || stats.Keys != 2 || stats.ListenIPs != 1 {
		t.Errorf("stats %+v", stats)
	}
	// La segunda vez no hay filas nuevas.
	for k, n := range stats.Rows {
		if n != 0 {
			t.Errorf("%s: %d filas nuevas en la segunda pasada", k, n)
		}
	}
	count := func(q string) (n int) { env.DB.QueryRow(q).Scan(&n); return }
	if n := count(`SELECT COUNT(*) FROM power_minute WHERE device='server'`); n != 120 {
		t.Errorf("minutos server: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM power_hour WHERE device='pc_main' AND cpu_w IS NULL`); n != 2 {
		t.Errorf("horas pc_main sin cpu_w: %d", n)
	}
	m := New(env).(*Module)
	plugs := m.loadPlugs()
	if len(plugs) != 2 || plugs[0].HostID != "server" || plugs[1].ID != "pc_main" || plugs[1].Version != "3.4" {
		t.Errorf("plugs %+v", plugs)
	}
	if k, _ := env.Settings.Secret(keySecret("pc_main")); k != "fedcba9876543210" {
		t.Error("falta la local_key de pc_main")
	}
	if hs := store.List(env.Settings, "core.allowed_hosts"); len(hs) != 3 {
		t.Errorf("allowed_hosts %v", hs)
	}
	if store.Duration(env.Settings, "power.interval", 0) != 5*time.Second {
		t.Error("power.interval")
	}
	// La API no muestra la clave.
	mux := http.NewServeMux()
	m.Routes(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/power/plugs", nil))
	if b := w.Body.String(); strings.Contains(b, "0123456789abcdef") || !strings.Contains(b, `"has_key":true`) {
		t.Errorf("plugs: %s", b)
	}
	got := m.energyKWh(time.Unix(1_764_000_000/3600*3600, 0), time.Unix(1_764_000_000/3600*3600+7200, 0))
	if got["server"] != 0.12 || got["pc_main"] != 0.24 {
		t.Errorf("energía %v", got)
	}
}

func TestRecordHistorySummary(t *testing.T) {
	env := testEnv(t)
	m := New(env).(*Module)
	now := time.Now().Truncate(time.Hour).Add(10 * time.Minute)
	m.now = func() time.Time { return now }
	core.Hooks.PriceKWh = func(time.Time) (float64, bool) { return 100, true }
	defer func() { core.Hooks.PriceKWh = nil }()
	p := Plug{ID: "server", Name: "Server", HostID: "server"}
	m.plugs = []Plug{p}
	cpu := 20.0
	m.takeHost(core.Event{Topic: "hosts.live.server", TS: now.UnixMilli(), Data: map[string]any{"online": true,
		"metrics": core.HostMetrics{CPUW: &cpu, GPU: &core.GPUMetrics{PowerW: 10}}}})
	m.takeHost(core.Event{Topic: "hosts.detail.server", Data: map[string]any{}})
	iv := 5 * time.Second
	for i := range 24 { // dos minutos a 60 W
		m.now = func() time.Time { return now.Add(time.Duration(i) * iv) }
		m.record(p, 60, true, m.now(), 5, iv)
	}
	m.record(p, 0.5, true, now.Add(2*time.Minute), 5, iv) // apagado: no suma
	m.flushAll()
	l := m.live()
	if l.Devices[0].State != "off" || l.TotalW != 0.5 {
		t.Errorf("live %+v", l)
	}
	var n int
	var wh, cw float64
	env.DB.QueryRow(`SELECT SUM(n), SUM(wh), MAX(cpu_w) FROM power_minute`).Scan(&n, &wh, &cw)
	if n != 24 || wh < 1.99 || wh > 2.01 || cw != 20 {
		t.Errorf("minutos: n=%d wh=%v cpu_w=%v", n, wh, cw)
	}
	pts, err := m.history(context.Background(), "", "24h")
	if err != nil || len(pts) == 0 || pts[0].W != 60 || pts[0].Cost == nil || *pts[0].GPUW != 10 {
		t.Fatalf("history %+v %v", pts, err)
	}
	// 15m: un punto por minuto, para arrancar el gráfico en vivo.
	m.now = func() time.Time { return now.Add(3 * time.Minute) }
	if pts, err := m.history(context.Background(), "", "15m"); err != nil || len(pts) != 2 || pts[0].W != 60 || pts[1].T-pts[0].T != 60 {
		t.Errorf("15m: %+v %v", pts, err)
	}
	for _, r := range []string{"7d", "30d", "12m"} {
		if pts, err := m.history(context.Background(), "server", r); err != nil || len(pts) != 1 {
			t.Errorf("%s: %+v %v", r, pts, err)
		}
	}
	// 12m trae también la potencia promedio (no solo energía y costo).
	if pts, _ := m.history(context.Background(), "server", "12m"); len(pts) != 1 || pts[0].W != 60 || pts[0].CPUW == nil || *pts[0].CPUW != 20 || *pts[0].GPUW != 10 {
		t.Errorf("12m sin potencia: %+v", pts)
	}
	// La potencia del enchufe por equipo (core.Hooks.HostPower), de minutos y de horas.
	if err := m.savePlugs([]Plug{p}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []int64{600, 86400} {
		hp, err := m.hostPower(context.Background(), "server", now.Unix()-86400, step)
		if err != nil || len(hp) != 1 {
			t.Fatalf("hostPower %d: %+v %v", step, hp, err)
		}
		for _, a := range hp {
			if a.W != 60 || a.CPUW == nil || *a.CPUW != 20 {
				t.Errorf("hostPower %d: %+v", step, a)
			}
		}
	}
	if hp, _ := m.hostPower(context.Background(), "otro", 0, 3600); hp != nil {
		t.Errorf("equipo sin enchufe: %+v", hp)
	}
	if _, err := m.history(context.Background(), "", "1x"); err == nil {
		t.Error("rango inválido")
	}
	s, err := m.summary(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(s)
	if s.Today.Total.KWh < 0.00199 || s.Today.Total.Cost == nil || *s.Today.Total.Cost < 0.199 {
		t.Errorf("summary %s", b)
	}
	core.Hooks.PriceKWh = nil
	s, _ = m.summary(context.Background())
	if s.Today.Total.Cost != nil || s.Forecast.Cost != nil {
		t.Error("sin precio el costo es null")
	}
	if err := m.prune(context.Background(), 1<<20); err != nil {
		t.Fatal(err)
	}
}

func TestPlugCRUD(t *testing.T) {
	env := testEnv(t)
	m := New(env).(*Module)
	mux := http.NewServeMux()
	m.Routes(mux)
	do := func(method, url, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, url, strings.NewReader(body)))
		return w
	}
	if w := do("POST", "/api/power/plugs", `{"name":"Aire Acondicionado","device_id":"d1","ip":"192.0.2.20","local_key":"0123456789abcdef"}`); w.Code != 201 || !strings.Contains(w.Body.String(), `"id":"aire_acondicionado"`) {
		t.Fatalf("alta: %d %s", w.Code, w.Body)
	}
	for _, bad := range []string{`{"name":""}`, `{"name":"x","ip":"nope"}`, `{"name":"x","local_key":"corta"}`, `{"name":"x","version":"3.3"}`, `{"name":"Aire acondicionado"}`} {
		if w := do("POST", "/api/power/plugs", bad); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if w := do("PUT", "/api/power/plugs/aire_acondicionado", `{"name":"AC","device_id":"d1","ip":"192.0.2.21","host_id":""}`); w.Code != 200 {
		t.Fatalf("edición: %d %s", w.Code, w.Body)
	}
	if k, ok := env.Settings.Secret(keySecret("aire_acondicionado")); !ok || k != "0123456789abcdef" {
		t.Error("editar sin local_key no la borra")
	}
	if w := do("PUT", "/api/power/plugs/nada", `{"name":"x"}`); w.Code != 404 {
		t.Errorf("editar inexistente: %d", w.Code)
	}
	if w := do("DELETE", "/api/power/plugs/aire_acondicionado", ""); w.Code != 200 {
		t.Errorf("baja: %d", w.Code)
	}
	if _, ok := env.Settings.Secret(keySecret("aire_acondicionado")); ok {
		t.Error("la baja borra la clave")
	}
}

// view=power: la potencia por tiempo en 30d (cada 2 h) y 12m (por día), de power_hour.
func TestPowerSeries(t *testing.T) {
	env := testEnv(t)
	m := New(env).(*Module)
	base := startOfDay(time.Now().AddDate(0, 0, -3))
	m.now = func() time.Time { return base.Add(3*24*time.Hour + 5*time.Hour) }
	core.Hooks.PriceKWh = func(time.Time) (float64, bool) { return 100, true }
	defer func() { core.Hooks.PriceKWh = nil }()
	ins := func(dev string, h int64, w float64, cpu any) {
		ts := base.Unix() + h*3600
		if _, err := env.DB.Exec(`INSERT INTO power_hour VALUES(?,?,720,?,?,NULL,?)`, dev, ts, w, cpu, w); err != nil {
			t.Fatal(err)
		}
	}
	ins("a", 0, 100, 30.0)
	ins("b", 0, 50, nil)
	ins("a", 1, 200, nil)
	ins("a", 2, 10, nil)
	ins("a", 30, 40, 20.0) // el día siguiente

	pts, err := m.powerHistory(context.Background(), "", "30d")
	if err != nil || len(pts) != 3 {
		t.Fatalf("30d: %+v %v", pts, err)
	}
	p := pts[0]
	if p.T != base.Unix() || p.W != 175 || *p.WMax != 200 || *p.CPUW != 30 || p.GPUW != nil || p.KWh != 0.35 || p.Cost == nil || *p.Cost != 35 {
		t.Errorf("30d primer bucket: %+v", p)
	}
	if pts[1].T-pts[0].T != 7200 || pts[1].W != 10 || pts[1].CPUW != nil {
		t.Errorf("30d segundo bucket: %+v", pts[1])
	}
	pts, err = m.powerHistory(context.Background(), "", "12m")
	if err != nil || len(pts) != 2 || pts[0].T != base.Unix() || pts[0].W != 120 || *pts[0].WMax != 200 || pts[1].T != base.Unix()+86400 {
		t.Fatalf("12m: %+v %v", pts, err)
	}
	// Un enchufe solo.
	if pts, _ := m.powerHistory(context.Background(), "b", "12m"); len(pts) != 1 || pts[0].W != 50 {
		t.Errorf("12m de b: %+v", pts)
	}
	// La energía es la misma que la de las barras.
	days, _ := m.history(context.Background(), "", "30d")
	if len(days) != 2 || days[0].KWh != 0.36 {
		t.Errorf("30d por día: %+v", days)
	}

	mux := http.NewServeMux()
	m.Routes(mux)
	get := func(url string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
		return w
	}
	if w := get("/api/power/history?range=12m&view=power"); w.Code != 200 || !strings.Contains(w.Body.String(), `"w_max":200`) || !strings.Contains(w.Body.String(), `"view":"power"`) {
		t.Errorf("view=power: %d %s", w.Code, w.Body)
	}
	if w := get("/api/power/history?range=12m"); w.Code != 200 || strings.Contains(w.Body.String(), "w_max") || !strings.Contains(w.Body.String(), `"l":`) {
		t.Errorf("sin view no cambia: %d %s", w.Code, w.Body)
	}
	if w := get("/api/power/history?range=12m&view=x"); w.Code != 400 {
		t.Errorf("view inválido: %d", w.Code)
	}
}
