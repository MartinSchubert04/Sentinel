package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	_ "modernc.org/sqlite"
)

func TestParseProcNetTCP(t *testing.T) {
	socks := parseProcNetTCP(readFixture(t, "proc_net_tcp"))
	if len(socks) != 7 {
		t.Fatalf("esperaba 7 sockets en LISTEN, hay %d: %+v", len(socks), socks)
	}
	want := []sock{{"127.0.0.1", 7700, 1001}, {"0.0.0.0", 61208, 1002}, {"127.0.0.1", 8787, 1003},
		{"0.0.0.0", 22, 1004}, {"0.0.0.0", 7820, 1005}, {"192.0.2.10", 7700, 1006}, {"127.0.0.1", 8788, 1007}}
	for i, w := range want {
		if socks[i] != w {
			t.Errorf("socket %d = %+v, esperaba %+v", i, socks[i], w)
		}
	}
	s6 := parseProcNetTCP(readFixture(t, "proc_net_tcp6"))
	if len(s6) != 3 || s6[0].IP != "::" || s6[0].Port != 5201 || s6[1].IP != "::1" || s6[1].Port != 11987 {
		t.Fatalf("tcp6 mal leído: %+v", s6)
	}
}

func TestScannerListeners(t *testing.T) {
	s := testScanner(t)
	ls, err := s.listeners()
	if err != nil {
		t.Fatal(err)
	}
	byPort := map[int][]listener{}
	for _, l := range ls {
		byPort[l.Port] = append(byPort[l.Port], l)
	}
	if _, ok := byPort[9999]; ok {
		t.Error("el socket sin dueño (otro namespace) no tiene que aparecer")
	}
	h := byPort[7700]
	if len(h) != 2 || h[0].containerID() != hostappID {
		t.Fatalf("7700 tiene que ser del contenedor hostapp: %+v", h)
	}
	g := byPort[61208][0]
	if g.unit() != "glances.service" || g.Comm != "glances" {
		t.Errorf("glances: unit=%q comm=%q", g.unit(), g.Comm)
	}
	if want := time.Unix(1767225600+3600, 0); !g.Start.Equal(want) {
		t.Errorf("arranque de glances = %v, esperaba %v", g.Start, want)
	}
	py := byPort[8788][0]
	if py.unit() != "" {
		t.Errorf("un proceso lanzado por cron no tiene unidad propia: %q", py.unit())
	}
	if n := procDisplayName(py.Comm, py.Cmdline); n != "weatherdash" {
		t.Errorf("nombre de python -m = %q", n)
	}
	cpu, mem, ok := s.cgroupUsage("/system.slice/glances.service")
	if !ok || cpu != 1000000 || mem != 52428800 {
		t.Errorf("cgroupUsage = %d %d %v", cpu, mem, ok)
	}
}

func TestProcDisplayName(t *testing.T) {
	cases := []struct {
		comm string
		cmd  []string
		want string
	}{
		{"node", []string{"/usr/bin/node", "/srv/shop/server.js"}, "shop"},
		{"node", []string{"node", "--max-old-space-size=512", "dist/app-api.js"}, "app-api"},
		{"java", []string{"java", "-Xmx1g", "-jar", "/opt/foo/foo-1.2.jar"}, "foo-1.2"},
		{"python3.12", []string{"/usr/bin/python3.12", "bot.py"}, "bot"}, // genérico, pero sin carpeta
		{"nginx", []string{"nginx: master process"}, "nginx"},
	}
	for _, c := range cases {
		got := procDisplayName(c.comm, c.cmd)
		if got != c.want {
			t.Errorf("%v → %q, esperaba %q", c.cmd, got, c.want)
		}
	}
}

func TestParseTailscale(t *testing.T) {
	ts := fixtureTS(t)
	if ts.DNSName != "server.example.ts.net" || ts.Suffix != "example.ts.net" || !ts.hasIP("100.64.0.10") {
		t.Fatalf("status mal leído: %+v", ts)
	}
	webs := map[int]string{
		8123: "https://server.example.ts.net",
		7700: "https://server.example.ts.net:7700",
		7720: "https://server.example.ts.net:7721",
		8765: "https://server.example.ts.net:8443",
		8766: "https://server.example.ts.net:8443/docs",
		9001: "http://server.example.ts.net:9000",
	}
	for lp, want := range webs {
		if got := ts.Web[lp]; got != want {
			t.Errorf("Web[%d] = %q, esperaba %q", lp, got, want)
		}
	}
	if f := ts.TCP[7720]; f.Port != 7720 || f.TLS {
		t.Errorf("TCP[7720] = %+v", f)
	}
	if f := ts.TCP[8787]; f.Port != 8787 {
		t.Errorf("TCP[8787] = %+v", f)
	}
	// sin tailscale: vacío pero usable
	empty := parseTailscale(nil, []byte("not json"))
	if empty.DNSName != "" || len(empty.Web) != 0 {
		t.Errorf("sin tailscale: %+v", empty)
	}
}

func TestLocalPort(t *testing.T) {
	cases := map[string]int{
		"http://127.0.0.1:8123": 8123, "https+insecure://localhost:8443": 8443, "127.0.0.1:3000": 3000,
		"3000": 3000, "http://localhost": 80, "http://192.0.2.5:80": 0, "": 0,
	}
	for in, want := range cases {
		if got := localPort(in); got != want {
			t.Errorf("localPort(%q) = %d, esperaba %d", in, got, want)
		}
	}
}

func TestImageLookup(t *testing.T) {
	cases := map[string]string{
		"ghcr.io/home-assistant/home-assistant:stable": "Home Assistant",
		"lscr.io/linuxserver/faster-whisper:gpu":       "Whisper",
		"adguard/adguardhome:latest":                   "AdGuard Home",
		"docker.io/library/eclipse-mosquitto:2":        "Mosquitto",
		"n8nio/n8n":                                    "n8n",
		"tecnativa/docker-socket-proxy":                "Docker Socket Proxy",
		"localhost:5000/kopia/kopia@sha256:abc":        "Kopia",
		"ghcr.io/suwayomi/suwayomi-server:stable":      "Suwayomi",
	}
	for img, want := range cases {
		k, ok := lookupImage(img)
		if !ok || k.Name != want {
			t.Errorf("lookupImage(%q) = %+v %v, esperaba %q", img, k, ok, want)
		}
	}
	for _, img := range []string{"myapp:latest", "sha256:0123", "registry.example.com/me/notes:1"} {
		if _, ok := lookupImage(img); ok {
			t.Errorf("%q no es conocida", img)
		}
	}
	for key, k := range knownImages {
		if n := len(strings.Fields(k.Desc)); n == 0 || n > maxDescWords {
			t.Errorf("knownImages[%q]: la descripción tiene %d palabras", key, n)
		}
	}
	for key, k := range knownProcs {
		if n := len(strings.Fields(k.Desc)); n == 0 || n > maxDescWords {
			t.Errorf("knownProcs[%q]: la descripción tiene %d palabras", key, n)
		}
	}
}

func TestShortDesc(t *testing.T) {
	cases := map[string]string{
		"Workflow Automation Tool":                                  "Workflow Automation Tool",
		"Tiny notes app for the family. Written in Go.":             "Tiny notes app for the",
		"[Piper](https://x) is a fast, local neural text to speech": "Piper is a fast",
		"Network-wide ads & trackers blocking DNS server":           "Network-wide ads & trackers blocking",
		"": "",
	}
	for in, want := range cases {
		if got := shortDesc(in); got != want {
			t.Errorf("shortDesc(%q) = %q, esperaba %q", in, got, want)
		}
	}
}

func findApp(list []*App, id string) *App {
	for _, a := range list {
		if a.ID == id {
			return a
		}
	}
	return nil
}

func TestBuildApps(t *testing.T) {
	s := testScanner(t)
	ls, _ := s.listeners()
	ts := fixtureTS(t)
	opts := buildOpts{exclude: map[string]bool{"sshd": true, "docker-proxy": true}, selfPid: testSelfPid}
	apps := buildApps(fixtureContainers(t), ls, opts)
	resolveLinks(context.Background(), apps, ts, ts.shortName(), fakeProbe("http://127.0.0.1:1"))

	ids := []string{}
	for _, a := range apps {
		ids = append(ids, a.ID)
	}
	type want struct {
		name, kind, state, url string
		web                    bool
		parts                  []string
	}
	wants := map[string]want{
		"docker-media-web":                    {"media", "docker", "running", "http://server:7820", true, []string{"media-web-1", "media-flaresolverr", "media-worker-1"}},
		"docker-home-assistant-homeassistant": {"Home Assistant", "docker", "running", "https://server.example.ts.net", true, []string{"homeassistant", "ssh-key-init"}},
		"docker-home-assistant-mosquitto":     {"Mosquitto", "docker", "running", "", false, []string{"mosquitto"}},
		"docker-home-assistant-frigate":       {"Frigate", "docker", "stopped", "", false, []string{"frigate"}},
		"docker-monitoring-beszel":            {"Beszel", "docker", "running", "http://server:8090", true, []string{"beszel", "beszel-agent"}},
		"docker-monitoring-dozzle":            {"Dozzle", "docker", "running", "http://server:8080", true, []string{"dozzle", "monitoring-socket-proxy"}},
		"docker-notes":                        {"notes", "docker", "unhealthy", "https://server.example.ts.net:7721", true, []string{"notes"}},
		"docker-deploy-hostapp":               {"hostapp", "docker", "running", "https://server.example.ts.net:7700", true, []string{"hostapp"}},
		"docker-lonely":                       {"lonely", "docker", "stopped", "", false, []string{"lonely"}},
		"svc-glances":                         {"Glances", "service", "running", "http://server:61208", true, nil},
		"svc-meter":                           {"meter", "service", "running", "http://server:8787", true, nil},
		"proc-weatherdash":                    {"weatherdash", "process", "running", "", false, nil},
		"svc-iperf3":                          {"iPerf3", "service", "running", "", false, nil},
		"svc-coolercontrold":                  {"CoolerControl", "service", "running", "", true, nil},
	}
	if len(apps) != len(wants) {
		t.Errorf("esperaba %d apps, hay %d: %v", len(wants), len(apps), ids)
	}
	for id, w := range wants {
		a := findApp(apps, id)
		if a == nil {
			t.Errorf("falta %s (hay %v)", id, ids)
			continue
		}
		if a.Name != w.name || a.Kind != w.kind || a.State != w.state || a.URL != w.url || a.Web != w.web {
			t.Errorf("%s = {name %q kind %q state %q url %q web %v}, esperaba %+v", id, a.Name, a.Kind, a.State, a.URL, a.Web, w)
		}
		var parts []string
		for _, p := range a.Parts {
			parts = append(parts, p.Name)
		}
		if strings.Join(parts, ",") != strings.Join(w.parts, ",") {
			t.Errorf("%s: partes %v, esperaba %v", id, parts, w.parts)
		}
	}

	// detalles
	if a := findApp(apps, "docker-notes"); a != nil && a.Desc != "Tiny notes app for the" {
		t.Errorf("descripción OCI recortada: %q", a.Desc)
	}
	if a := findApp(apps, "docker-media-web"); a != nil {
		if a.Desc != "" || a.Title != "Media" || !a.Parts[0].Main {
			t.Errorf("media: desc %q title %q", a.Desc, a.Title)
		}
		if len(a.Ports) != 1 || a.Ports[0].Scope != "all" || a.Ports[0].Target != 8000 {
			t.Errorf("media: puertos %+v", a.Ports)
		}
		if len(a.iconCands) != 1 || a.iconCands[0].kind != "fav" {
			t.Errorf("media: candidatos de logo %+v", a.iconCands)
		}
	}
	if a := findApp(apps, "docker-home-assistant-homeassistant"); a != nil {
		if a.iconCands[0] != (iconCand{"slug", "home-assistant"}) || a.Desc != "Automatización del hogar" {
			t.Errorf("HA: %+v %q", a.iconCands, a.Desc)
		}
		if !a.Parts[1].oneShot {
			t.Error("ssh-key-init terminó bien y no se reinicia: es de una sola vez")
		}
	}
	if a := findApp(apps, "docker-home-assistant-frigate"); a != nil {
		if len(a.Ports) != 2 || a.Ports[0].Port != 5000 || a.Ports[1].Proto != "udp" {
			t.Errorf("frigate parado: puertos configurados %+v", a.Ports)
		}
	}
	if a := findApp(apps, "docker-deploy-hostapp"); a != nil {
		if len(a.Ports) != 1 || a.Ports[0].Scope != "ip" || len(a.Ports[0].addrs) != 2 {
			t.Errorf("hostapp: %+v", a.Ports)
		}
	}
	if a := findApp(apps, "svc-coolercontrold"); a != nil && (a.Ports[0].Scope != "local" || a.Ports[0].URL != "") {
		t.Errorf("coolercontrold escucha solo en ::1: %+v", a.Ports)
	}
	if a := findApp(apps, "svc-glances"); a != nil && (a.Pid != 1163 || a.Since != 1767225600+3600 || a.Unit != "glances.service") {
		t.Errorf("glances: pid %d since %d unit %q", a.Pid, a.Since, a.Unit)
	}
}

func TestPortLinkTCPForward(t *testing.T) {
	ts := tsInfo{DNSName: "server.example.ts.net", TCP: map[int]tcpFwd{3002: {Port: 3002}, 4000: {Port: 4443, TLS: true}}}
	for port, want := range map[int]string{
		3002: "http://server:3002",
		4000: "https://server.example.ts.net:4443", // TLS de tailscale: certificado del nombre completo
	} {
		p := &Port{Port: port, Proto: "tcp", Scope: "local", Web: true}
		if got := portLink(p, ts, ts.shortName()); got != want {
			t.Errorf("puerto %d: %q, esperaba %q", port, got, want)
		}
	}
}

func TestLinkHostManualAndNoTailscale(t *testing.T) {
	s := testScanner(t)
	ls, _ := s.listeners()
	apps := buildApps(fixtureContainers(t), ls, buildOpts{exclude: map[string]bool{"sshd": true, "docker-proxy": true}})
	resolveLinks(context.Background(), apps, parseTailscale(nil, nil), "192.0.2.10", fakeProbe(""))
	if a := findApp(apps, "docker-home-assistant-homeassistant"); a.URL != "http://192.0.2.10:8123" {
		t.Errorf("sin tailscale, HA = %q", a.URL)
	}
	if a := findApp(apps, "docker-notes"); a.URL != "" {
		t.Errorf("notes escucha solo en 127.0.0.1 y no hay serve: %q", a.URL)
	}
}

func TestDockerClientUnixSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "dk")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sockPath := filepath.Join(dir, "d.sock")
	l, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Skip("sin sockets unix:", err)
	}
	listJSON := readFixture(t, "docker_list.json")
	var ins map[string]json.RawMessage
	_ = json.Unmarshal(readFixture(t, "docker_inspect.json"), &ins)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/containers/json" && r.URL.Query().Get("all") == "1":
			w.Write(listJSON)
		case strings.HasPrefix(r.URL.Path, "/containers/") && strings.HasSuffix(r.URL.Path, "/json"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/containers/"), "/json")
			if b, ok := ins[id]; ok && !strings.HasPrefix(id, "fff") {
				w.Write(b)
				return
			}
			http.Error(w, `{"message":"No such container"}`, http.StatusNotFound)
		default:
			http.NotFound(w, r)
		}
	})}
	go srv.Serve(l)
	defer srv.Close()

	cs, err := newDockerClient(sockPath).containers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 13 { // 14 en la lista, uno "se borró" antes del inspect
		t.Fatalf("esperaba 13 contenedores, hay %d", len(cs))
	}
	var web *container
	for i := range cs {
		if cs[i].Name == "media-web-1" {
			web = &cs[i]
		}
	}
	if web == nil || web.Pid != 101 || web.Health != "healthy" || web.RestartPolicy != "unless-stopped" || len(web.Ports) != 2 || web.StartedAt.IsZero() {
		t.Fatalf("media-web-1 mal leído: %+v", web)
	}
}

func TestProbeHTTP(t *testing.T) {
	page := `<!DOCTYPE html><html><head><title> Mi &amp; App </title>
		<link rel="icon" href="/static/fav.png"><link rel="apple-touch-icon" sizes="180x180" href="/apple.png">
		<link rel="mask-icon" href="/mask.svg"></head><body>hola</body></html>`
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, page)
	})
	hs := httptest.NewServer(mux)
	defer hs.Close()
	addr := strings.TrimPrefix(hs.URL, "http://")
	r := probeHTTP(context.Background(), addr)
	if !r.HTTP || !r.HTML || r.TLS || r.Title != "Mi & App" || r.Favicon != hs.URL+"/apple.png" {
		t.Fatalf("probe html: %+v", r)
	}

	// TLS con certificado propio
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer ts.Close()
	ts.Config.ErrorLog = nil
	r = probeHTTP(context.Background(), strings.TrimPrefix(ts.URL, "https://"))
	if !r.HTTP || !r.TLS || r.HTML {
		t.Fatalf("probe tls: %+v", r)
	}

	// algo que no es HTTP (como MQTT): contesta basura y corta
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Write([]byte{0x20, 0x02, 0x00, 0x05})
			c.Close()
		}
	}()
	start := time.Now()
	r = probeHTTP(context.Background(), l.Addr().String())
	if r.HTTP {
		t.Fatalf("un servicio que no es HTTP salió como web: %+v", r)
	}
	if time.Since(start) > 4*time.Second {
		t.Errorf("el probe tardó %v", time.Since(start))
	}
}

func TestParseHTMLFavicon(t *testing.T) {
	base, _ := url.Parse("http://127.0.0.1:8000/app/")
	_, fav := parseHTML(`<link href="icon.svg" rel="icon" type="image/svg+xml"><link rel="shortcut icon" href="/f.ico">`, base)
	if fav != "http://127.0.0.1:8000/app/icon.svg" {
		t.Errorf("fav = %q", fav)
	}
	title, fav := parseHTML(`<title>x</title>`, base)
	if title != "x" || fav != "http://127.0.0.1:8000/favicon.ico" {
		t.Errorf("sin link: %q %q", title, fav)
	}
}

func TestValidateOverride(t *testing.T) {
	s := func(v string) *string { return &v }
	errs, b := validateOverride(putBody{Desc: s("  Lector   de manga  "), Icon: s("Home-Assistant.svg"), URL: s("https://example.com/x")})
	if len(errs) != 0 || *b.Desc != "Lector de manga" || *b.Icon != "home-assistant" {
		t.Errorf("válido: %v %q %q", errs, *b.Desc, *b.Icon)
	}
	errs, _ = validateOverride(putBody{Desc: s("una dos tres cuatro cinco seis")})
	if errs["desc"] == "" {
		t.Error("6 palabras tiene que fallar")
	}
	errs, _ = validateOverride(putBody{Name: s("a\nb"), Icon: s("no vale!"), URL: s("ftp://x")})
	if errs["name"] == "" || errs["icon"] == "" || errs["url"] == "" {
		t.Errorf("inválidos: %v", errs)
	}
	errs, _ = validateOverride(putBody{Icon: s("https://example.com/logo.png"), Desc: s("")})
	if len(errs) != 0 {
		t.Errorf("URL de ícono y desc vacía (borra) valen: %v", errs)
	}
}

// ---------- módulo completo ----------

type memSettings struct {
	mu sync.Mutex
	v  map[string][]byte
}

func (s *memSettings) store() *core.Store {
	return &core.Store{
		Get: func(k string) ([]byte, bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			b, ok := s.v[k]
			return b, ok
		},
		Set: func(k string, b []byte) error {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.v[k] = b
			return nil
		},
		OnChange: func(string, func(string)) {},
	}
}

func newTestModule(t *testing.T, db *sql.DB, dataDir string, settings map[string]any) (*Module, *core.Bus) {
	ms := &memSettings{v: map[string][]byte{}}
	for k, v := range settings {
		b, _ := json.Marshal(v)
		ms.v[k] = b
	}
	bus := core.NewBus()
	m := New(core.Env{DB: db, Bus: bus, Settings: ms.store(), DataDir: dataDir, Prune: core.NewBudget()}).(*Module)
	m.scan = testScanner(t)
	m.listListeners = m.scan.listeners
	m.listContainers = func(context.Context) ([]container, error) { return fixtureContainers(t), nil }
	m.readTS = func(context.Context) tsInfo { return fixtureTS(t) }
	// New guarda el pid y el cgroup reales del proceso para no listarse a sí mismo. Con el
	// /proc falso eso mete el azar: si el binario de test justo tiene un pid de fakeProc
	// (pasa en Linux, donde los pids son correlativos), esa app desaparece.
	m.selfPid, m.selfCG = testSelfPid, ""
	return m, bus
}

// appIDs devuelve los ids ordenados, para los mensajes de error.
func appIDs(list []App) []string {
	ids := make([]string, 0, len(list))
	for _, a := range list {
		ids = append(ids, a.ID)
	}
	sort.Strings(ids)
	return ids
}

// Sentinel no se lista a sí mismo: ni por pid ni por cgroup.
func TestRefreshSkipsSelf(t *testing.T) {
	cases := []struct {
		pid     int
		cg, out string
	}{
		{1001, "", "svc-coolercontrold"},
		{3262, "", "svc-iperf3"},
		{testSelfPid, "/system.slice/glances.service", "svc-glances"},
	}
	for _, c := range cases {
		m, _ := newTestModule(t, nil, t.TempDir(), map[string]any{"apps.icons_online": false})
		m.prober.do = fakeProbe("")
		m.selfPid, m.selfCG = c.pid, c.cg
		m.Refresh(context.Background())
		all := m.List(true)
		ids := appIDs(all)
		if len(all) != 13 || slices.Contains(ids, c.out) {
			t.Errorf("pid %d cgroup %q: tenía que faltar solo %s, hay %d: %v", c.pid, c.cg, c.out, len(all), ids)
		}
	}
}

func TestModuleEndToEnd(t *testing.T) {
	// servidor de logos (hace de CDN) y de favicons (hace de app local)
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	var cdnHits sync.Map // ruta → *atomic.Int64 (los logos se bajan en paralelo)
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := cdnHits.LoadOrStore(r.URL.Path, new(atomic.Int64))
		n.(*atomic.Int64).Add(1)
		switch r.URL.Path {
		case "/svg/home-assistant.svg", "/svg/glances.svg":
			fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/>`)
		case "/png/beszel.png", "/fav.png":
			w.Write(png)
		default:
			http.NotFound(w, r)
		}
	}))
	defer cdn.Close()

	dbPath := filepath.Join(t.TempDir(), "s.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	data := t.TempDir()
	m, bus := newTestModule(t, db, data, map[string]any{"apps.icon_base": cdn.URL, "apps.show_services": false})
	m.prober.do = fakeProbe(cdn.URL)
	events, cancel := bus.Subscribe("apps.")
	defer cancel()

	m.Refresh(context.Background())
	mux := http.NewServeMux()
	m.Routes(mux)

	get := func(path string) []App {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body)
		}
		var out []App
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	list := get("/api/apps")
	// orden: con link primero (por nombre), después sin link
	seenNoLink := false
	for i, a := range list {
		if a.URL == "" {
			seenNoLink = true
		} else if seenNoLink {
			t.Errorf("app con link después de una sin link: %s", a.ID)
		}
		if i > 0 && (list[i-1].URL != "") == (a.URL != "") && strings.ToLower(list[i-1].Name) > strings.ToLower(a.Name) {
			t.Errorf("orden por nombre: %s antes de %s", list[i-1].Name, a.Name)
		}
		if !a.Web && a.State != "stopped" {
			t.Errorf("show_services=false pero aparece %s", a.ID)
		}
	}
	if all := get("/api/apps?all=1"); len(all) != 14 {
		t.Errorf("?all=1 tiene que traer las 14, trajo %d: %v", len(all), appIDs(all))
	}
	byID := map[string]App{}
	for _, a := range get("/api/apps?all=1") {
		byID[a.ID] = a
	}
	ha := byID["docker-home-assistant-homeassistant"]
	if ha.Icon == nil || !strings.HasPrefix(*ha.Icon, "/api/apps/icon/docker-home-assistant-homeassistant?v=") {
		t.Fatalf("HA sin logo: %+v", ha.Icon)
	}
	if byID["docker-monitoring-beszel"].Icon == nil {
		t.Error("beszel: tiene que caer al png")
	}
	if byID["docker-media-web"].Icon == nil {
		t.Error("media: tiene que usar el favicon de la app")
	}
	if byID["proc-weatherdash"].Icon != nil {
		t.Error("weatherdash no tiene logo: icon tiene que ser null")
	}
	if byID["svc-glances"].RAM == nil || *byID["svc-glances"].RAM != 52428800 {
		t.Errorf("RAM de glances: %v", byID["svc-glances"].RAM)
	}
	if byID["svc-glances"].Uptime <= 0 {
		t.Error("uptime de glances")
	}

	// el logo se sirve desde el disco, con CSP
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/apps/icon/docker-home-assistant-homeassistant", nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/svg+xml" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("icono HA: %d %v", rec.Code, rec.Header())
	}
	if _, err := os.Stat(filepath.Join(data, "apps", "icons", "slug-home-assistant.svg")); err != nil {
		t.Error("el logo tiene que quedar en DataDir/apps/icons:", err)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/apps/icon/proc-weatherdash", nil))
	if rec.Code != 404 {
		t.Errorf("sin logo tiene que dar 404: %d", rec.Code)
	}

	// una segunda vuelta no vuelve a bajar los logos
	m.Refresh(context.Background())
	if n, _ := cdnHits.Load("/svg/home-assistant.svg"); n.(*atomic.Int64).Load() != 1 {
		t.Errorf("el logo de HA se pidió %d veces", n.(*atomic.Int64).Load())
	}

	// hubo un apps.list
	got := false
	for !got {
		select {
		case e := <-events:
			got = e.Topic == "apps.list"
		case <-time.After(time.Second):
			t.Fatal("no llegó apps.list")
		}
	}

	// PUT: inválido
	put := func(id, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("PUT", "/api/apps/"+id, strings.NewReader(body)))
		return rec
	}
	if rec := put("proc-weatherdash", `{"desc":"uno dos tres cuatro cinco seis"}`); rec.Code != 400 || !strings.Contains(rec.Body.String(), `"desc"`) {
		t.Errorf("desc larga: %d %s", rec.Code, rec.Body)
	}
	if rec := put("no-existe", `{"name":"x"}`); rec.Code != 404 {
		t.Errorf("id desconocido: %d", rec.Code)
	}
	// válido
	rec = put("proc-weatherdash", `{"name":"Clima","desc":"Pronóstico del tiempo","url":"https://example.com/clima"}`)
	if rec.Code != 200 {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	var a App
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	if a.Name != "Clima" || a.Desc != "Pronóstico del tiempo" || a.URL != "https://example.com/clima" || a.Auto.Name != "weatherdash" || a.Override == nil {
		t.Errorf("después del PUT: %+v", a)
	}
	if rec := put("svc-meter", `{"hidden":true}`); rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	for _, x := range get("/api/apps") {
		if x.ID == "svc-meter" {
			t.Error("svc-meter está oculta")
		}
	}

	// persiste: un módulo nuevo sobre la misma base lee los overrides
	m2, _ := newTestModule(t, db, data, map[string]any{"apps.icon_base": cdn.URL})
	m2.prober.do = fakeProbe(cdn.URL)
	m2.Refresh(context.Background())
	var q, meter *App
	for _, x := range m2.List(true) {
		x := x
		switch x.ID {
		case "proc-weatherdash":
			q = &x
		case "svc-meter":
			meter = &x
		}
	}
	if q == nil || q.Name != "Clima" || q.URL != "https://example.com/clima" || meter == nil || !meter.Hidden {
		t.Errorf("overrides no persistieron: %+v %+v", q, meter)
	}
	// borrar el override con campos vacíos
	mux2 := http.NewServeMux()
	m2.Routes(mux2)
	rec = httptest.NewRecorder()
	mux2.ServeHTTP(rec, httptest.NewRequest("PUT", "/api/apps/proc-weatherdash", strings.NewReader(`{"name":"","desc":"","url":""}`)))
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM apps_overrides WHERE id = 'proc-weatherdash'`).Scan(&n)
	if rec.Code != 200 || n != 0 {
		t.Errorf("override vacío tiene que borrar la fila: %d filas=%d", rec.Code, n)
	}
}

func TestSettingsHaveHelp(t *testing.T) {
	for _, f := range settingsSection.Fields {
		if !strings.HasPrefix(f.Key, "apps.") || len(f.Help) < 40 || f.Label == "" {
			t.Errorf("setting %s sin tooltip o label", f.Key)
		}
	}
}
