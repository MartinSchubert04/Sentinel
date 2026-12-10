package home

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

// start arma el módulo apuntando al HA falso, con tiempos cortos, y lo arranca.
func start(t *testing.T, f *fakeHA, token string) (*Module, core.Env) {
	t.Helper()
	env := testEnv(t)
	if err := store.Put(env.Settings, "home.url", f.url()); err != nil {
		t.Fatal(err)
	}
	if token != "" {
		env.Settings.SetSecret("home.token", token)
	}
	m := New(env).(*Module)
	m.backoffMin, m.backoffMax, m.pingEvery, m.regDebounce, m.pubDelay = 20*time.Millisecond, 100*time.Millisecond, time.Hour, 20*time.Millisecond, 10*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Start(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return m, env
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no pasó a tiempo: %s", what)
}

func connected(m *Module) func() bool {
	return func() bool { s := m.Status(); return s.State == "connected" && s.Entities > 0 }
}

func entity(m *Module, id string) Entity {
	e, _ := m.Entity(id)
	return e
}

func TestConnectAndModel(t *testing.T) {
	f := newFakeHA(t)
	m, _ := start(t, f, f.token)
	waitFor(t, "conectar", connected(m))

	st := m.Status()
	if st.Version != "2026.11.0" || st.User == nil || st.User.Name != "sentinel" || st.User.IsAdmin || st.Mode != "subscribe_entities" {
		t.Fatalf("estado: %+v", st)
	}
	if len(st.Missing) != 0 || !st.Caps.Areas || !st.Caps.Registry {
		t.Fatalf("no debería faltar nada: %+v", st.Missing)
	}
	e := entity(m, "sensor.living_temp")
	if e.AreaID != "living" || e.DeviceID != "dev_living" || e.Integration != "esphome" || e.Num == nil || *e.Num != 22.5 || e.Unit != "°C" {
		t.Fatalf("entidad: %+v", e)
	}
	if e := entity(m, "sensor.consumo_rest"); e.Integration != "rest" {
		t.Fatalf("la integración sin registro sale de entity/source: %+v", e)
	}
	if e := entity(m, "button.reiniciar"); !e.Hidden {
		t.Fatal("button está oculto por defecto")
	}
	for _, e := range m.Entities(Filter{}) {
		if e.Domain == "button" {
			t.Fatal("las ocultas no se listan")
		}
	}
	if got := m.Entities(Filter{Area: "cocina"}); len(got) != 2 {
		t.Fatalf("cocina: %+v", got)
	}
	if got := m.Entities(Filter{Q: "HELADERA"}); len(got) != 1 {
		t.Fatalf("búsqueda: %+v", got)
	}
	if got := m.Entities(Filter{DeviceClass: "temperature"}); len(got) != 2 {
		t.Fatalf("device_class: %+v", got)
	}
	areas := m.Areas()
	if len(areas) != 2 || areas[0].Name != "Cocina" || areas[1].Floor != "Planta baja" || areas[1].Devices != 1 {
		t.Fatalf("áreas: %+v", areas)
	}
	devs := m.Devices("", "")
	if len(devs) != 3 || devs[0].Name != "Heladera" {
		t.Fatalf("dispositivos: %+v", devs)
	}
}

func TestStateChangedCompressed(t *testing.T) {
	f := newFakeHA(t)
	m, env := start(t, f, f.token)
	waitFor(t, "conectar", connected(m))

	states, stop1 := env.Bus.Subscribe("home.states")
	defer stop1()
	one, stop2 := env.Bus.Subscribe("home.entity.light.cocina")
	defer stop2()

	f.setState("light.cocina", "on", map[string]any{"brightness": 200.0})
	waitFor(t, "luz prendida", func() bool { return entity(m, "light.cocina").State == "on" })
	e := entity(m, "light.cocina")
	if e.Attributes["brightness"] != 200.0 || e.Attributes["friendly_name"] != "Luz cocina" {
		t.Fatalf("atributos después del diff: %+v", e.Attributes)
	}
	got := map[string]bool{}
	timeout := time.After(3 * time.Second)
	for !got["states"] || !got["entity"] {
		select {
		case ev := <-states:
			d := ev.Data.(StatesDelta)
			for _, c := range d.Changed {
				if c.ID == "light.cocina" && c.State == "on" && c.Attributes == nil {
					got["states"] = true
				}
			}
		case ev := <-one:
			if ev.Data.(Entity).State == "on" {
				got["entity"] = true
			}
		case <-timeout:
			t.Fatalf("no llegó al bus: %v", got)
		}
	}
	s := m.Summary()
	if len(s.Recent) == 0 || s.Recent[0].ID != "light.cocina" || s.Recent[0].From != "off" {
		t.Fatalf("último evento: %+v", s.Recent)
	}

	f.remove("light.cocina")
	waitFor(t, "baja", func() bool { _, ok := m.Entity("light.cocina"); return !ok })
}

// HA sin subscribe_entities: get_states + subscribe_events state_changed.
func TestStateChangedFallback(t *testing.T) {
	f := newFakeHA(t)
	f.noSubEnt = true
	m, _ := start(t, f, f.token)
	waitFor(t, "conectar", connected(m))
	if m.Status().Mode != "state_changed" || f.sent("get_states") != 1 {
		t.Fatalf("modo: %q, get_states: %d", m.Status().Mode, f.sent("get_states"))
	}
	f.setState("sensor.living_temp", "23.4", nil)
	waitFor(t, "state_changed", func() bool { e := entity(m, "sensor.living_temp"); return e.Num != nil && *e.Num == 23.4 })
	f.setState("binary_sensor.puerta", "on", nil)
	waitFor(t, "puerta", func() bool { return entity(m, "binary_sensor.puerta").State == "on" })
	if r := m.Summary().Recent; len(r) == 0 || r[0].ID != "binary_sensor.puerta" {
		t.Fatalf("recientes: %+v", r)
	}
	f.remove("binary_sensor.puerta")
	waitFor(t, "baja", func() bool { _, ok := m.Entity("binary_sensor.puerta"); return !ok })
}

func TestReconnect(t *testing.T) {
	f := newFakeHA(t)
	m, _ := start(t, f, f.token)
	waitFor(t, "conectar", connected(m))

	// Mientras está caído, HA borra una entidad y cambia otra: al volver tiene que verse.
	f.dropAll()
	waitFor(t, "darse cuenta del corte", func() bool { return m.Status().State != "connected" || f.connects.Load() >= 2 })
	f.mu.Lock()
	delete(f.states, "sensor.patio_fps")
	s := f.states["light.living"]
	s.S = "off"
	f.states["light.living"] = s
	f.mu.Unlock()
	f.dropAll()
	waitFor(t, "reconectar", func() bool {
		_, still := m.Entity("sensor.patio_fps")
		return m.Status().State == "connected" && !still && entity(m, "light.living").State == "off"
	})
	if f.connects.Load() < 2 {
		t.Fatalf("conexiones: %d", f.connects.Load())
	}
	f.setState("light.cocina", "on", nil)
	waitFor(t, "eventos después de reconectar", func() bool { return entity(m, "light.cocina").State == "on" })
}

func TestReconnectOnSettingChange(t *testing.T) {
	f := newFakeHA(t)
	m, env := start(t, f, "")
	waitFor(t, "sin configurar", func() bool { return m.Status().State == "unconfigured" })
	if m.Status().Configured {
		t.Fatal("sin token no está configurado")
	}
	env.Settings.SetSecret("home.token", f.token)
	waitFor(t, "conectar al cargar el token", connected(m))
	env.Settings.SetSecret("home.token", "")
	waitFor(t, "olvidar al borrar el token", func() bool { s := m.Status(); return s.State == "unconfigured" && s.Entities == 0 })
}

func TestAuthInvalid(t *testing.T) {
	f := newFakeHA(t)
	m, _ := start(t, f, "otro-token")
	waitFor(t, "token rechazado", func() bool { return m.Status().State == "auth_invalid" })
	s := m.Status()
	if !strings.Contains(s.Error, "token") || s.RetryAt == 0 {
		t.Fatalf("estado: %+v", s)
	}
}

// Un usuario sin permiso para algunos comandos: lo que depende de ellos se pierde, el resto anda.
func TestUnauthorizedCommands(t *testing.T) {
	f := newFakeHA(t)
	f.deny("config/area_registry/list", "config/entity_registry/list", "config_entries/get", "history/history_during_period")
	m, _ := start(t, f, f.token)
	waitFor(t, "conectar", connected(m))

	st := m.Status()
	cmds := map[string]Missing{}
	for _, x := range st.Missing {
		cmds[x.Command] = x
	}
	for _, c := range []string{"config/area_registry/list", "config/entity_registry/list", "config_entries/get"} {
		if x, ok := cmds[c]; !ok || x.Reason != "unauthorized" || !x.Admin || x.What == "" {
			t.Fatalf("falta anotar %s: %+v", c, st.Missing)
		}
	}
	if st.Caps.Areas || st.Caps.Registry || st.Caps.Integrations || !st.Caps.Devices {
		t.Fatalf("caps: %+v", st.Caps)
	}
	if len(m.Areas()) != 0 {
		t.Fatal("sin permiso no hay áreas")
	}
	e := entity(m, "sensor.living_temp")
	if e.State != "22.5" || e.DeviceID != "" || e.Integration != "" {
		t.Fatalf("la entidad sigue, sin registro: %+v", e)
	}
	if s := m.Summary(); len(s.Broken) != 0 || s.UnavailN != 2 {
		t.Fatalf("resumen sin registro: %+v", s)
	}

	h := m.History(context.Background(), entity(m, "light.living"), "24h")
	if !strings.Contains(h.Error, "permiso") {
		t.Fatalf("historia sin permiso: %+v", h)
	}
	if c := m.Status().Caps; c.History {
		t.Fatal("la historia sin permiso tiene que quedar anotada")
	}
}

func TestSummary(t *testing.T) {
	f := newFakeHA(t)
	m, env := start(t, f, f.token)
	store.Put(env.Settings, "home.ranges", []string{"temperature=15..30", "sensor.heladera_temp=0..8"})
	waitFor(t, "conectar", connected(m))
	s := m.Summary()
	if len(s.LightsOn) != 1 || s.LightsOn[0].ID != "light.living" || s.Lights != 2 {
		t.Fatalf("luces: %+v", s.LightsOn)
	}
	if len(s.LowBattery) != 1 || s.LowBattery[0].ID != "sensor.living_bateria" {
		t.Fatalf("batería: %+v", s.LowBattery)
	}
	if len(s.OutOfRange) != 1 || s.OutOfRange[0].ID != "sensor.heladera_temp" || s.OutOfRange[0].Rule != "sensor.heladera_temp=0..8" {
		t.Fatalf("fuera de rango (la regla de la entidad gana): %+v", s.OutOfRange)
	}
	if len(s.Unavailable) != 1 || s.Unavailable[0].Domain != "camaras" || s.Unavailable[0].Unavailable != 2 || s.Unavailable[0].Total != 2 {
		t.Fatalf("no disponibles: %+v", s.Unavailable)
	}
	if len(s.Broken) != 1 || s.Broken[0].Domain != "camaras" || s.Broken[0].State != "setup_retry" {
		t.Fatalf("integraciones caídas: %+v", s.Broken)
	}
	if s.Hidden != 1 || s.Entities != 10 || s.Devices != 3 {
		t.Fatalf("cuentas: %d visibles, %d ocultas, %d dispositivos", s.Entities, s.Hidden, s.Devices)
	}
	f.setState("sensor.living_bateria", "80", nil)
	waitFor(t, "batería cargada", func() bool { return len(m.Summary().LowBattery) == 0 })
}

func TestAPI(t *testing.T) {
	f := newFakeHA(t)
	m, _ := start(t, f, f.token)
	waitFor(t, "conectar", connected(m))
	now := float64(time.Now().Unix())
	f.mu.Lock()
	f.history["light.living"] = []map[string]any{{"s": "off", "lu": now - 86400}, {"s": "on", "lu": now - 3600}}
	f.history["sensor.heladera_temp"] = []map[string]any{{"s": "4", "lu": now - 86400}, {"s": "6", "lu": now - 7200}}
	f.mu.Unlock()
	mux := http.NewServeMux()
	m.Routes(mux)
	get := func(path string, into any) int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if into != nil {
			json.Unmarshal(rec.Body.Bytes(), into)
		}
		return rec.Code
	}
	var ents []Entity
	if get("/api/home/entities?domain=light&area=living", &ents); len(ents) != 1 || ents[0].ID != "light.living" {
		t.Fatalf("entities: %+v", ents)
	}
	var d EntityDetail
	if code := get("/api/home/entity/light.living?range=24h", &d); code != 200 || d.History == nil || d.History.Source != "ha" || len(d.History.States) != 2 || d.Area == nil {
		t.Fatalf("detalle %d: %+v", code, d)
	}
	if d.Entity.Attributes["brightness"] != 180.0 {
		t.Fatalf("atributos: %+v", d.Entity.Attributes)
	}
	d = EntityDetail{}
	if get("/api/home/entity/sensor.heladera_temp?range=7d", &d); !d.History.Numeric || len(d.History.Points) < 20 || d.Device == nil || d.Device.Name != "Heladera" {
		t.Fatalf("historia numérica: %+v", d.History)
	}
	if code := get("/api/home/entity/sensor.no_existe", nil); code != 404 {
		t.Fatalf("404: %d", code)
	}
	if code := get("/api/home/entity/light.living?range=1y", nil); code != 400 {
		t.Fatalf("400: %d", code)
	}
	var s Summary
	if get("/api/home/summary", &s); s.Status.State != "connected" || s.Entities == 0 {
		t.Fatalf("summary: %+v", s)
	}
}

func TestOwnHistoryAndPruner(t *testing.T) {
	f := newFakeHA(t)
	m, env := start(t, f, f.token)
	waitFor(t, "conectar", connected(m))
	ctx := context.Background()

	base := time.Now().Truncate(time.Minute).Add(-30 * time.Minute)
	for i := range 30 {
		m.hist.add("sensor.living_temp", 20+float64(i%3), base)
		m.flushMinute(ctx, base.Add(time.Duration(i)*time.Minute))
	}
	st := m.Status()
	if st.Tracked != 5 { // dos temperaturas, humedad, batería y la potencia del sensor REST
		t.Fatalf("seguidas: %d", st.Tracked)
	}
	if !entity(m, "sensor.living_temp").Tracked || entity(m, "light.living").Tracked {
		t.Fatal("marca de seguida")
	}
	var n int
	env.DB.QueryRow(`SELECT COUNT(*) FROM home_minute WHERE entity='sensor.living_temp'`).Scan(&n)
	if n != 30 {
		t.Fatalf("minutos: %d", n)
	}
	var lo, hi float64
	env.DB.QueryRow(`SELECT MIN(lo), MAX(hi) FROM home_hour WHERE entity='sensor.living_temp'`).Scan(&lo, &hi)
	if lo != 20 || hi != 22.5 {
		t.Fatalf("hora: lo %v hi %v", lo, hi)
	}

	// Minutos viejos: la limpieza los borra según home.minute_days.
	old := time.Now().Add(-10*24*time.Hour).Unix() / 60 * 60
	env.DB.Exec(`INSERT INTO home_minute(entity, ts, v, lo, hi) VALUES('sensor.living_temp', ?, 1, 1, 1)`, old)
	m.cleanup(ctx)
	env.DB.QueryRow(`SELECT COUNT(*) FROM home_minute WHERE ts=?`, old).Scan(&n)
	if n != 0 {
		t.Fatal("la limpieza no borró el minuto viejo")
	}

	// El pruner registrado en el presupuesto borra lo más viejo.
	_, sizes, pruners := env.Prune.Parts()
	if sizes["home"] == nil || pruners["home"] == nil {
		t.Fatal("el módulo no registró su pruner")
	}
	var before, after int
	env.DB.QueryRow(`SELECT COUNT(*) FROM home_minute`).Scan(&before)
	var oldest int64
	env.DB.QueryRow(`SELECT MIN(ts) FROM home_minute`).Scan(&oldest)
	if err := pruners["home"](ctx, 1); err != nil {
		t.Fatal(err)
	}
	env.DB.QueryRow(`SELECT COUNT(*) FROM home_minute`).Scan(&after)
	var nowOldest int64
	env.DB.QueryRow(`SELECT MIN(ts) FROM home_minute`).Scan(&nowOldest)
	if after >= before || nowOldest < oldest {
		t.Fatalf("pruner: %d → %d filas, más vieja %d → %d", before, after, oldest, nowOldest)
	}
	// Sin minutos, poda horas.
	env.DB.Exec(`DELETE FROM home_minute`)
	env.DB.QueryRow(`SELECT COUNT(*) FROM home_hour`).Scan(&before)
	pruners["home"](ctx, 1)
	env.DB.QueryRow(`SELECT COUNT(*) FROM home_hour`).Scan(&after)
	if after >= before {
		t.Fatalf("pruner de horas: %d → %d", before, after)
	}

	// La historia de una entidad seguida sale de la base propia si cubre el rango.
	for i := range 30 {
		env.DB.Exec(`INSERT OR REPLACE INTO home_minute(entity, ts, v, lo, hi) VALUES('sensor.living_humedad', ?, 50, 49, 51)`,
			time.Now().Add(-24*time.Hour+5*time.Minute).Add(time.Duration(i)*48*time.Minute).Unix()/60*60)
	}
	h := m.History(ctx, entity(m, "sensor.living_humedad"), "24h")
	if h.Source != "sentinel" || len(h.Points) < 2 || !h.Numeric {
		t.Fatalf("historia propia: %+v", h)
	}
}

func TestResample(t *testing.T) {
	s := []haSample{{0, "10"}, {150, "20"}, {300, "unavailable"}, {450, "30"}}
	pts := resample(s, 0, 600, 300)
	if len(pts) != 2 {
		t.Fatalf("puntos: %+v", pts)
	}
	if pts[0].V != 15 || pts[0].Lo != 10 || pts[0].Hi != 20 {
		t.Fatalf("primer tramo ponderado: %+v", pts[0])
	}
	if pts[1].V != 30 || pts[1].T != 300_000 {
		t.Fatalf("segundo tramo (con hueco): %+v", pts[1])
	}
	if got := resample(nil, 0, 600, 300); len(got) != 0 {
		t.Fatal("sin datos no hay puntos")
	}
}

func TestParseRange(t *testing.T) {
	for in, want := range map[string]bool{"temperature=0..40": true, "sensor.x=..8": true, "sensor.y=-20,5..": true, "x=..": false, "nada": false, "a=b..c": false} {
		if _, ok := parseRange(in); ok != want {
			t.Errorf("%q: %v", in, ok)
		}
	}
	r, _ := parseRange("sensor.y=-20,5..")
	if *r.min != -20.5 || r.max != nil || !r.entity {
		t.Fatalf("%+v", r)
	}
}

func TestWSURL(t *testing.T) {
	for in, want := range map[string]string{
		"http://127.0.0.1:8123":       "ws://127.0.0.1:8123/api/websocket",
		"https://ha.example.ts.net/":  "wss://ha.example.ts.net/api/websocket",
		"http://192.0.2.5:8123/base/": "ws://192.0.2.5:8123/base/api/websocket",
	} {
		if got, err := wsURL(in); err != nil || got != want {
			t.Errorf("%s → %s (%v)", in, got, err)
		}
	}
	if _, err := wsURL("ftp://x"); err == nil {
		t.Error("ftp no es válido")
	}
}

// Si al usuario le sacan un permiso, al reconectar no quedan los datos viejos de ese registro.
func TestPermissionRevoked(t *testing.T) {
	f := newFakeHA(t)
	m, _ := start(t, f, f.token)
	waitFor(t, "conectar", connected(m))
	if entity(m, "sensor.living_temp").DeviceID == "" || len(m.Summary().Broken) != 1 {
		t.Fatal("arranca con registro")
	}
	f.deny("config/entity_registry/list", "config_entries/get")
	f.dropAll()
	waitFor(t, "reconectar sin registro", func() bool {
		return m.Status().State == "connected" && !m.Status().Caps.Registry && entity(m, "sensor.living_temp").DeviceID == ""
	})
	if len(m.Summary().Broken) != 0 {
		t.Fatal("quedaron las integraciones de la conexión anterior")
	}
}
