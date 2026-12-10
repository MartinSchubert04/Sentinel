package alerts

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/server"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

type nopLog struct{}

func (nopLog) Log(level, module, msg string, kv ...any) {}

// harness es el módulo con reloj falso, base en una carpeta temporal y lo que entra a Logs.
type harness struct {
	t     *testing.T
	m     *Module
	env   core.Env
	clk   time.Time
	mu    sync.Mutex
	lines []core.LogLine
}

func newHarness(t *testing.T) *harness {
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
	h := &harness{t: t, clk: time.Date(2026, 12, 10, 14, 0, 0, 0, time.Local)}
	h.env = core.Env{DB: db, Bus: core.NewBus(), Settings: st, DataDir: dir, Log: nopLog{}, Prune: core.NewBudget(),
		Ingest: func(l []core.LogLine) { h.mu.Lock(); h.lines = append(h.lines, l...); h.mu.Unlock() }}
	h.reopen()
	return h
}

// reopen crea el módulo de nuevo sobre la misma base (como un reinicio).
func (h *harness) reopen() {
	h.m = New(h.env).(*Module)
	if h.m.err != nil {
		h.t.Fatal(h.m.err)
	}
	h.m.now = func() time.Time { return h.clk }
	h.m.started = h.clk.Add(-time.Hour) // sin el margen del arranque
}

func (h *harness) set(key string, v any) {
	if err := store.Put(h.env.Settings, key, v); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) advance(d time.Duration) { h.clk = h.clk.Add(d) }

func (h *harness) event(topic string, data any) { h.m.take(core.Event{Topic: topic, Data: data}) }

// host publica un hosts.live con lo mínimo.
func (h *harness) host(id string, cpu float64) {
	h.event("hosts.live."+id, map[string]any{"id": id, "name": id, "online": true, "last_seen": h.clk.Unix(), "interval": 10,
		"cpu": cpu, "ram": 40, "metrics": map[string]any{"disk_used": 10, "disk_total": 100}})
}

func (h *harness) active() []Alert { return h.m.activeList().Alerts }

func (h *harness) notices() []notice {
	var out []notice
	for {
		select {
		case n := <-h.m.notify.ch:
			out = append(out, n)
		default:
			return out
		}
	}
}

// onlyRule deja prendida solo una regla.
func (h *harness) onlyRule(id string) {
	for i := range h.m.rules {
		h.m.rules[i].Enabled = h.m.rules[i].ID == id
	}
}

func TestForThenFire(t *testing.T) {
	h := newHarness(t)
	h.onlyRule("host_cpu") // 90 % durante 10 min
	h.host("hub", 97)
	h.m.evaluate()
	if len(h.active()) != 0 {
		t.Fatal("no tiene que disparar antes del \"para\"")
	}
	h.advance(9 * time.Minute)
	h.host("hub", 95)
	h.m.evaluate()
	if len(h.active()) != 0 {
		t.Fatal("todavía no pasaron 10 minutos")
	}
	h.advance(time.Minute)
	h.host("hub", 96)
	h.m.evaluate()
	a := h.active()
	if len(a) != 1 || a[0].Title != "CPU alta en hub" || a[0].Text != "96 %" || a[0].Limit != "90 %" || a[0].State != "firing" {
		t.Fatalf("alerta: %+v", a)
	}
	if n := h.notices(); len(n) != 1 || n[0].Resolved {
		t.Fatalf("aviso: %+v", n)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.lines) != 1 || h.lines[0].Source != "sentinel" || h.lines[0].Unit != "alerts" || h.lines[0].Level != "warn" ||
		!strings.HasPrefix(h.lines[0].Msg, "Firing: CPU alta en hub") {
		t.Fatalf("línea de log: %+v", h.lines)
	}
}

func TestForResetsWhenItDrops(t *testing.T) {
	h := newHarness(t)
	h.onlyRule("host_cpu")
	h.host("hub", 97)
	h.m.evaluate()
	h.advance(6 * time.Minute)
	h.host("hub", 50) // bajó: el "para" vuelve a empezar
	h.m.evaluate()
	h.advance(6 * time.Minute)
	h.host("hub", 97)
	h.m.evaluate()
	if len(h.active()) != 0 {
		t.Fatal("el \"para\" tenía que reiniciarse")
	}
}

func TestHysteresisAndResolve(t *testing.T) {
	h := newHarness(t)
	h.onlyRule("host_cpu") // se resuelve debajo de 80 (10 puntos de histéresis)
	h.m.rules[1].For = 0
	h.set("alerts.resolve_after", 60)
	h.host("hub", 95)
	h.m.evaluate()
	if len(h.active()) != 1 {
		t.Fatal("tenía que disparar")
	}
	// Debajo del umbral pero dentro de la histéresis: sigue abierta aunque pase el tiempo.
	for range 5 {
		h.advance(time.Minute)
		h.host("hub", 85)
		h.m.evaluate()
	}
	if a := h.active(); len(a) != 1 || a[0].Text != "85 %" {
		t.Fatalf("no tenía que resolverse: %+v", a)
	}
	// Debajo de la histéresis: se resuelve después de resolve_after, no antes.
	h.host("hub", 70)
	h.m.evaluate()
	h.advance(30 * time.Second)
	h.host("hub", 70)
	h.m.evaluate()
	if len(h.active()) != 1 {
		t.Fatal("se resolvió antes de resolve_after")
	}
	h.advance(31 * time.Second)
	h.host("hub", 70)
	h.m.evaluate()
	if len(h.active()) != 0 {
		t.Fatal("tenía que resolverse")
	}
	ns := h.notices()
	if len(ns) != 2 || !ns[1].Resolved || ns[1].Alert.Ended == 0 {
		t.Fatalf("avisos: %+v", ns)
	}
	hist, err := h.m.history(context.Background(), historyFilter{Limit: 10})
	if err != nil || len(hist) != 1 || hist[0].State != "resolved" || hist[0].Text != "70 %" {
		t.Fatalf("historial: %+v %v", hist, err)
	}
	// Vuelve a pasar el umbral: alerta nueva (otra fila del historial).
	h.host("hub", 99)
	h.m.evaluate()
	if a := h.active(); len(a) != 1 || a[0].ID == hist[0].ID {
		t.Fatalf("tenía que ser una alerta nueva: %+v", a)
	}
}

func TestSilenceAndAck(t *testing.T) {
	h := newHarness(t)
	h.onlyRule("host_offline") // 5 min
	h.event("hosts.live.nas", map[string]any{"id": "nas", "name": "NAS", "online": false, "last_seen": h.clk.Add(-time.Hour).Unix(), "interval": 10})
	h.m.evaluate()
	a := h.active()
	if len(a) != 1 || a[0].Title != "Host NAS offline" || a[0].Severity != "crit" {
		t.Fatalf("el \"para\" cuenta desde el último dato: %+v", a)
	}
	if n := h.notices(); len(n) != 1 {
		t.Fatalf("aviso: %+v", n)
	}

	// Silenciar no corta la alerta; reconocer tampoco.
	v, err := h.m.Silence(a[0].ID, 60, false)
	if err != nil || v.State != "silenced" || v.SilencedUntil != h.clk.Add(time.Hour).UnixMilli() {
		t.Fatalf("silencio: %+v %v", v, err)
	}
	if ev := h.m.activeList(); ev.Total != 1 || ev.Counts["crit"] != 0 || ev.Top != "" {
		t.Fatalf("una silenciada no cuenta para la barra: %+v", ev)
	}
	if _, err := h.m.Ack(a[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.Silence(999, 60, false); err != errNoAlert {
		t.Fatal("silenciar una que no existe es un error")
	}
	// Se reinicia: alerta, silencio y reconocimiento siguen.
	h.reopen()
	if a := h.active(); len(a) != 1 || a[0].State != "silenced" || a[0].AckedAt == 0 {
		t.Fatalf("después de reiniciar: %+v", a)
	}
	h.event("hosts.live.nas", map[string]any{"id": "nas", "name": "NAS", "online": false, "last_seen": h.clk.Add(-time.Hour).Unix(), "interval": 10})
	h.m.evaluate()
	if n := h.notices(); len(n) != 0 {
		t.Fatalf("no tiene que avisar de nuevo después de reiniciar: %+v", n)
	}
}

func TestSilencedNeverNotifiedUntilItEnds(t *testing.T) {
	h := newHarness(t)
	h.onlyRule("host_cpu")
	h.m.rules[1].For = 600
	h.host("hub", 97)
	h.m.evaluate() // pendiente
	h.advance(10 * time.Minute)
	h.host("hub", 97)
	// Dispara y, antes de que salga el aviso (en la misma evaluación), queda silenciada hasta
	// que se resuelva: se prueba silenciando la clave antes.
	h.m.silence["host_cpu|hub"] = silence{UntilResolved: true}
	h.m.evaluate()
	if a := h.active(); len(a) != 1 || a[0].State != "silenced" || a[0].SilencedResolve != true {
		t.Fatalf("silenciada: %+v", a)
	}
	if n := h.notices(); len(n) != 0 {
		t.Fatalf("silenciada no avisa: %+v", n)
	}
	// Se resuelve: el silencio "hasta que se resuelva" se va y no se avisa que se resolvió.
	h.host("hub", 10)
	h.set("alerts.resolve_after", 0)
	h.m.evaluate()
	if len(h.active()) != 0 || len(h.m.silence) != 0 {
		t.Fatalf("tenía que resolverse y olvidar el silencio: %+v", h.m.silence)
	}
	if n := h.notices(); len(n) != 0 {
		t.Fatalf("de lo que no se avisó no se avisa que se resolvió: %+v", n)
	}
}

func TestSilenceEndsThenNotifies(t *testing.T) {
	h := newHarness(t)
	h.onlyRule("host_cpu")
	h.m.rules[1].For = 0
	h.m.silence["host_cpu|hub"] = silence{Until: h.clk.Add(time.Hour).UnixMilli()}
	h.host("hub", 97)
	h.m.evaluate()
	if n := h.notices(); len(n) != 0 {
		t.Fatalf("silenciada: %+v", n)
	}
	h.advance(61 * time.Minute)
	h.host("hub", 97)
	h.m.evaluate()
	if n := h.notices(); len(n) != 1 {
		t.Fatalf("terminó el silencio y sigue: tiene que avisar: %+v", n)
	}
}

func TestRuleOffResolves(t *testing.T) {
	h := newHarness(t)
	h.onlyRule("host_cpu")
	h.m.rules[1].For = 0
	h.host("hub", 97)
	h.m.evaluate()
	h.m.rules[1].Enabled = false
	h.m.evaluate()
	if len(h.active()) != 0 {
		t.Fatal("apagar la regla resuelve sus alertas")
	}
	if !strings.Contains(h.lines[len(h.lines)-1].Msg, "la regla se apagó") {
		t.Fatalf("log: %+v", h.lines)
	}
}

func TestAppStopped(t *testing.T) {
	h := newHarness(t)
	h.onlyRule("app_stopped")
	h.m.rules[5].For = 0
	h.m.rules[5].Exclude = []string{"frig*"}
	h.event("apps.states", []map[string]any{
		{"id": "web", "name": "Web", "kind": "docker", "state": "running"},
		{"id": "frigate", "name": "Frigate", "kind": "docker", "state": "stopped"},
		{"id": "stack", "name": "Stack", "kind": "docker", "state": "running", "parts": []map[string]any{{"name": "db", "state": "running"}, {"name": "api", "state": "running"}}},
	})
	h.m.evaluate()
	h.event("apps.states", []map[string]any{
		{"id": "web", "name": "Web", "kind": "docker", "state": "stopped"},
		{"id": "frigate", "name": "Frigate", "kind": "docker", "state": "stopped"},
		{"id": "stack", "name": "Stack", "kind": "docker", "state": "running", "parts": []map[string]any{{"name": "db", "state": "running"}, {"name": "api", "state": "restarting"}}},
	})
	h.m.evaluate()
	titles := map[string]string{}
	for _, a := range h.active() {
		titles[a.Title] = a.Text
	}
	if len(titles) != 2 || titles["Web parada"] != "stopped" || titles["Container api de Stack parado"] != "restarting" {
		t.Fatalf("alertas: %+v", titles)
	}
	// Lo visto andando sobrevive a un reinicio; una app que desaparece avisa "ya no aparece".
	h.reopen()
	h.onlyRule("app_stopped")
	h.m.rules[5].For = 0
	h.event("apps.states", []map[string]any{})
	h.m.evaluate()
	n := 0
	for _, a := range h.active() {
		if a.Text == "ya no aparece" {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("las tres partes que andaban ya no aparecen: %+v", h.active())
	}
}

// Una app oculta en Apps no avisa: ni parada ni cuando después se borra (llega como id oculto
// sin estado).
func TestAppHidden(t *testing.T) {
	h := newHarness(t)
	h.onlyRule("app_stopped")
	h.m.rules[5].For = 0
	h.event("apps.states", []map[string]any{
		{"id": "mon", "name": "Mon", "kind": "docker", "state": "running", "parts": []map[string]any{{"name": "a", "state": "running"}, {"name": "b", "state": "running"}}},
		{"id": "dash", "name": "Dash", "kind": "docker", "state": "running"},
	})
	h.m.evaluate()
	// Se paran: avisan.
	h.event("apps.states", []map[string]any{
		{"id": "mon", "name": "Mon", "kind": "docker", "state": "stopped", "parts": []map[string]any{{"name": "a", "state": "stopped"}, {"name": "b", "state": "stopped"}}},
		{"id": "dash", "name": "Dash", "kind": "docker", "state": "stopped"},
	})
	h.m.evaluate()
	if n := len(h.active()); n != 3 {
		t.Fatalf("tenían que avisar las tres: %+v", h.active())
	}
	// Se ocultan y se borran los contenedores: dejan de avisar (se resuelven pasado
	// alerts.resolve_after, como cualquier recurso que ya no está).
	h.event("apps.states", []map[string]any{
		{"id": "mon", "hidden": true},
		{"id": "dash", "hidden": true},
	})
	h.m.evaluate()
	h.advance(2 * time.Minute)
	h.m.evaluate()
	if a := h.active(); len(a) != 0 {
		t.Fatalf("ocultas no avisan: %+v", a)
	}
	if len(h.m.w.appSeen) != 0 {
		t.Fatalf("las ocultas se olvidan: %+v", h.m.w.appSeen)
	}
}

func TestHomeRules(t *testing.T) {
	h := newHarness(t)
	for i := range h.m.rules {
		h.m.rules[i].For = 0
		h.m.rules[i].Enabled = strings.HasPrefix(h.m.rules[i].ID, "ha_")
	}
	health := func(state string, unav ...string) map[string]any {
		u := []map[string]any{}
		for _, id := range unav {
			u = append(u, map[string]any{"id": id, "name": id})
		}
		return map[string]any{"configured": true, "state": state, "since": h.clk.UnixMilli(), "unavailable": u,
			"low_battery": []map[string]any{{"id": "sensor.puerta_bat", "name": "Puerta", "num": 9}}, "battery_low": 20,
			"integrations_failed": []map[string]any{{"domain": "zha", "name": "Zigbee", "title": "Coordinador", "state": "setup_retry"}}}
	}
	h.event("home.health", health("connected", "camera.vieja"))
	h.m.evaluate()
	got := map[string]bool{}
	for _, a := range h.active() {
		got[a.Title] = true
	}
	if len(got) != 2 || !got["Batería baja: Puerta"] || !got["Integración Zigbee (Coordinador) caída"] {
		t.Fatalf("la que ya estaba no disponible al conectarse no avisa: %+v", got)
	}
	h.event("home.health", health("connected", "camera.vieja", "sensor.nuevo"))
	h.m.evaluate()
	if a := h.active(); len(a) != 3 {
		t.Fatalf("la nueva no disponible avisa: %+v", a)
	}
	// HA se desconecta: avisa eso y lo demás queda como está (no se sabe).
	h.event("home.health", health("error"))
	h.m.evaluate()
	got = map[string]bool{}
	for _, a := range h.active() {
		got[a.Title] = true
	}
	if len(got) != 4 || !got["Home Assistant offline"] {
		t.Fatalf("desconectado: %+v", got)
	}
}

func TestSubsidyAndPower(t *testing.T) {
	h := newHarness(t)
	for i := range h.m.rules {
		h.m.rules[i].For = 0
		h.m.rules[i].Enabled = h.m.rules[i].ID == "subsidy_cap" || h.m.rules[i].ID == "house_power" || h.m.rules[i].ID == "plug_no_response"
	}
	h.event("billing.subsidy", map[string]any{"from": "2026-11-20", "to": "2027-01-19", "kwh_projected": 420,
		"subsidy": map[string]any{"cap_kwh": 350, "will_pass": true, "cap_date": "2026-12-23"}})
	h.event("power.live", map[string]any{"total_w": 3400, "devices": []map[string]any{
		{"id": "heladera", "name": "Heladera", "state": "no_response"}, {"id": "tele", "name": "Tele", "state": "ok", "w": 90}}})
	h.m.evaluate()
	got := map[string]string{}
	for _, a := range h.active() {
		got[a.Title] = a.Text + " / " + a.Limit
	}
	if got["Vas a pasar el tope del subsidio el 23/12"] != "proyección 420 kWh / tope 350 kWh" ||
		got["Consumo alto de la casa"] != "3.400 W / 3.000 W" || got["Enchufe Heladera offline"] == "" || len(got) != 3 {
		t.Fatalf("alertas: %+v", got)
	}
}

func TestLogRuleCounting(t *testing.T) {
	c := newLogCounter()
	now := time.Unix(1_000_000, 0)
	tail := func(v any) []byte { b, _ := json.Marshal(v); return b }
	c.takeTail(now, tail(map[string]any{"lines": []map[string]any{
		{"id": 1, "source": "journald", "unit": "nginx"},
		{"id": 2, "source": "sentinel", "unit": "alerts"}, // las alertas mismas no cuentan
		{"id": 3, "source": "docker", "unit": "nginx", "repeat": 3},
	}, "skipped": 2}))
	if n := c.count(now, 300); n != 6 {
		t.Fatalf("1 + 3 repetidas + 2 que no entraron = 6, dio %d", n)
	}
	c.takeTail(now.Add(time.Minute), tail(map[string]any{"repeats": []map[string]any{{"id": 3, "repeat": 5}, {"id": 9, "repeat": 4}}}))
	if n := c.count(now.Add(time.Minute), 300); n != 9 {
		t.Fatalf("la 3 creció 2 y la 9 (vieja) cuenta 1: 9, dio %d", n)
	}
	if n := c.count(now.Add(5*time.Minute+time.Second), 300); n != 3 {
		t.Fatalf("fuera de la ventana queda lo del minuto 1: %d", n)
	}
	if tailTopic(" level:>=error ") != "logs.tail.bGV2ZWw6Pj1lcnJvcg." {
		t.Fatalf("topic: %s", tailTopic("level:>=error"))
	}
}

func TestLogRuleEndToEnd(t *testing.T) {
	h := newHarness(t)
	h.m.rules = append(h.m.rules, Rule{ID: "logs_1", Kind: logsKind, Name: "Errores de nginx", Enabled: true, Severity: "warn",
		Threshold: 2, Window: 300, Query: "level:>=error unit:nginx", Exclude: []string{}})
	h.onlyRule("logs_1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.m.logWatchers(ctx)
	topic := tailTopic("level:>=error unit:nginx")
	deadline := time.Now().Add(3 * time.Second)
	for h.env.Bus.Subscribers(topic) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if h.env.Bus.Subscribers(topic) != 1 {
		t.Fatal("la regla de logs tiene que escuchar su tail")
	}
	if h.env.Bus.Subscribers("hosts.detail.hub") != 0 || h.env.Bus.Subscribers("home.states") != 0 {
		t.Fatal("no se escucha nada caro")
	}
	h.env.Bus.Publish(topic, map[string]any{"lines": []map[string]any{{"id": 1, "unit": "nginx"}, {"id": 2, "unit": "nginx"}, {"id": 3, "unit": "nginx"}}})
	for len(h.active()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		h.m.evaluate()
	}
	a := h.active()
	if len(a) != 1 || a[0].Title != "Errores de nginx" || a[0].Text != "3 líneas en 5 min" || !strings.HasPrefix(a[0].Link, "#/logs?q=level") {
		t.Fatalf("alerta de logs: %+v", a)
	}
}

func TestNormalizeRules(t *testing.T) {
	prev := defaultRules()
	in := []Rule{
		{ID: "host_cpu", Severity: "crit", Threshold: 150, For: 60, Exclude: []string{" a ", "a", ""}},
		{Kind: logsKind, Name: "", Query: "", Window: 10, Severity: "warn"},
		{Kind: logsKind, Name: "Nginx", Query: "unit:nginx", Window: 300, Severity: "warn", Exclude: []string{"x"}},
	}
	_, errs := normalizeRules(in, prev)
	if errs["host_cpu.threshold"] == "" || errs["logs_1.name"] == "" || errs["logs_1.query"] == "" || errs["logs_1.window"] == "" {
		t.Fatalf("errores: %+v", errs)
	}
	in[0].Threshold = 95
	out, errs := normalizeRules(in[:1:1], prev)
	if len(errs) != 0 || len(out) != len(prev) || out[1].ID != "host_cpu" || out[1].Threshold != 95 || out[1].Severity != "crit" || len(out[1].Exclude) != 1 {
		t.Fatalf("las que faltan quedan como estaban: %+v %+v", out, errs)
	}
	out, errs = normalizeRules(append(in[:1:1], in[2]), prev)
	if len(errs) != 0 || out[len(out)-1].ID != "logs_1" || len(out[len(out)-1].Exclude) != 0 {
		t.Fatalf("regla de logs: %+v %+v", out[len(out)-1], errs)
	}
}

func TestAPI(t *testing.T) {
	h := newHarness(t)
	var mux *http.ServeMux
	routes := func() { mux = http.NewServeMux(); h.m.Routes(mux) }
	routes()
	do := func(method, path, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var v map[string]any
		json.Unmarshal(rec.Body.Bytes(), &v)
		return rec.Code, v
	}
	code, v := do("GET", "/api/alerts/rules", "")
	if code != 200 || len(v["rules"].([]any)) != len(defaultRules()) {
		t.Fatalf("GET rules: %d %v", code, v)
	}
	code, v = do("PUT", "/api/alerts/rules", `[{"id":"host_cpu","severity":"x","threshold":95}]`)
	if code != 400 || v["errors"].(map[string]any)["host_cpu.severity"] == nil {
		t.Fatalf("PUT con errores: %d %v", code, v)
	}
	code, _ = do("PUT", "/api/alerts/rules", `[{"kind":"logs","name":"Nginx","query":"unit:nginx","window":300,"threshold":5,"severity":"warn","enabled":true}]`)
	if code != 200 || len(h.m.rules) != len(defaultRules())+1 {
		t.Fatalf("PUT: %d", code)
	}
	h.reopen()
	if len(h.m.rules) != len(defaultRules())+1 || h.m.rules[len(h.m.rules)-1].Query != "unit:nginx" {
		t.Fatalf("las reglas se guardan: %+v", h.m.rules)
	}
	routes()
	if code, _ := do("POST", "/api/alerts/7/silence", `{"minutes":60}`); code != 404 {
		t.Fatalf("silenciar una que no existe: %d", code)
	}
	if code, _ := do("POST", "/api/alerts/test", `{"channel":"ntfy"}`); code != 502 {
		t.Fatalf("probar un canal sin configurar: %d", code)
	}
	if code, v := do("GET", "/api/alerts/history?severity=warn", ""); code != 200 || v["items"] == nil {
		t.Fatalf("historial: %d %v", code, v)
	}
}

// ---------- canales ----------

// fakeServer anota lo que recibe y contesta status.
type fakeServer struct {
	*httptest.Server
	mu     sync.Mutex
	reqs   []*http.Request
	bodies []map[string]any
	status int
	reply  string
}

func newFake(t *testing.T) *fakeServer {
	f := &fakeServer{status: 200, reply: `{"ok":true}`}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var v map[string]any
		json.Unmarshal(b, &v)
		f.mu.Lock()
		f.reqs = append(f.reqs, r)
		f.bodies = append(f.bodies, v)
		st, reply := f.status, f.reply
		f.mu.Unlock()
		w.WriteHeader(st)
		io.WriteString(w, reply)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeServer) last() (*http.Request, map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.reqs) == 0 {
		return nil, nil
	}
	return f.reqs[len(f.reqs)-1], f.bodies[len(f.bodies)-1]
}

func alertN(id int64, sev, title string) Alert {
	return Alert{ID: id, Key: "k" + title, Rule: "host_cpu", Severity: sev, Title: title, Text: "97 %", Limit: "90 %", Link: "#/hosts/hub", Started: 1}
}

func TestChannelNtfy(t *testing.T) {
	h := newHarness(t)
	f := newFake(t)
	h.set("alerts.ntfy.url", f.URL+"/sentinel-prueba")
	h.env.Settings.SetSecret("alerts.ntfy.token", "tk_prueba")
	h.set("alerts.base_url", "https://sentinel.example.ts.net/")
	if err := h.m.notify.test(context.Background(), "ntfy"); err != nil {
		t.Fatal(err)
	}
	r, b := f.last()
	if r.URL.Path != "/" || r.Header.Get("Authorization") != "Bearer tk_prueba" || b["topic"] != "sentinel-prueba" ||
		b["title"] != "Prueba de Sentinel" || b["click"] != "https://sentinel.example.ts.net/#/alertas" {
		t.Fatalf("ntfy: %s %v %v", r.URL.Path, r.Header, b)
	}
	f.status, f.reply = 403, `{"error":"forbidden"}`
	err := h.m.notify.test(context.Background(), "ntfy")
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("error: %v", err)
	}
	if st := h.m.notify.status(); st[1].ID != "ntfy" || st[1].Last == nil || st[1].Last.OK {
		t.Fatalf("estado: %+v", st[1])
	}
}

func TestChannelWebhookGrouped(t *testing.T) {
	h := newHarness(t)
	f := newFake(t)
	h.set("alerts.webhook.enabled", true)
	h.set("alerts.webhook.url", f.URL+"/hook")
	h.set("alerts.webhook.min_severity", "info")
	h.m.notify.flush(context.Background(), []notice{
		{Alert: alertN(1, "warn", "CPU alta en hub")},
		{Alert: alertN(2, "crit", "Host nas offline")},
		{Alert: alertN(3, "info", "Batería baja: Puerta")},
		{Alert: alertN(4, "warn", "Se fue y volvió")},
		{Alert: alertN(4, "warn", "Se fue y volvió"), Resolved: true},
	})
	f.mu.Lock()
	n := len(f.reqs)
	f.mu.Unlock()
	if n != 1 {
		t.Fatalf("varias juntas van en un solo mensaje: %d", n)
	}
	_, b := f.last()
	if b["title"] != "Sentinel: 3 alertas nuevas" || len(b["alerts"].([]any)) != 3 {
		t.Fatalf("webhook: %v", b)
	}
	if !strings.HasPrefix(b["text"].(string), "• [Critical] Host nas offline") {
		t.Fatalf("la más grave primero: %q", b["text"])
	}
}

func TestChannelWAHAAndTelegram(t *testing.T) {
	h := newHarness(t)
	f := newFake(t)
	h.set("alerts.waha.url", f.URL)
	h.set("alerts.waha.chat_id", "5490000000000@c.us")
	h.env.Settings.SetSecret("alerts.waha.api_key", "clave")
	if err := h.m.notify.test(context.Background(), "waha"); err != nil {
		t.Fatal(err)
	}
	r, b := f.last()
	if r.URL.Path != "/api/sendText" || r.Header.Get("X-Api-Key") != "clave" || b["session"] != "default" ||
		b["chatId"] != "5490000000000@c.us" || !strings.HasPrefix(b["text"].(string), "Prueba de Sentinel\n") {
		t.Fatalf("waha: %s %v", r.URL.Path, b)
	}

	tg := newFake(t)
	h.m.notify.telegramAPI = tg.URL
	h.env.Settings.SetSecret("alerts.telegram.bot_token", "123:ABC")
	h.set("alerts.telegram.chat_id", "-100200")
	if err := h.m.notify.test(context.Background(), "telegram"); err != nil {
		t.Fatal(err)
	}
	r, b = tg.last()
	if r.URL.Path != "/bot123:ABC/sendMessage" || b["chat_id"] != "-100200" {
		t.Fatalf("telegram: %s %v", r.URL.Path, b)
	}
	tg.status, tg.reply = 401, `{"ok":false,"description":"Unauthorized"}`
	err := h.m.notify.test(context.Background(), "telegram")
	if err == nil || strings.Contains(err.Error(), "123:ABC") {
		t.Fatalf("el token no aparece en el error: %v", err)
	}
}

func TestChannelHA(t *testing.T) {
	h := newHarness(t)
	type call struct{ svc, title, msg, link string }
	var calls []call
	old := core.Hooks.HomeNotify
	core.Hooks.HomeNotify = func(ctx context.Context, svc, title, msg, link string) error {
		calls = append(calls, call{svc, title, msg, link})
		return nil
	}
	t.Cleanup(func() { core.Hooks.HomeNotify = old })
	if err := h.m.notify.test(context.Background(), "ha"); err == nil {
		t.Fatal("sin servicios no está configurado")
	}
	h.set("alerts.ha.enabled", true)
	h.set("alerts.ha.services", []string{"notify.mobile_app_uno", "mobile_app_dos"})
	h.set("alerts.base_url", "https://sentinel.example.ts.net")
	h.m.notify.flush(context.Background(), []notice{{Alert: alertN(1, "crit", "Host nas offline")}})
	if len(calls) != 2 || calls[0].svc != "mobile_app_uno" || calls[0].title != "[Critical] Host nas offline" ||
		calls[0].msg != "97 % (90 %)" || calls[0].link != "https://sentinel.example.ts.net/#/hosts/hub" {
		t.Fatalf("llamadas: %+v", calls)
	}
}

func TestQuietHoursAndSeverity(t *testing.T) {
	for _, c := range []struct {
		h, from, to int
		want        bool
	}{{3, 0, 8, true}, {8, 0, 8, false}, {23, 22, 7, true}, {6, 22, 7, true}, {12, 22, 7, false}, {5, 5, 5, false}} {
		if got := inQuiet(c.h, c.from, c.to); got != c.want {
			t.Errorf("inQuiet(%d, %d, %d) = %v", c.h, c.from, c.to, got)
		}
	}
	h := newHarness(t)
	h.clk = time.Date(2026, 12, 10, 3, 0, 0, 0, time.Local) // 3 de la mañana
	cfg := chanConfig{enabled: true, minSev: "warn", quietFrom: 0, quietTo: 8, quietCrit: true}
	batch := []notice{{Alert: alertN(1, "crit", "a")}, {Alert: alertN(2, "warn", "b")}, {Alert: alertN(3, "info", "c")}}
	got := h.m.notify.filter("ntfy", cfg, batch, h.clk)
	if len(got) != 1 || got[0].Alert.ID != 1 {
		t.Fatalf("de noche solo la crítica: %+v", got)
	}
	cfg.quietCrit = false
	if got := h.m.notify.filter("ntfy", cfg, batch, h.clk); len(got) != 0 {
		t.Fatalf("sin excepción para críticas, nada: %+v", got)
	}
	got = h.m.notify.filter("ntfy", cfg, batch, h.clk.Add(10*time.Hour))
	if len(got) != 2 {
		t.Fatalf("de día, desde aviso: %+v", got)
	}
}

func TestRender(t *testing.T) {
	a := alertN(1, "warn", "CPU alta en hub")
	a.Ended = a.Started + 15*60_000
	msg := render([]notice{{Alert: a, Resolved: true}}, "https://s.example.ts.net")
	if msg.Title != "Resolved: CPU alta en hub" || msg.Text != "Duró 15 min." || msg.Link != "https://s.example.ts.net/#/hosts/hub" {
		t.Fatalf("resuelta: %+v", msg)
	}
	msg = render([]notice{{Alert: alertN(1, "warn", "x")}, {Alert: alertN(2, "warn", "y"), Resolved: true}}, "")
	if msg.Title != "Sentinel: 1 alerta nueva y 1 resuelta" || msg.Link != "" {
		t.Fatalf("agrupado: %+v", msg)
	}
	if fmtNum(3400, 0) != "3.400" || fmtNum(-1234567.5, 1) != "-1.234.567,5" || fmtDur(7500) != "2 h 5 min" {
		t.Fatal("formato es-AR")
	}
}

// "Hallazgo de seguridad crit nuevo": dispara por los crit open de security.findings y se
// resuelve cuando el hallazgo deja de estar open (resuelto o accepted).
func TestSecurityCrit(t *testing.T) {
	h := newHarness(t)
	h.set("alerts.resolve_after", 0)
	h.event("security.findings", map[string]any{"scan_at": 1, "open": []map[string]any{
		{"id": "abc", "check": "ts_funnel", "host": "tailnet", "severity": "crit", "title": "Funnel prendido"},
		{"id": "def", "check": "ssh", "host": "server", "severity": "warn", "title": "SSH acepta contraseñas"},
	}})
	h.m.evaluate()
	a := h.active()
	if len(a) != 1 || a[0].Title != "Funnel prendido" || a[0].Severity != "crit" || !strings.Contains(a[0].Link, "f=abc") {
		t.Fatalf("alertas: %+v", a)
	}
	h.advance(time.Minute)
	h.event("security.findings", map[string]any{"scan_at": 2, "open": []map[string]any{}})
	h.m.evaluate()
	if a := h.active(); len(a) != 0 {
		t.Fatalf("no se resolvió: %+v", a)
	}
}
