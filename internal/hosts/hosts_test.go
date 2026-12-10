package hosts

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

type nopLog struct{}

func (nopLog) Log(level, module, msg string, kv ...any) {}

func testEnv(t *testing.T) (core.Env, *[]core.LogLine) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	vals := map[string][]byte{}
	var logs []core.LogLine
	return core.Env{
		DB: db, Bus: core.NewBus(), Log: nopLog{}, Prune: core.NewBudget(),
		Settings: &core.Store{
			Get: func(k string) ([]byte, bool) { v, ok := vals[k]; return v, ok },
			Set: func(k string, v []byte) error { vals[k] = v; return nil },
		},
		Ingest: func(l []core.LogLine) { logs = append(logs, l...) },
	}, &logs
}

func req(h http.Handler, method, url, token string, body []byte, gz bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, url, bytes.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if gz {
		r.Header.Set("Content-Encoding", "gzip")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestPushWithToken(t *testing.T) {
	env, logs := testEnv(t)
	m := New(env).(*Module)
	now := time.Unix(1_765_000_000, 0)
	m.now = func() time.Time { return now }
	mux := http.NewServeMux()
	m.Routes(mux)

	w := req(mux, "POST", "/api/hosts/agents", "", []byte(`{"id":"hub","name":"Hub"}`), false)
	if w.Code != 201 {
		t.Fatalf("alta: %d %s", w.Code, w.Body)
	}
	var a agentInfo
	json.Unmarshal(w.Body.Bytes(), &a)
	if !strings.HasPrefix(a.Token, "snt_") {
		t.Fatalf("token %q", a.Token)
	}
	if req(mux, "POST", "/api/hosts/agents", "", []byte(`{"id":"server"}`), false).Code != 400 {
		t.Error("el id server está reservado")
	}
	// El token no vuelve a mostrarse ni se guarda en claro.
	if b := req(mux, "GET", "/api/hosts/agents", "", nil, false).Body.String(); strings.Contains(b, a.Token) || !strings.Contains(b, `"hub"`) {
		t.Errorf("lista: %s", b)
	}
	var stored string
	env.DB.QueryRow(`SELECT token_hash FROM hosts_agents WHERE id='hub'`).Scan(&stored)
	if stored == a.Token || stored != hashToken(a.Token) {
		t.Error("el token tiene que guardarse hasheado")
	}

	p := core.AgentPayload{ID: "otro", Hostname: "hub-host", OS: "linux", Arch: "arm64", TS: now.Unix(),
		Metrics: core.HostMetrics{CPU: 10, RAMUsed: 1, RAMTotal: 4},
		Logs:    []core.LogLine{{Msg: "hola", Level: "info", Source: "journald"}}}
	body, _ := json.Marshal(p)
	if c := req(mux, "POST", "/api/hosts/push", "", body, false).Code; c != 401 {
		t.Errorf("sin token: %d", c)
	}
	if c := req(mux, "POST", "/api/hosts/push", "snt_malo", body, false).Code; c != 401 {
		t.Errorf("token malo: %d", c)
	}
	var gzbuf bytes.Buffer
	zw := gzip.NewWriter(&gzbuf)
	zw.Write(body)
	zw.Close()
	w = req(mux, "POST", "/api/hosts/push", a.Token, gzbuf.Bytes(), true)
	if w.Code != 200 {
		t.Fatalf("push: %d %s", w.Code, w.Body)
	}
	var resp core.AgentResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Interval != 10 || resp.Detail || !resp.Logs { // logs prendidos por defecto (hosts.logs)
		t.Errorf("respuesta %+v", resp)
	}
	// El id sale del token, no del cuerpo; los logs van a Ingest con el host.
	var list []Summary
	json.Unmarshal(req(mux, "GET", "/api/hosts", "", nil, false).Body.Bytes(), &list)
	if len(list) != 1 || list[0].ID != "hub" || list[0].Name != "Hub" || !list[0].Online || list[0].RAM != 25 {
		t.Errorf("hosts: %+v", list)
	}
	if len(*logs) != 1 || (*logs)[0].Host != "hub" {
		t.Errorf("logs: %+v", *logs)
	}
	env.Settings.Set("hosts.logs", []byte("false"))
	if m.Accept(core.AgentPayload{ID: "hub"}).Logs {
		t.Error("con hosts.logs apagado no se piden logs")
	}

	// Alguien mira el equipo: se pide el detalle. Escuchar el resumen no lo pide.
	_, un1 := env.Bus.Subscribe("hosts.live.")
	if m.Accept(core.AgentPayload{ID: "hub"}).Detail {
		t.Error("hosts.live. no tendría que pedir el detalle")
	}
	un1()
	ch, un2 := env.Bus.Subscribe("hosts.live.hub", "hosts.detail.hub")
	if !m.Accept(core.AgentPayload{ID: "hub", Detail: &core.HostDetail{CPUName: "x"}}).Detail {
		t.Error("hosts.detail.hub tendría que pedir el detalle")
	}
	topics := map[string]bool{}
	for len(ch) > 0 {
		topics[(<-ch).Topic] = true
	}
	un2()
	if !topics["hosts.live.hub"] || !topics["hosts.detail.hub"] {
		t.Errorf("topics %v", topics)
	}

	// Pasa el minuto: se guarda y aparece en el historial.
	now = now.Add(2 * time.Minute)
	m.Accept(core.AgentPayload{ID: "hub", Metrics: core.HostMetrics{CPU: 30}})
	h := req(mux, "GET", "/api/hosts/hub/history?range=1h", "", nil, false)
	var hist struct{ Points []map[string]any }
	json.Unmarshal(h.Body.Bytes(), &hist)
	if len(hist.Points) != 1 || hist.Points[0]["temp"] != nil {
		t.Errorf("historial: %s", h.Body)
	}
	var hours int
	env.DB.QueryRow(`SELECT COUNT(*) FROM hosts_hour WHERE host='hub'`).Scan(&hours)
	if hours != 1 {
		t.Errorf("horas: %d", hours)
	}
	if d := req(mux, "GET", "/api/hosts/hub", "", nil, false).Body.String(); !strings.Contains(d, `"cpu_name":"x"`) {
		t.Errorf("detalle: %s", d)
	}
	// Sin noticias por 3 intervalos: desconectado.
	now = now.Add(time.Minute)
	m.checkOnline()
	json.Unmarshal(req(mux, "GET", "/api/hosts", "", nil, false).Body.Bytes(), &list)
	if list[0].Online {
		t.Error("tendría que estar desconectado")
	}
	if err := m.prune(context.Background(), 1<<20); err != nil {
		t.Error(err)
	}
	// Baja: el token deja de valer.
	if c := req(mux, "DELETE", "/api/hosts/agents/hub", "", nil, false).Code; c != 200 {
		t.Errorf("baja: %d", c)
	}
	if c := req(mux, "POST", "/api/hosts/push", a.Token, body, false).Code; c != 401 {
		t.Errorf("token dado de baja: %d", c)
	}
}

func TestRemoteIP(t *testing.T) {
	for _, c := range []struct{ remote, xff, want string }{
		{"192.0.2.10:5555", "", "192.0.2.10"},
		{"192.0.2.10:5555", "198.51.100.1", "192.0.2.10"}, // de afuera el header no se cree
		{"127.0.0.1:5555", "100.64.0.7", "100.64.0.7"},    // tailscale serve
		{"127.0.0.1:5555", "", ""},
	} {
		r := httptest.NewRequest("POST", "/api/hosts/push", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := remoteIP(r); got != c.want {
			t.Errorf("%+v → %q", c, got)
		}
	}
}
