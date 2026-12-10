package security

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/hosts"
	"github.com/MartinSchubert04/sentinel/internal/server"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

type nopLog struct{}

func (nopLog) Log(level, module, msg string, kv ...any) {}

type harness struct {
	t     *testing.T
	m     *Module
	env   core.Env
	clk   time.Time
	facts *core.SecurityFacts
	ts    tsData
	home  *core.HomeFacts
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
	h := &harness{t: t, clk: time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)}
	h.env = core.Env{DB: db, Bus: core.NewBus(), Settings: st, DataDir: dir, Log: nopLog{}, Prune: core.NewBudget()}
	h.facts = &core.SecurityFacts{OS: "linux", ListenSrc: "ss",
		SSH:      &core.SSHFacts{Source: "sshd -T", Ports: []int{22}, PasswordAuth: "yes", PermitRootLogin: "prohibit-password", KbdInteractive: "no", PermitEmptyPw: "no"},
		Listen:   []core.ListenSock{{Proto: "tcp", Addr: "0.0.0.0", Port: 22, Process: "sshd"}},
		Firewall: &core.FirewallFacts{Tool: "nftables", Active: true, InputPolicy: "drop", InputRules: 3},
	}
	h.reopen()
	return h
}

func (h *harness) reopen() {
	h.m = New(h.env).(*Module)
	if h.m.err != nil {
		h.t.Fatal(h.m.err)
	}
	h.m.now = func() time.Time { return h.clk }
	h.m.collect = func(context.Context) *core.SecurityFacts { return h.facts }
	h.m.tailscale = func(context.Context) tsData { return h.ts }
	h.m.home = func() *core.HomeFacts { return h.home }
	h.m.listen = func() []string { return []string{"127.0.0.1:8787"} }
	h.m.lookPath = func(string) (string, error) { return "", os.ErrNotExist }
	h.m.version = "1.2.0"
}

func (h *harness) scan() { h.m.scan(context.Background(), "manual") }

func (h *harness) advance(d time.Duration) { h.clk = h.clk.Add(d) }

func (h *harness) find(check, host string) *Finding {
	for _, f := range h.m.Findings(Filter{}) {
		if f.Check == check && f.Host == host {
			return &f
		}
	}
	return nil
}

func TestScore(t *testing.T) {
	for _, c := range []struct {
		crit, warn, info, score int
		grade                   string
	}{
		{0, 0, 0, 100, "A"}, {0, 1, 2, 93, "A"}, {0, 2, 0, 90, "A"}, {0, 3, 0, 85, "B"}, {1, 0, 0, 75, "B"},
		{1, 1, 0, 70, "C"}, {0, 0, 40, 95, "A"}, {2, 1, 0, 45, "D"}, {3, 3, 3, 7, "F"}, {5, 0, 0, 0, "F"},
		// Sin crit nunca baja de C: el primer escaneo real (8 warn, 17 info) daba 26.
		{0, 8, 17, 60, "C"}, {0, 50, 50, 60, "C"},
	} {
		s, g := Score(c.crit, c.warn, c.info)
		if s != c.score || g != c.grade {
			t.Errorf("Score(%d, %d, %d) = %d %s, quería %d %s", c.crit, c.warn, c.info, s, g, c.score, c.grade)
		}
	}
}

// Un hallazgo aparece, se acepta (no cuenta), se resuelve cuando se arregla, vuelve a abrirse
// aceptado si reaparece y todo sobrevive a un reinicio.
func TestLifecycle(t *testing.T) {
	h := newHarness(t)
	h.scan()
	f := h.find("ssh", "server")
	if f == nil || f.State != stOpen || f.Severity != sevWarn || f.Category != catServer || !strings.Contains(f.Command, "PasswordAuthentication no") {
		t.Fatalf("hallazgo de ssh: %+v", f)
	}
	id := f.ID
	if id != findingID("ssh", "server", "PasswordAuthentication") {
		t.Fatal("el id no es estable")
	}
	s := h.m.Summary()
	if s.Counts[sevWarn] == 0 || s.Score >= 100 || s.LastScan == nil || s.Running {
		t.Fatalf("resumen: %+v", s)
	}
	warns := s.Counts[sevWarn]

	if _, err := h.m.Accept(id, "  "); err != errReason {
		t.Fatalf("aceptó sin motivo: %v", err)
	}
	if _, err := h.m.Accept("nope", "x"); err != errNotFound {
		t.Fatalf("id inexistente: %v", err)
	}
	h.advance(time.Minute)
	a, err := h.m.Accept(id, "lo uso desde la LAN con contraseña larga")
	if err != nil || a.State != stAccepted || a.AcceptedReason == "" {
		t.Fatalf("accept: %+v %v", a, err)
	}
	if s2 := h.m.Summary(); s2.Counts[sevWarn] != warns-1 || s2.Accepted != 1 || s2.Score <= s.Score {
		t.Fatalf("después de aceptar: %+v", s2)
	}

	// Se arregla: queda resuelto.
	h.advance(time.Hour)
	h.facts.SSH.PasswordAuth = "no"
	h.scan()
	f = h.find("ssh", "server")
	if f.State != stResolved || f.ResolvedAt != h.clk.UnixMilli() {
		t.Fatalf("no se resolvió: %+v", f)
	}
	// Vuelve: sigue aceptado (el motivo se recuerda) y con la primera vez de antes.
	h.advance(time.Hour)
	h.facts.SSH.PasswordAuth = "yes"
	h.scan()
	f = h.find("ssh", "server")
	if f.State != stAccepted || f.FirstSeen != a.FirstSeen || f.LastSeen != h.clk.UnixMilli() {
		t.Fatalf("al volver: %+v", f)
	}
	if u, err := h.m.Unaccept(id); err != nil || u.State != stOpen {
		t.Fatalf("unaccept: %+v %v", u, err)
	}
	// Reinicio: lo mismo desde la base.
	h.reopen()
	f = h.find("ssh", "server")
	if f == nil || f.State != stOpen || f.FirstSeen != a.FirstSeen {
		t.Fatalf("después de reiniciar: %+v", f)
	}
	if len(h.m.Checks()) == 0 || h.m.Summary().LastScan == nil {
		t.Fatal("no se guardaron los chequeos o el último escaneo")
	}
	// Un chequeo que no se pudo correr (skip) no resuelve lo que había.
	h.facts.SSH = nil
	h.facts.Errors = map[string]string{"ssh": "no se pudo leer /etc/ssh/sshd_config"}
	h.scan()
	if f = h.find("ssh", "server"); f.State != stOpen {
		t.Fatalf("un error resolvió el hallazgo: %+v", f)
	}
}

// Un agente viejo no manda el campo security: no se rompe nada y, después de varios pedidos,
// aparece el hallazgo que dice que lo actualicen. Uno nuevo manda su informe y se analiza.
func TestAgents(t *testing.T) {
	h := newHarness(t)
	hm := hosts.New(h.env).(interface {
		Accept(core.AgentPayload) core.AgentResponse
	})
	old := core.AgentPayload{ID: "hub", Hostname: "hub", OS: "linux", Arch: "arm64", Version: "1.1.2"}
	resp := hm.Accept(old)
	if !resp.Security {
		t.Fatal("no le pidió el informe a un agente sin informe")
	}
	for i := 0; i < 4; i++ {
		h.advance(2 * time.Minute)
		hm.Accept(old)
	}
	h.m.take(context.Background(), core.Event{Topic: "hosts.live.hub", Data: map[string]any{"id": "hub", "name": "hub", "os": "linux",
		"version": "1.1.2", "kind": "agent", "online": true, "last_seen": h.clk.Unix()}})
	h.scan()
	f := h.find("agent_report", "hub")
	if f == nil || f.Severity != sevInfo || !strings.Contains(f.Title, "actualizalo") || !strings.Contains(f.Command, "agent update") {
		t.Fatalf("hallazgo del agente viejo: %+v", f)
	}
	if v := h.find("sentinel_agents", "sentinel"); v == nil || v.Severity != sevWarn {
		t.Fatalf("versión del agente: %+v", v)
	}

	// Se actualiza y manda el informe.
	h.advance(time.Minute)
	facts := &core.SecurityFacts{OS: "linux", ListenSrc: "ss", Users: &core.UserFacts{ExtraUID0: []string{"toor"}, Shadow: true}}
	resp = hm.Accept(core.AgentPayload{ID: "hub", OS: "linux", Version: "1.2.0", Security: facts})
	if resp.Security {
		t.Fatal("le volvió a pedir el informe apenas lo mandó")
	}
	h.m.analyzeAgent(<-h.m.factsCh)
	if f := h.find("users", "hub"); f == nil || f.Severity != sevCrit || f.Category != catAgents {
		t.Fatalf("informe del agente: %+v", f)
	}
	if f := h.find("agent_report", "hub"); f == nil || f.State != stResolved {
		t.Fatalf("el aviso de actualizar no se resolvió: %+v", f)
	}
	// Hasta security.every no se le vuelve a pedir; un escaneo a pedido sí.
	h.advance(time.Minute)
	if hm.Accept(core.AgentPayload{ID: "hub", Version: "1.2.0"}).Security {
		t.Fatal("pidió el informe antes de tiempo")
	}
	h.advance(time.Second)
	h.m.Scan()
	if !hm.Accept(core.AgentPayload{ID: "hub", Version: "1.2.0"}).Security {
		t.Fatal("no pidió el informe después de un escaneo a pedido")
	}
	// El server mismo no pasa por el hook.
	if hm.Accept(core.AgentPayload{ID: "server"}).Security {
		t.Fatal("le pidió el informe al agente local")
	}
}

func TestTailscale(t *testing.T) {
	st, _ := os.ReadFile("testdata/tailscale_status.json")
	sv, _ := os.ReadFile("testdata/tailscale_serve.json")
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	runs := tsRuns(tsData{Installed: true, Status: st, Serve: sv}, now, 14)
	got := map[string]Finding{}
	for _, r := range runs {
		for _, f := range r.Findings {
			got[f.Check+"|"+f.Resource] = f
		}
	}
	if f := got["ts_keys|server"]; f.Severity != sevCrit { // la del server vence en 2 días
		t.Errorf("llave del server: %+v", f)
	}
	if f := got["ts_keys|hub"]; f.Severity != sevWarn {
		t.Errorf("llave del hub: %+v", f)
	}
	if f := got["ts_keys|laptop"]; f.Severity != sevWarn || !strings.Contains(f.Title, "vencida") {
		t.Errorf("llave vencida: %+v", f)
	}
	if _, ok := got["ts_keys|phone"]; ok {
		t.Error("marcó un nodo sin vencimiento")
	}
	if _, ok := got["ts_keys|amigo-nas"]; ok {
		t.Error("miró la llave de un nodo compartido")
	}
	if f := got["ts_shared|shared"]; f.Severity != sevInfo || f.Title != "Nodo compartido: amigo-nas" {
		t.Errorf("nodo compartido: %+v", f)
	}
	if f := got["ts_funnel|server.example.ts.net:443"]; f.Severity != sevCrit || !strings.Contains(f.Command, "--https=443 off") {
		t.Errorf("funnel: %+v", f)
	}
	if !strings.Contains(runs[3].Note, "127.0.0.1:8787") {
		t.Errorf("serve: %q", runs[3].Note)
	}
	for _, r := range tsRuns(tsData{}, now, 14) {
		if r.result() != resSkip {
			t.Errorf("sin tailscale: %s = %s", r.Check, r.result())
		}
	}
}

func TestHostAndDocker(t *testing.T) {
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	f := &core.SecurityFacts{OS: "linux", ListenSrc: "ss",
		Listen: []core.ListenSock{
			{Proto: "tcp", Addr: "0.0.0.0", Port: 23, Process: "telnetd"},
			{Proto: "tcp", Addr: "127.0.0.1", Port: 6379, Process: "redis-server"},
			{Proto: "tcp", Addr: "::", Port: 8080, Process: "java"},
			{Proto: "tcp", Addr: "0.0.0.0", Port: 8080, Process: "java"},
			{Proto: "tcp", Addr: "100.64.1.2", Port: 9000, Process: "app"},
			{Proto: "tcp", Addr: "0.0.0.0", Port: 5432, Process: "docker-proxy"},
		},
		Firewall: &core.FirewallFacts{Tool: "none", InputPolicy: "accept"},
		Updates:  &core.UpdateFacts{Source: "apt", Known: true, Pending: 5, Security: 2, Auto: new(bool), RebootRequired: true},
		Kernel:   &core.KernelFacts{Running: "6.8.0-49-generic", Newest: "6.8.0-51-generic"},
		Files: []core.FilePerm{{Path: "/data/secrets.json", Kind: "secrets", Mode: "0640", Group: true}, {Path: "/srv/app/.env", Kind: "env", Mode: "0600"},
			{Path: "/srv/a/.env", Kind: "env", Mode: "0644", Other: true}, {Path: "/srv/b/.env", Kind: "env", Mode: "0604", Other: true},
			{Path: "/srv/b/prod.env", Kind: "env", Mode: "0644", Other: true}},
		Time: &core.TimeFacts{Source: "timedatectl", Synced: false},
		Docker: &core.DockerFacts{Containers: []core.DockerContainer{
			{Name: "db", Image: "postgres:latest", ImageCreated: now.Add(-200 * 24 * time.Hour).Unix(), State: "running", Privileged: true,
				DockerSock: true, CapAdd: []string{"SYS_ADMIN"}, Ports: []core.DockerPort{{IP: "0.0.0.0", Port: 5432, Private: 5432, Proto: "tcp"}}},
			{Name: "proxy", Image: "tecnativa/docker-socket-proxy:0.3", State: "running", User: "nobody", Restart: "always", DockerSock: true},
			{Name: "web", Image: "nginx:1.27", State: "running", Restart: "unless-stopped", Health: "unhealthy", NetworkMode: "host",
				Ports: []core.DockerPort{{IP: "127.0.0.1", Port: 8081, Private: 80, Proto: "tcp"}}},
		}},
	}
	snap := &hostSnap{ID: "server"}
	snap.Metrics.DiskUsed, snap.Metrics.DiskTotal = 95, 100
	runs := hostRuns(hostCtx{host: "server", category: catServer, snap: snap, now: now, imageMaxAge: 90}, f)
	got := map[string][]Finding{}
	results := map[string]string{}
	for _, r := range runs {
		results[r.Check] = r.result()
		got[r.Check] = append(got[r.Check], r.Findings...)
	}
	sev := func(check, res string) string {
		for _, x := range got[check] {
			if x.Resource == res {
				return x.Severity
			}
		}
		return "-"
	}
	checks := []struct{ check, res, want string }{
		{"listen", "tcp/23", sevCrit},
		{"listen", "", sevInfo}, // 8080 (java) juntos
		{"listen", "tcp/6379", "-"},
		{"firewall", "", sevWarn},
		{"updates", "packages", sevWarn},
		{"updates", "unattended-upgrades", sevInfo},
		{"updates", "reboot", sevWarn},
		{"kernel", "", "-"}, // va en "Falta reiniciar"
		{"files", "/data/secrets.json", sevWarn},
		{"files", "env", sevWarn},
		{"disk", "/", sevWarn},
		{"time", "", sevWarn},
		{"docker_privileged", "db", sevWarn},
		{"docker_sock", "db", sevWarn},
		{"docker_sock", "proxy", "-"},
		{"docker_net", "db/caps", sevWarn},
		{"docker_net", "host", sevInfo},
		{"docker_root", "", sevInfo},
		{"docker_images", "latest", sevInfo},
		{"docker_health", "web/health", sevWarn},
		{"docker_health", "restart", sevInfo},
		{"docker_ports", "db/ports", sevWarn},
	}
	for _, c := range checks {
		if s := sev(c.check, c.res); s != c.want {
			t.Errorf("%s %q = %s, quería %s", c.check, c.res, s, c.want)
		}
	}
	if l := got["listen"]; len(l) != 2 || !strings.Contains(l[1].Detail, "tcp/8080 (java") || strings.Contains(l[1].Detail, "5432") {
		t.Errorf("listen: %+v", l)
	}
	one := func(check, res string) Finding {
		for _, x := range got[check] {
			if x.Resource == res {
				return x
			}
		}
		return Finding{}
	}
	if e := one("files", "env"); len(got["files"]) != 2 || !strings.Contains(e.Title, "3 archivos") || e.Command != "sudo chmod o-rwx /srv/a/.env /srv/b/.env /srv/b/prod.env" ||
		strings.Contains(e.Detail, "/srv/app/.env") {
		t.Errorf(".env: %+v", got["files"])
	}
	if rb := one("updates", "reboot"); !strings.Contains(rb.Detail, "actualizaciones instaladas") || !strings.Contains(rb.Detail, "6.8.0-51") {
		t.Errorf("reiniciar: %+v", rb)
	}
	if u := got["updates"]; len(u) != 3 { // paquetes, unattended-upgrades y reiniciar
		t.Errorf("updates: %+v", u)
	}
	if p := one("docker_ports", "db/ports"); !strings.Contains(p.Command, "127.0.0.1:5432:5432") {
		t.Errorf("puertos: %+v", p)
	}
	if results["ssh"] != resSkip || results["users"] != resErr {
		t.Errorf("resultados: %+v", results)
	}
}

func TestNet(t *testing.T) {
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	ms := now.UnixMilli()
	raw := `[
	 {"id":"r","name":"router","kind":"router","ip":"192.0.2.1","net":"lan","gateway":true,"first_seen":` + itoa(ms-30*86400_000) + `,"ports":[{"port":80,"proto":"tcp","service":"http"}],"ports_at":` + itoa(ms) + `},
	 {"id":"cam","name":"camara","kind":"camera","ip":"192.0.2.40","net":"lan","first_seen":` + itoa(ms-30*86400_000) + `,"ports":[{"port":23,"proto":"tcp","service":"telnet"},{"port":80,"proto":"tcp","service":"http"}],"ports_at":` + itoa(ms) + `},
	 {"id":"x","name":"192.0.2.77","kind":"other","ip":"192.0.2.77","net":"lan","first_seen":` + itoa(ms-2*86400_000) + `,"ports":[]},
	 {"id":"s","name":"server","kind":"server","ip":"192.0.2.10","net":"lan","self":true,"first_seen":` + itoa(ms-30*86400_000) + `,"ports":[{"port":23}]},
	 {"id":"t","name":"hub","kind":"raspberry","net":"tailscale","first_seen":` + itoa(ms) + `,"ports":[]}
	]`
	var devs []netDevice
	if err := json.Unmarshal([]byte(raw), &devs); err != nil {
		t.Fatal(err)
	}
	runs := netRuns(devs, true, now, 7)
	got := map[string]string{}
	for _, r := range runs {
		for _, f := range r.Findings {
			got[f.Check+"|"+f.Resource] = f.Severity
		}
	}
	// x es nuevo y desconocido: figura una vez, como nuevo.
	want := map[string]string{"net_ports|cam/tcp/23": sevCrit, "net_ports|http": sevInfo, "net_ports|r/http": sevInfo,
		"net_new|new": sevInfo}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, quería %q (todo: %v)", k, got[k], v, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("de más: %v", got)
	}
	if runs[4].result() != resSkip || !strings.Contains(runs[4].Note, "router") {
		t.Errorf("router: %+v", runs[4])
	}
	for _, r := range netRuns(nil, false, now, 7)[:4] {
		if r.result() != resSkip {
			t.Errorf("sin Red: %s = %s", r.Check, r.result())
		}
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestSentinelAndHome(t *testing.T) {
	hs := map[string]*hostSnap{"hub": {ID: "hub", Kind: "agent", Version: "1.2.0"}, "pc": {ID: "pc", Kind: "agent", Version: "1.1.9", OS: "windows"}}
	runs := sentinelRuns(sentinelIn{listen: []string{"127.0.0.1:8787", "172.17.0.1:8787", "0.0.0.0:8787"},
		allowed: []string{"server.example.ts.net", "10.0.0.10", "*", "203.0.113.5", "sentinel.example.com"}, version: "1.2.0", hosts: hs})
	got := map[string]string{}
	for _, r := range runs {
		for _, f := range r.Findings {
			got[f.Check+"|"+f.Resource] = f.Severity
		}
	}
	// Escuchar en la red y no tener login son un solo hallazgo; los nombres raros, otro.
	want := map[string]string{"sentinel_login|": sevWarn, "sentinel_hosts|allowed": sevWarn, "sentinel_agents|pc": sevWarn}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, quería %q (todo: %v)", k, got[k], v, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("de más: %v", got)
	}
	// Solo localhost y docker0: sin login pero sin hallazgo.
	if r := sentinelRuns(sentinelIn{listen: []string{"127.0.0.1:8787", "172.17.0.1:8787"}})[2]; len(r.Findings) != 0 {
		t.Errorf("login: %+v", r.Findings)
	}

	hf := &core.HomeFacts{Configured: true, Connected: true, Version: "2026.11.3", UserName: "sentinel", IsAdmin: true,
		Updates: []core.HomeUpdate{{EntityID: "update.home_assistant_core_update", Name: "Home Assistant Core", On: true, Installed: "2026.11.3", Latest: "2026.12.0"},
			{EntityID: "update.zigbee_firmware", Name: "Zigbee", On: true}, {EntityID: "update.otro", On: false}},
		Failed: []core.HomeIntegration{{Domain: "camaras", Name: "Cámaras", State: "setup_retry"}}}
	got = map[string]string{}
	for _, r := range homeRuns(hf) {
		for _, f := range r.Findings {
			got[f.Check+"|"+f.Resource] = f.Severity
		}
	}
	want = map[string]string{"ha_updates|updates": sevWarn, "ha_integrations|camaras/": sevInfo, "ha_users|token": sevWarn}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, quería %q (todo: %v)", k, got[k], v, got)
		}
	}
	for _, r := range homeRuns(&core.HomeFacts{}) {
		if r.result() != resSkip {
			t.Errorf("HA sin configurar: %s", r.Check)
		}
	}
}

func TestCVEParsers(t *testing.T) {
	trivy := `{"Results":[{"Vulnerabilities":[{"VulnerabilityID":"CVE-2026-0002","Severity":"HIGH"},{"VulnerabilityID":"CVE-2026-0001","Severity":"CRITICAL"},{"VulnerabilityID":"CVE-2026-0001","Severity":"CRITICAL"}]},{"Vulnerabilities":null}]}`
	c, err := parseTrivy([]byte(trivy))
	if err != nil || c.Critical != 1 || c.High != 1 || c.IDs[0] != "CVE-2026-0001" {
		t.Fatalf("trivy: %+v %v", c, err)
	}
	grype := `{"matches":[{"vulnerability":{"id":"CVE-2026-0003","severity":"Critical"}},{"vulnerability":{"id":"CVE-2026-0004","severity":"Medium"}}]}`
	if c, err := parseGrype([]byte(grype)); err != nil || c.Critical != 1 || c.High != 0 {
		t.Fatalf("grype: %+v %v", c, err)
	}
}

func TestAPI(t *testing.T) {
	h := newHarness(t)
	h.scan()
	mux := http.NewServeMux()
	h.m.Routes(mux)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	var list []Finding
	w := do("GET", "/api/security/findings?severity=warn&state=open", "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list) == 0 {
		t.Fatalf("findings: %d %s", w.Code, w.Body)
	}
	for _, f := range list {
		if sevRank[f.Severity] < sevRank[sevWarn] || f.State != stOpen {
			t.Fatalf("el filtro dejó pasar %+v", f)
		}
	}
	if w := do("GET", "/api/security/findings?severity=mucho", ""); w.Code != 400 {
		t.Fatalf("severity inválida: %d", w.Code)
	}
	id := list[0].ID
	if w := do("POST", "/api/security/findings/"+id+"/accept", `{"reason":""}`); w.Code != 400 {
		t.Fatalf("accept sin motivo: %d", w.Code)
	}
	if w := do("POST", "/api/security/findings/"+id+"/accept", `{"reason":"no aplica"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"accepted"`) {
		t.Fatalf("accept: %d %s", w.Code, w.Body)
	}
	if w := do("POST", "/api/security/findings/nada/unaccept", ``); w.Code != 404 {
		t.Fatalf("unaccept inexistente: %d", w.Code)
	}
	if w := do("POST", "/api/security/scan", `{"lan_ports":true}`); w.Code != 503 {
		t.Fatalf("LAN sin nmap: %d", w.Code)
	}
	if w := do("POST", "/api/security/scan", ``); w.Code != 202 || !strings.Contains(w.Body.String(), `"running":true`) {
		t.Fatalf("scan: %d %s", w.Code, w.Body)
	}
	var checks []Check
	if w := do("GET", "/api/security/checks", ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &checks) != nil || len(checks) < 10 {
		t.Fatalf("checks: %d", w.Code)
	}
	for _, c := range checks {
		if c.Title == "" || c.Source == "" || c.Title == c.ID {
			t.Errorf("chequeo sin título o fuente: %+v", c)
		}
	}
	if w := do("GET", "/api/security/summary", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"grade"`) {
		t.Fatalf("summary: %d", w.Code)
	}
}

// Start escanea al arrancar y publica el resumen y los hallazgos (que escucha Alertas).
func TestStart(t *testing.T) {
	h := newHarness(t)
	h.m.now = time.Now
	h.m.startWait = 10 * time.Millisecond
	ch, unsub := h.env.Bus.Subscribe("security.")
	defer unsub()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.m.Start(ctx); close(done) }()
	deadline := time.After(5 * time.Second)
	gotFindings := false
	for !gotFindings {
		select {
		case e := <-ch:
			if e.Topic == "security.findings" {
				b, _ := json.Marshal(e.Data)
				gotFindings = strings.Contains(string(b), `"check":"ssh"`)
			}
		case <-deadline:
			t.Fatal("no llegó security.findings con el hallazgo de ssh")
		}
	}
	cancel()
	<-done
	if s := h.m.Summary(); s.LastScan == nil || s.LastScan.Trigger != "start" || s.NextAt == nil {
		t.Fatalf("resumen: %+v", s)
	}
}

// Los updates de HACS y de integraciones son info y van todos en un hallazgo.
func TestHomeUpdatesGrouped(t *testing.T) {
	hf := &core.HomeFacts{Configured: true, Connected: true, Updates: []core.HomeUpdate{
		{EntityID: "update.hacs_update", Name: "HACS", On: true, Installed: "2.0.0", Latest: "2.0.1"},
		{EntityID: "update.button_card_update", Name: "button-card", On: true},
		{EntityID: "update.kiosk_mode_update", Name: "Kiosk Mode", On: true},
		{EntityID: "update.otro", Name: "Otro", On: true, Skipped: true},
	}}
	var fs []Finding
	for _, r := range homeRuns(hf) {
		if r.Check == "ha_updates" {
			fs = r.Findings
		}
	}
	if len(fs) != 1 || fs[0].Severity != sevInfo || fs[0].Title != "3 updates disponibles en Home Assistant" ||
		!strings.Contains(fs[0].Detail, "HACS 2.0.0 → 2.0.1; button-card; Kiosk Mode") {
		t.Fatalf("updates de HA: %+v", fs)
	}
}

// Los hallazgos con la forma de antes de juntarlos se borran al migrar (no quedan como resolved,
// porque nadie los arregló) y el escaneo siguiente crea el que los junta.
func TestMigrateGrouped(t *testing.T) {
	h := newHarness(t)
	h.facts.Files = []core.FilePerm{{Path: "/srv/a/.env", Kind: "env", Mode: "0644", Other: true}, {Path: "/srv/b/.env", Kind: "env", Mode: "0644", Other: true}}
	h.facts.SSH.KbdInteractive = "yes"
	// Lo que guardaba la v1.2.0: un hallazgo por .env, uno por kernel y uno por keyboard-interactive.
	old := []struct{ check, res, title string }{
		{"files", "/srv/a/.env", ".env legible por cualquier usuario"},
		{"files", "/srv/b/.env", ".env legible por cualquier usuario"},
		{"kernel", "", "Kernel nuevo instalado sin reiniciar"},
		{"updates", "security", "2 actualizaciones de seguridad pendientes"},
		{"ssh", "KbdInteractiveAuthentication", "SSH acepta keyboard-interactive"},
		{"ha_updates", "update.hacs_update", "Update disponible: HACS"},
	}
	for _, o := range old {
		f := &Finding{ID: findingID(o.check, "server", o.res), Check: o.check, Category: catServer, Host: "server", Resource: o.res,
			Severity: sevWarn, Title: o.title, FirstSeen: 1, LastSeen: 1, present: true}
		if err := h.m.db.save([]*Finding{f}, nil); err != nil {
			t.Fatal(err)
		}
	}
	// La migración corre en New: se vuelve a la versión anterior y se reabre.
	if _, err := h.env.DB.Exec(`UPDATE schema_versions SET version = 1 WHERE module = 'security'`); err != nil {
		t.Fatal(err)
	}
	h.reopen()
	if n := len(h.m.Findings(Filter{})); n != 0 {
		t.Fatalf("quedaron %d hallazgos viejos: %+v", n, h.m.Findings(Filter{}))
	}
	h.scan()
	var files, ssh []Finding
	for _, f := range h.m.Findings(Filter{}) {
		switch f.Check {
		case "files":
			files = append(files, f)
		case "ssh":
			ssh = append(ssh, f)
		}
	}
	if len(files) != 1 || files[0].Resource != "env" || files[0].State != stOpen {
		t.Fatalf(".env: %+v", files)
	}
	if len(ssh) != 1 || !strings.Contains(ssh[0].Command, "'PasswordAuthentication no' 'KbdInteractiveAuthentication no'") {
		t.Fatalf("ssh: %+v", ssh)
	}
}

// Firewall de Windows: un hallazgo para todos los perfiles, con un comando por arreglo.
func TestWindowsFirewallGrouped(t *testing.T) {
	f := &core.SecurityFacts{OS: "windows", Firewall: &core.FirewallFacts{Tool: "windows", Profiles: []core.FirewallProfile{
		{Name: "Domain", Enabled: false}, {Name: "Private", Enabled: true, DefaultInbound: "Block"},
		{Name: "Public", Enabled: false}, {Name: "Guest", Enabled: true, DefaultInbound: "Allow"}}}}
	for _, r := range hostRuns(hostCtx{host: "pc", category: catAgents, now: time.Now()}, f) {
		if r.Check != "firewall" {
			continue
		}
		if len(r.Findings) != 1 || r.Findings[0].Resource != "profiles" ||
			r.Findings[0].Command != "Set-NetFirewallProfile -Profile Domain,Public -Enabled True\nSet-NetFirewallProfile -Profile Guest -DefaultInboundAction Block" ||
			!strings.Contains(r.Findings[0].Detail, "los perfiles Domain y Public") {
			t.Fatalf("firewall: %+v", r.Findings)
		}
		return
	}
	t.Fatal("no corrió el firewall")
}
