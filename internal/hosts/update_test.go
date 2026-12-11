package hosts

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// updSetup da de alta el agente hub y devuelve una función para empujar como ese agente.
func updSetup(t *testing.T) (*Module, *http.ServeMux, *time.Time, func(p core.AgentPayload) (core.AgentResponse, string)) {
	t.Helper()
	env, _ := testEnv(t)
	m := New(env).(*Module)
	now := time.Unix(1_765_000_000, 0)
	m.now = func() time.Time { return now }
	mux := http.NewServeMux()
	m.Routes(mux)
	w := req(mux, "POST", "/api/hosts/agents", "", []byte(`{"id":"hub","name":"Hub"}`), false)
	var a agentInfo
	json.Unmarshal(w.Body.Bytes(), &a)
	push := func(p core.AgentPayload) (core.AgentResponse, string) {
		t.Helper()
		p.TS = now.Unix()
		body, _ := json.Marshal(p)
		w := req(mux, "POST", "/api/hosts/push", a.Token, body, false)
		if w.Code != 200 {
			t.Fatalf("push: %d %s", w.Code, w.Body)
		}
		var r core.AgentResponse
		json.Unmarshal(w.Body.Bytes(), &r)
		return r, w.Body.String()
	}
	return m, mux, &now, push
}

func yes() *bool { b := true; return &b }
func no() *bool  { b := false; return &b }

func summaryOf(t *testing.T, mux *http.ServeMux) Summary {
	t.Helper()
	var list []Summary
	json.Unmarshal(req(mux, "GET", "/api/hosts", "", nil, false).Body.Bytes(), &list)
	for _, s := range list {
		if s.ID == "hub" {
			return s
		}
	}
	t.Fatal("no está hub")
	return Summary{}
}

func TestAgentUpdateFlow(t *testing.T) {
	m, mux, _, push := updSetup(t)
	events, unsub := m.env.Bus.Subscribe(TopicAgentUpdate)
	defer unsub()
	old := core.AgentPayload{OS: "linux", Arch: "arm64", Version: "1.0.0", SelfUpdate: yes()}

	// Sin pedido, la respuesta no trae "update" (y un agente viejo ve lo mismo que antes).
	r, raw := push(old)
	if r.Update != "" || strings.Contains(raw, `"update"`) {
		t.Fatalf("sin pedido no va update: %s", raw)
	}
	s := summaryOf(t, mux)
	if s.Latest != core.TrimV(core.Version) || s.SelfUpdate == nil || !*s.SelfUpdate || s.Update != nil {
		t.Fatalf("resumen: latest %q self_update %v update %+v", s.Latest, s.SelfUpdate, s.Update)
	}
	if s.Required != core.TrimV(core.AgentVersion) {
		t.Fatalf("resumen: required %q, esperaba %q", s.Required, core.AgentVersion)
	}

	w := req(mux, "POST", "/api/hosts/hub/agent-update", "", nil, false)
	if w.Code != 202 {
		t.Fatalf("pedido: %d %s", w.Code, w.Body)
	}
	if s := summaryOf(t, mux); s.Update == nil || s.Update.State != updUpdating || s.Update.Version != core.TrimV(core.Version) {
		t.Fatalf("después del pedido: %+v", s.Update)
	}
	// Pedirlo de nuevo mientras corre no cambia nada.
	if w := req(mux, "POST", "/api/hosts/hub/agent-update", "", nil, false); w.Code != 202 {
		t.Errorf("pedido repetido: %d", w.Code)
	}
	ev := <-events
	if d := ev.Data.(map[string]string); d["state"] != updUpdating || d["id"] != "hub" {
		t.Errorf("evento: %+v", d)
	}

	// Con pedido, cada respuesta lleva la versión hasta que el agente vuelve con ella.
	for range 2 {
		if r, _ := push(old); r.Update != core.TrimV(core.Version) {
			t.Fatalf("con pedido: update %q", r.Update)
		}
	}
	upd := old
	upd.Version = core.Version
	if r, _ := push(upd); r.Update != "" {
		t.Errorf("ya actualizado: update %q", r.Update)
	}
	if s := summaryOf(t, mux); s.Update == nil || s.Update.State != updDone || s.Update.Finished == 0 {
		t.Errorf("hecho: %+v", s.Update)
	}
	if d := (<-events).Data.(map[string]string); d["state"] != updDone {
		t.Errorf("evento: %+v", d)
	}
	// Ya está en la última: no se puede pedir.
	if w := req(mux, "POST", "/api/hosts/hub/agent-update", "", nil, false); w.Code != 409 || !strings.Contains(w.Body.String(), "última") {
		t.Errorf("al día: %d %s", w.Code, w.Body)
	}
	// El pedido sobrevive a un reinicio del server.
	m2 := New(m.env).(*Module)
	if u := m2.updates["hub"]; u == nil || u.State != updDone {
		t.Errorf("recargado: %+v", u)
	}
}

func TestAgentUpdateErrorAndTimeout(t *testing.T) {
	m, mux, now, push := updSetup(t)
	old := core.AgentPayload{OS: "windows", Arch: "amd64", Version: "1.1.0", SelfUpdate: yes()}
	push(old)

	// El agente informa un error: fallido, con su motivo, y no se le pide más.
	req(mux, "POST", "/api/hosts/hub/agent-update", "", nil, false)
	bad := old
	bad.UpdateError = "el SHA-256 del binario no coincide con SHA256SUMS: no se instala"
	if r, _ := push(bad); r.Update != "" {
		t.Errorf("después del error se sigue pidiendo: %q", r.Update)
	}
	s := summaryOf(t, mux)
	if s.Update == nil || s.Update.State != updFailed || !strings.Contains(s.Update.Error, "SHA-256") {
		t.Fatalf("fallido: %+v", s.Update)
	}

	// Reintento que vence: el agente sigue mandando la versión vieja sin error.
	if w := req(mux, "POST", "/api/hosts/hub/agent-update", "", nil, false); w.Code != 202 {
		t.Fatalf("reintento: %d %s", w.Code, w.Body)
	}
	if r, _ := push(old); r.Update == "" {
		t.Fatal("el reintento no se pide")
	}
	*now = now.Add(updateTimeout + time.Second)
	if r, _ := push(old); r.Update != "" {
		t.Errorf("vencido y se sigue pidiendo: %q", r.Update)
	}
	s = summaryOf(t, mux)
	if s.Update == nil || s.Update.State != updFailed || !strings.Contains(s.Update.Error, "no volvió") {
		t.Fatalf("vencido: %+v", s.Update)
	}

	// Vence también sin pushes (el agente se apagó): lo marca el tick.
	*now = now.Add(time.Second)
	push(old)
	req(mux, "POST", "/api/hosts/hub/agent-update", "", nil, false)
	*now = now.Add(updateTimeout + time.Second)
	m.expireUpdates()
	if u := m.updates["hub"]; u.State != updFailed {
		t.Errorf("vencido sin pushes: %+v", u)
	}
}

func TestAgentUpdateRejected(t *testing.T) {
	m, mux, now, push := updSetup(t)
	code := func(id string) (int, string) {
		w := req(mux, "POST", "/api/hosts/"+id+"/agent-update", "", nil, false)
		return w.Code, w.Body.String()
	}
	m.Accept(core.AgentPayload{ID: LocalID, Version: "0.0.1"})
	if c, b := code(LocalID); c != 400 || !strings.Contains(b, "deploy") {
		t.Errorf("server: %d %s", c, b)
	}
	if c, _ := code("nadie"); c != 404 {
		t.Errorf("desconocido: %d", c)
	}
	// Agente viejo: no manda self_update. No se puede pedir y nunca recibe "update".
	r, raw := push(core.AgentPayload{OS: "linux", Version: "1.0.0"})
	if r.Update != "" || strings.Contains(raw, `"update"`) {
		t.Errorf("agente viejo: %s", raw)
	}
	if c, b := code("hub"); c != 409 || !strings.Contains(b, "sudo sentinel agent update") {
		t.Errorf("agente viejo: %d %s", c, b)
	}
	if s := summaryOf(t, mux); s.SelfUpdate != nil {
		t.Errorf("self_update de un agente viejo: %v", *s.SelfUpdate)
	}
	// Agente nuevo sin el camino de auto-update.
	push(core.AgentPayload{OS: "linux", Version: "1.0.0", SelfUpdate: no()})
	if c, b := code("hub"); c != 409 || !strings.Contains(b, "update manual una vez") {
		t.Errorf("sin auto-update: %d %s", c, b)
	}
	// Offline.
	push(core.AgentPayload{OS: "linux", Version: "1.0.0", SelfUpdate: yes()})
	*now = now.Add(time.Hour)
	if c, b := code("hub"); c != 409 || !strings.Contains(b, "offline") {
		t.Errorf("offline: %d %s", c, b)
	}
	if len(m.updates) != 0 {
		t.Errorf("quedaron pedidos: %+v", m.updates)
	}
}

func TestLatestFromGitHub(t *testing.T) {
	m, mux, _, push := updSetup(t)
	tag := "v9.9.9"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"tag_name":%q}`, tag)
	}))
	defer srv.Close()
	m.releaseURL = srv.URL
	push(core.AgentPayload{OS: "linux", Version: core.Version, SelfUpdate: yes()})

	m.refreshLatest(t.Context()) // apagado: no consulta
	if s := summaryOf(t, mux); s.Latest != core.TrimV(core.Version) {
		t.Errorf("apagado: %q", s.Latest)
	}
	m.env.Settings.Set("hosts.agent_latest_github", []byte("true"))
	m.refreshLatest(t.Context())
	for i := 0; i < 200; i++ {
		m.mu.Lock()
		busy := m.ghBusy
		m.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if s := summaryOf(t, mux); s.Latest != "9.9.9" {
		t.Errorf("GitHub: %q", s.Latest)
	}
	// Una versión de GitHub más vieja que el server no gana.
	m.mu.Lock()
	m.ghLatest = "0.0.1"
	m.mu.Unlock()
	if s := summaryOf(t, mux); s.Latest != core.TrimV(core.Version) {
		t.Errorf("GitHub más viejo: %q", s.Latest)
	}
	// No vuelve a consultar antes de 6 h.
	tag = "v10.0.0"
	m.refreshLatest(t.Context())
	m.mu.Lock()
	busy := m.ghBusy
	m.mu.Unlock()
	if busy {
		t.Error("consultó antes de 6 h")
	}
}
