package logs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

type nopLog struct{}

func (nopLog) Log(level, module, msg string, kv ...any) {}

func testModule(t testing.TB, settings map[string]any) *Module {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	vals := map[string][]byte{}
	for k, v := range settings {
		vals[k], _ = json.Marshal(v)
	}
	env := core.Env{DB: db, Bus: core.NewBus(), Log: nopLog{}, Prune: core.NewBudget(),
		Settings: &core.Store{Get: func(k string) ([]byte, bool) { v, ok := vals[k]; return v, ok }}}
	m := New(env).(*Module)
	if m.err != nil {
		t.Fatal(m.err)
	}
	return m
}

func get(t *testing.T, m *Module, path string, q url.Values, out any) int {
	t.Helper()
	mux := http.NewServeMux()
	m.Routes(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", path+"?"+q.Encode(), nil))
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatalf("%s: %v %s", path, err, w.Body)
		}
	}
	return w.Code
}

func TestIngestSearch(t *testing.T) {
	m := testModule(t, nil)
	now := time.Now().UnixMilli()
	m.Ingest([]core.LogLine{
		{TS: now - 5000, Host: "hub", Source: "journald", Unit: "ssh.service", Level: "info", Msg: "Accepted publickey for user from 192.0.2.4"},
		{TS: now - 4000, Host: "Server", Source: "docker", Unit: "frigate", Level: "warning", Msg: "\x1b[33mcámara sin señal\x1b[0m", Fields: map[string]string{"stream": "stderr"}},
		{TS: now - 3000, Host: "server", Source: "docker", Unit: "homeassistant", Level: "error", Msg: "Error doing job: Task exception\n"},
		{TS: now - 2000, Host: "hub", Source: "journald", Unit: "kernel", Level: "debug", Msg: "no se guarda: debajo del nivel mínimo"},
		{TS: now - 1000, Host: "server", Source: "journald", Unit: "sentinel.service", Level: "info", Msg: "ignorada por defecto"},
	})
	m.flush(context.Background())

	var res struct {
		Lines []Line `json:"lines"`
		Total int64  `json:"total"`
		Next  *int64 `json:"next"`
		Tail  string `json:"tail"`
	}
	if c := get(t, m, "/api/logs/search", url.Values{}, &res); c != 200 {
		t.Fatalf("search %d", c)
	}
	if len(res.Lines) != 3 || res.Total != 3 || res.Next != nil {
		t.Fatalf("lines %+v total %d", res.Lines, res.Total)
	}
	if l := res.Lines[0]; l.Unit != "homeassistant" || l.Level != "error" || l.Msg != "Error doing job: Task exception" {
		t.Errorf("la más nueva primero, sin el salto de línea: %+v", l)
	}
	if l := res.Lines[1]; l.Host != "server" || l.Level != "warn" || l.Msg != "cámara sin señal" || l.Fields["stream"] != "stderr" {
		t.Errorf("nivel normalizado, host en minúsculas, sin ANSI y con fields: %+v", l)
	}
	for q, n := range map[string]int{
		"camara": 1, "senal": 1, "publickey": 1, `"doing job"`: 1, "job*": 1, "-camara": 2, "frigate": 1,
		"host:hub": 1, "source:docker": 2, "level:>=warn": 2, "unit:ssh": 1, "unit:home*": 1,
		"-host:hub level:error": 1, "192.0.2.4": 1, "source:docker -error": 1,
	} {
		get(t, m, "/api/logs/search", url.Values{"q": {q}}, &res)
		if len(res.Lines) != n || int(res.Total) != n {
			t.Errorf("%q: %d líneas, total %d, quería %d", q, len(res.Lines), res.Total, n)
		}
	}
	// since: achica el rango (el total sin texto sale de los conteos por minuto: es aproximado).
	get(t, m, "/api/logs/search", url.Values{"q": {"since:4s"}}, &res)
	if len(res.Lines) != 1 {
		t.Errorf("since:4s: %+v", res.Lines)
	}
	var e struct{ Error string }
	if c := get(t, m, "/api/logs/search", url.Values{"q": {"level:nada"}}, &e); c != 400 || !strings.Contains(e.Error, "nivel desconocido") {
		t.Errorf("error de sintaxis: %d %q", c, e.Error)
	}
	// Paginación por cursor.
	get(t, m, "/api/logs/search", url.Values{"limit": {"2"}}, &res)
	if len(res.Lines) != 2 || res.Next == nil {
		t.Fatalf("página 1: %+v", res)
	}
	first := res.Lines[1].ID
	get(t, m, "/api/logs/search", url.Values{"limit": {"2"}, "before": {itoa(int(*res.Next))}}, &res)
	if len(res.Lines) != 1 || res.Lines[0].ID >= first || res.Next != nil {
		t.Errorf("página 2: %+v", res)
	}
}

func TestDedupe(t *testing.T) {
	m := testModule(t, map[string]any{"logs.dedupe": 60})
	now := time.Now().UnixMilli() - 100_000
	line := func(dt int64, msg string) core.LogLine {
		return core.LogLine{TS: now + dt, Host: "hub", Source: "journald", Unit: "wifi", Level: "warn", Msg: msg}
	}
	m.Ingest([]core.LogLine{line(0, "retry 1 after 200 ms"), line(1000, "retry 2 after 400 ms"), line(2000, "otra cosa")})
	m.flush(context.Background())
	m.Ingest([]core.LogLine{line(3000, "Retry  3 after 800 ms")})
	m.flush(context.Background())
	var res struct{ Lines []Line }
	get(t, m, "/api/logs/search", url.Values{}, &res)
	if len(res.Lines) != 2 {
		t.Fatalf("lines %+v", res.Lines)
	}
	r := res.Lines[1]
	if r.Msg != "retry 1 after 200 ms" || r.Repeat != 3 || r.LastTS != now+3000 {
		t.Errorf("repetida: %+v", r)
	}
	if res.Lines[0].Repeat != 0 {
		t.Errorf("sin repetir no lleva repeat: %+v", res.Lines[0])
	}
	// Fuera de la ventana es una línea nueva.
	m.Ingest([]core.LogLine{line(61_000, "retry 9 after 1 ms")})
	m.flush(context.Background())
	get(t, m, "/api/logs/search", url.Values{}, &res)
	if len(res.Lines) != 3 {
		t.Errorf("fuera de la ventana: %+v", res.Lines)
	}
}

func TestRateLimitAndFilters(t *testing.T) {
	m := testModule(t, map[string]any{"logs.rate": 1, "logs.min_level": "warn", "logs.ignore": []string{"cron*"}, "logs.dedupe": 0})
	var lines []core.LogLine
	for i := range 30 {
		lines = append(lines, core.LogLine{Host: "hub", Source: "journald", Unit: "x", Level: "error", Msg: "línea " + itoa(i) + " distinta"})
	}
	lines = append(lines, core.LogLine{Host: "server", Level: "error", Unit: "cron.service", Msg: "ignorada"},
		core.LogLine{Host: "server", Level: "info", Msg: "debajo del mínimo"},
		core.LogLine{Host: "server", Level: "crit", Msg: "otro equipo tiene su propio tope"})
	m.Ingest(lines)
	m.flush(context.Background())
	byHost, _ := m.Dropped()
	if byHost["hub"] != 20 { // 1 línea/s con 10 s acumulables
		t.Errorf("descartadas %v", byHost)
	}
	var f Facets
	get(t, m, "/api/logs/facets", url.Values{}, &f)
	if f.Total != 11 || f.Dropped.Rate["hub"] != 20 {
		t.Errorf("facetas %+v", f)
	}
}

func TestFacetsHistogram(t *testing.T) {
	m := testModule(t, map[string]any{"logs.min_level": "debug"})
	now := time.Now().UnixMilli()
	var lines []core.LogLine
	for i := range 90 {
		host := []string{"server", "hub", "main"}[i%3]
		lv := []string{"info", "info", "warn", "error", "debug"}[i%5]
		lines = append(lines, core.LogLine{TS: now - int64(i)*60_000, Host: host, Source: "journald", Unit: "u" + itoa(i%4),
			Level: lv, Msg: "mensaje " + string(rune('a'+i%26)) + " número " + itoa(i)})
	}
	m.Ingest(lines)
	m.flush(context.Background())

	var f Facets
	get(t, m, "/api/logs/facets", url.Values{"q": {"host:hub"}, "from": {itoa(int(now - 3*3600_000))}}, &f)
	if f.Total != 30 || len(f.Hosts) != 3 || f.Hosts[0].N != 30 {
		t.Errorf("la faceta de equipos ignora su propio filtro: %+v", f)
	}
	var lvSum int64
	for _, l := range f.Levels {
		lvSum += l.N
	}
	if lvSum != 30 {
		t.Errorf("niveles con el filtro de equipo: %+v", f.Levels)
	}
	// Con texto: la misma cuenta desde las líneas.
	get(t, m, "/api/logs/facets", url.Values{"q": {"host:hub mensaje"}, "from": {itoa(int(now - 3*3600_000))}}, &f)
	if f.Total != 30 {
		t.Errorf("facetas con texto: %+v", f)
	}

	var h Histogram
	get(t, m, "/api/logs/histogram", url.Values{"q": {"level:>=warn"}, "from": {itoa(int(now - 2*3600_000))}, "to": {itoa(int(now))}}, &h)
	var sum int64
	for _, p := range h.Points {
		if p.N != nil {
			sum += p.N[lvWarn] + p.N[lvError] + p.N[lvInfo]
		}
	}
	if h.Step != 60_000 || sum != 36 || h.Points[0].N != nil {
		t.Errorf("histograma: step %d suma %d primero %+v", h.Step, sum, h.Points[0])
	}
	// El mismo histograma con texto (sale de las líneas, no de los conteos).
	get(t, m, "/api/logs/histogram", url.Values{"q": {"level:>=warn mensaje"}, "from": {itoa(int(now - 2*3600_000))}, "to": {itoa(int(now))}}, &h)
	sum = 0
	for _, p := range h.Points {
		if p.N != nil {
			sum += p.N[lvWarn] + p.N[lvError]
		}
	}
	if sum != 36 {
		t.Errorf("histograma con texto: %d", sum)
	}
}

func TestPruneAndRetention(t *testing.T) {
	m := testModule(t, map[string]any{"logs.days": 2})
	now := time.Now().UnixMilli()
	var lines []core.LogLine
	for i := range 100 {
		lines = append(lines, core.LogLine{TS: now - int64(i)*3600_000, Host: "hub", Source: "journald", Unit: "u", Level: "info", Msg: "hora " + itoa(i) + " palabra"})
	}
	m.Ingest(lines)
	m.flush(context.Background())
	m.cleanup(context.Background())
	var n, fts int
	m.env.DB.QueryRow(`SELECT count(*) FROM logs_lines`).Scan(&n)
	m.env.DB.QueryRow(`SELECT count(*) FROM logs_fts WHERE logs_fts MATCH 'palabra'`).Scan(&fts)
	if n != 48 || fts != 48 {
		t.Errorf("retención de 2 días: %d líneas, %d en el índice", n, fts)
	}
	if err := m.prune(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	m.env.DB.QueryRow(`SELECT count(*) FROM logs_lines`).Scan(&n)
	m.env.DB.QueryRow(`SELECT count(*) FROM logs_fts WHERE logs_fts MATCH 'palabra'`).Scan(&fts)
	if n != 47 || fts != 47 {
		t.Errorf("prune: %d líneas, %d en el índice", n, fts)
	}
}

func TestTail(t *testing.T) {
	m := testModule(t, nil)
	topic := TailTopic("host:hub cámara")
	other := TailTopic("")
	ch, unsub := m.env.Bus.Subscribe(topic, other)
	defer unsub()
	now := time.Now().UnixMilli()
	m.Ingest([]core.LogLine{
		{TS: now, Host: "hub", Source: "docker", Unit: "frigate", Level: "warn", Msg: "Cámara 2 sin señal"},
		{TS: now, Host: "server", Source: "docker", Unit: "frigate", Level: "warn", Msg: "Cámara 3 sin señal"},
	})
	m.flush(context.Background())
	got := map[string]TailEvent{}
	for len(got) < 2 {
		select {
		case e := <-ch:
			got[e.Topic] = e.Data.(TailEvent)
		case <-time.After(time.Second):
			t.Fatalf("faltan eventos: %+v", got)
		}
	}
	if ev := got[topic]; len(ev.Lines) != 1 || ev.Lines[0].Host != "hub" || ev.Lines[0].ID == 0 {
		t.Errorf("tail filtrado: %+v", ev)
	}
	if ev := got[other]; len(ev.Lines) != 2 {
		t.Errorf("tail sin filtro: %+v", ev)
	}
	// La repetición llega como repeats.
	m.Ingest([]core.LogLine{{TS: now + 10, Host: "hub", Source: "docker", Unit: "frigate", Level: "warn", Msg: "Cámara 7 sin señal"}})
	m.flush(context.Background())
	select {
	case e := <-ch:
		if ev := e.Data.(TailEvent); len(ev.Repeats) != 1 || ev.Repeats[0].Repeat != 2 {
			t.Errorf("repetición: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no llegó la repetición")
	}
	// No queda como último evento: una pestaña nueva no lo recibe.
	ch2, unsub2 := m.env.Bus.Subscribe(topic)
	defer unsub2()
	select {
	case e := <-ch2:
		t.Errorf("no tenía que repetirse: %+v", e)
	case <-time.After(50 * time.Millisecond):
	}
}
