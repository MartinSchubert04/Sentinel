package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

type fakeMod struct{ name string }

func (f fakeMod) Name() string { return f.name }
func (f fakeMod) Settings() []core.Section {
	return []core.Section{{ID: f.name, Title: "x", Fields: []core.Field{
		{Key: f.name + ".n", Type: "number", Help: "h", Default: 5, Min: ptr(1), Max: ptr(10)},
		{Key: f.name + ".d", Type: "duration", Help: "h", Default: 10},
		{Key: f.name + ".s", Type: "select", Help: "h", Default: "a", Options: []core.Option{{Value: "a"}, {Value: "b"}}},
		{Key: f.name + ".token", Type: "secret", Help: "h"},
	}}}
}
func (f fakeMod) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/"+f.name+"/ping", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("pong")) })
}
func (f fakeMod) Start(ctx context.Context) error { return nil }

func newTest(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	s, err := New(Config{DataDir: dir, Listen: []string{"127.0.0.1:0", "192.0.2.7:8787"}, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.ts.st = tsState{Host: "srv.example.ts.net", Short: "srv", Suffix: "example.ts.net", IPs: []string{"100.64.0.1"}}
	return s, s.Register([]core.Module{fakeMod{"demo"}})
}

func do(h http.Handler, method, url, host, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, url, strings.NewReader(body))
	r.Host = host
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestHostCheck(t *testing.T) {
	s, h := newTest(t)
	ok := []string{"localhost:8787", "127.0.0.1", "[::1]:8787", "srv", "srv.example.ts.net", "SRV.example.ts.net.",
		"svc.example.ts.net", "100.64.0.1:8787", "192.0.2.7:8787"}
	bad := []string{"evil.com", "srv.evil.com", "example.ts.net.evil.com", "", "192.0.2.8"}
	for _, host := range ok {
		if w := do(h, "GET", "/api/demo/ping", host, ""); w.Code != 200 {
			t.Errorf("%q: %d, quería 200", host, w.Code)
		}
	}
	for _, host := range bad {
		if w := do(h, "GET", "/api/demo/ping", host, ""); w.Code != 403 {
			t.Errorf("%q: %d, quería 403", host, w.Code)
		}
	}
	// Con el setting, entra.
	if w := do(h, "PUT", "/api/core/settings", "localhost", `{"core.allowed_hosts":[" evil.com ",""]}`); w.Code != 200 {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/demo/ping", "evil.com:8787", ""); w.Code != 200 {
		t.Errorf("evil.com con setting: %d", w.Code)
	}
	_ = s
}

func TestSettingsValidation(t *testing.T) {
	s, h := newTest(t)
	w := do(h, "PUT", "/api/core/settings", "localhost", `{"demo.n": 50, "demo.s": "z", "demo.nope": 1, "demo.token": "x", "demo.d": "10m"}`)
	if w.Code != 400 {
		t.Fatalf("quería 400, vino %d", w.Code)
	}
	var e struct{ Errors map[string]string }
	json.Unmarshal(w.Body.Bytes(), &e)
	for _, k := range []string{"demo.n", "demo.s", "demo.nope", "demo.token"} {
		if e.Errors[k] == "" {
			t.Errorf("falta el error de %s: %v", k, e.Errors)
		}
	}
	if _, ok := e.Errors["demo.d"]; ok {
		t.Errorf("demo.d es válido")
	}
	// Nada se guardó.
	if raw, _ := s.settings.store.Get("demo.d"); string(raw) != "10" {
		t.Errorf("demo.d = %s, quería el default 10", raw)
	}
	w = do(h, "PUT", "/api/core/settings", "localhost", `{"demo.n": 7, "demo.d": "1m30s", "demo.s": "b"}`)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if raw, _ := s.settings.store.Get("demo.d"); string(raw) != "90" {
		t.Errorf("demo.d = %s, quería 90", raw)
	}
	var got struct {
		Values  map[string]json.RawMessage
		Secrets map[string]bool
	}
	json.Unmarshal(do(h, "GET", "/api/core/settings", "localhost", "").Body.Bytes(), &got)
	if string(got.Values["demo.n"]) != "7" || string(got.Values["core.log_level"]) != `"info"` {
		t.Errorf("values: %v", got.Values)
	}
	if got.Secrets["demo.token"] {
		t.Error("el secreto no está cargado")
	}
	// Secretos: se guardan en secrets.json 0600 y la API solo dice si están.
	if w := do(h, "PUT", "/api/core/secret", "localhost", `{"key":"demo.token","value":"abc"}`); w.Code != 200 {
		t.Fatalf("secret: %d %s", w.Code, w.Body)
	}
	if w := do(h, "PUT", "/api/core/secret", "localhost", `{"key":"otro.x","value":"abc"}`); w.Code != 400 {
		t.Errorf("secreto de un módulo que no existe: %d", w.Code)
	}
	if v, ok := s.settings.store.Secret("demo.token"); !ok || v != "abc" {
		t.Error("no se guardó el secreto")
	}
	body := do(h, "GET", "/api/core/settings", "localhost", "").Body.String()
	if strings.Contains(body, "abc") {
		t.Error("la API devolvió el secreto")
	}
	b, err := os.ReadFile(filepath.Join(s.cfg.DataDir, "secrets.json"))
	if err != nil || !strings.Contains(string(b), "abc") {
		t.Errorf("secrets.json: %v", err)
	}
	// Al reabrir, todo sigue ahí.
	st, err := OpenSettings(s.db, s.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := st.Get("demo.n"); string(raw) != "7" {
		t.Errorf("reabierto: demo.n = %s", raw)
	}
	if v, _ := st.Secret("demo.token"); v != "abc" {
		t.Error("reabierto: falta el secreto")
	}
}

func TestOnChange(t *testing.T) {
	s, h := newTest(t)
	got := make(chan string, 4)
	s.settings.store.OnChange("demo.", func(k string) { got <- k })
	do(h, "PUT", "/api/core/settings", "localhost", `{"demo.n": 3}`)
	select {
	case k := <-got:
		if k != "demo.n" {
			t.Errorf("OnChange: %s", k)
		}
	default:
		t.Error("OnChange no avisó")
	}
}

// El idioma sale de core.language: lo dice /api/core/info y lo usa core.T (notificaciones).
func TestLanguage(t *testing.T) {
	defer core.SetLang("es")
	_, h := newTest(t)
	lang := func() string {
		var info struct{ Lang string }
		json.Unmarshal(do(h, "GET", "/api/core/info", "localhost", "").Body.Bytes(), &info)
		return info.Lang
	}
	if l := lang(); l != "es" {
		t.Errorf("por defecto: %q", l)
	}
	if w := do(h, "PUT", "/api/core/settings", "localhost", `{"core.language": "en"}`); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if l := lang(); l != "en" {
		t.Errorf("después de cambiarlo: %q", l)
	}
	if got := core.T("Disco casi lleno en hub"); got != "Disk almost full on hub" {
		t.Errorf("core.T con el catálogo embebido: %q", got)
	}
	if w := do(h, "PUT", "/api/core/settings", "localhost", `{"core.language": "fr"}`); w.Code != 400 {
		t.Errorf("un idioma que no está: %d", w.Code)
	}
}

func TestSSE(t *testing.T) {
	s, h := newTest(t)
	old := keepalive
	keepalive = 50 * time.Millisecond
	defer func() { keepalive = old }()
	srv := httptest.NewServer(h)
	defer srv.Close()
	s.bus.Publish("demo.a", map[string]int{"x": 1}) // el último de cada topic llega al conectarse
	req, _ := http.NewRequest("GET", srv.URL+"/api/stream?topics=demo.", nil)
	req.Host = "localhost"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type %q", ct)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		s.bus.Publish("otro.b", 1)
		s.bus.Publish("demo.b", 2)
	}()
	sc := bufio.NewScanner(resp.Body)
	var events []string
	keep := false
	deadline := time.After(3 * time.Second)
	lines := make(chan string)
	go func() {
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	for len(events) < 2 || !keep {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("se cortó el stream")
			}
			if strings.HasPrefix(l, "event: ") {
				events = append(events, strings.TrimPrefix(l, "event: "))
			}
			if l == ": keepalive" {
				keep = true
			}
			if strings.HasPrefix(l, "data: ") {
				var e core.Event
				if json.Unmarshal([]byte(l[6:]), &e) != nil || e.Topic == "" {
					t.Errorf("data inválida: %s", l)
				}
			}
		case <-deadline:
			t.Fatalf("eventos: %v keepalive: %v", events, keep)
		}
	}
	if events[0] != "demo.a" || events[1] != "demo.b" {
		t.Errorf("eventos %v", events)
	}
}

func TestInfoStorageUI(t *testing.T) {
	s, h := newTest(t)
	var info struct {
		Version string
		Tailnet struct{ Suffix, Host string }
		Modules []string
	}
	json.Unmarshal(do(h, "GET", "/api/core/info", "localhost", "").Body.Bytes(), &info)
	if info.Version != "test" || info.Tailnet.Suffix != "example.ts.net" || len(info.Modules) != 1 {
		t.Errorf("info: %+v", info)
	}
	s.budget.Register("demo", 0.5, func() int64 { return 123 }, func(context.Context, int64) error { return nil })
	if b := do(h, "GET", "/api/core/storage", "localhost", "").Body.String(); !strings.Contains(b, `"bytes":123`) || !strings.Contains(b, `"max_bytes":1073741824`) {
		t.Errorf("storage: %s", b)
	}
	if w := do(h, "GET", "/api/nada", "localhost", ""); w.Code != 404 {
		t.Errorf("/api/nada: %d", w.Code)
	}
	// Sin UI compilada: página mínima.
	if b := do(h, "GET", "/equipos/server", "localhost", "").Body.String(); !strings.Contains(b, "UI no está compilada") && !strings.Contains(b, "<") {
		t.Errorf("ui: %s", b)
	}
	// Con UI: archivos y fallback SPA.
	ui := uiFromFS(fstest.MapFS{
		"dist/index.html":    {Data: []byte("INDEX")},
		"dist/assets/app.js": {Data: []byte("JS")},
	})
	for path, want := range map[string]string{"/": "INDEX", "/equipos/x": "INDEX", "/assets/app.js": "JS"} {
		w := httptest.NewRecorder()
		ui.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Body.String() != want {
			t.Errorf("%s: %q", path, w.Body.String())
		}
	}
}

func TestBudget(t *testing.T) {
	s, _ := newTest(t)
	if _, err := s.db.Exec(`CREATE TABLE demo_x (v BLOB)`); err != nil {
		t.Fatal(err)
	}
	for range 200 {
		s.db.Exec(`INSERT INTO demo_x VALUES(randomblob(4000))`)
	}
	asked := int64(0)
	s.budget.Register("demo", 0.1, func() int64 { return 800_000 }, func(ctx context.Context, n int64) error {
		asked = n
		_, err := s.db.Exec(`DELETE FROM demo_x WHERE rowid IN (SELECT rowid FROM demo_x LIMIT 150)`)
		return err
	})
	s.settings.store.Set("core.db_max_bytes", []byte("400000"))
	if err := s.enforceBudget(context.Background()); err != nil {
		t.Fatal(err)
	}
	if asked <= 0 {
		t.Fatal("no se llamó al pruner")
	}
	var free int64
	s.db.QueryRow(`PRAGMA freelist_count`).Scan(&free)
	if free > 10 {
		t.Errorf("incremental_vacuum no devolvió las páginas: %d libres", free)
	}
}

func TestCompatLive(t *testing.T) {
	s, h := newTest(t)
	cpuW, temp := 12.5, 51.0
	s.bus.Publish("hosts.live.server", map[string]any{"hostname": "srv", "interval": 10, "last_seen": 1,
		"metrics": core.HostMetrics{CPU: 20, RAMUsed: 4 << 30, RAMTotal: 16 << 30, NetRX: 1000, DiskUsed: 10, DiskTotal: 100,
			CPUW: &cpuW, TempC: &temp, GPU: &core.GPUMetrics{Name: "GPU", Util: 5, PowerW: 7.5, MemUsed: 1, MemTotal: 4}}})
	s.bus.Publish("hosts.detail.server", core.HostDetail{CPUName: "CPU X", Cores: []float64{10, 30},
		Procs: []core.Proc{{Name: "a", CPU: 50, RSS: 10}, {Name: "a", CPU: 30, RSS: 5}, {Name: "b", CPU: 100}}})
	s.bus.Publish("power.live", map[string]any{"devices": []map[string]any{
		{"id": "server", "name": "Server", "host_id": "server", "w": 60.0, "state": "ok"},
		{"id": "pc_main", "name": "PC main", "w": 100.0, "state": "off"},
	}})
	var v struct {
		Estado string
		W      struct{ Total, CPU, GPU, Resto float64 }
		CPU    struct {
			Pct     float64
			Nucleos []float64
			Nombre  string
		}
		GPU struct {
			Pct, Temp float64
			VramTotal uint64 `json:"vram_total"`
		}
		RAM    struct{ Usado, Total uint64 }
		Red    struct{ RX, TX float64 }
		Discos []struct {
			Letra        string
			Total, Libre uint64
		}
		Procs []struct {
			Nombre string
			CPU    float64
			N      int
		}
	}
	body := do(h, "GET", "/api/live", "host.docker.internal", "")
	if body.Code != 403 {
		t.Errorf("sin allowed_hosts HA no debería entrar: %d", body.Code)
	}
	body = do(h, "GET", "/api/live", "localhost:8787", "")
	if err := json.Unmarshal(body.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.Estado != "ok" || v.W.Total != 60 || v.W.CPU != 12.5 || v.W.GPU != 7.5 || v.W.Resto != 40 {
		t.Errorf("w: %+v %s", v.W, v.Estado)
	}
	if v.CPU.Pct != 20 || len(v.CPU.Nucleos) != 2 || v.CPU.Nombre != "CPU X" || v.RAM.Total != 16<<30 || v.Red.RX != 1000 {
		t.Errorf("cpu/ram/red: %+v %+v %+v", v.CPU, v.RAM, v.Red)
	}
	if len(v.Discos) != 1 || v.Discos[0].Letra != "/" || v.Discos[0].Libre != 90 {
		t.Errorf("discos: %+v", v.Discos)
	}
	// procs: agrupados por nombre y en % del total (2 núcleos).
	if len(v.Procs) != 2 || v.Procs[0].Nombre != "b" || v.Procs[0].CPU != 50 || v.Procs[1].CPU != 40 || v.Procs[1].N != 2 {
		t.Errorf("procs: %+v", v.Procs)
	}
	// Mientras HA pide /api/live, el server manda el detalle.
	if s.bus.Subscribers("hosts.detail.server") <= 0 {
		t.Error("/api/live no pide el detalle")
	}
	var p struct {
		Tipo   string
		Estado string
	}
	json.Unmarshal(do(h, "GET", "/api/live?equipo=pc_main", "localhost", "").Body.Bytes(), &p)
	if p.Tipo != "enchufe" || p.Estado != "apagado" {
		t.Errorf("pc_main: %+v", p)
	}
}
