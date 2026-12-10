package netmap

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

// ---------- unión del inventario ----------

func TestMergeInventory(t *testing.T) {
	now := time.Unix(1_765_000_000, 0)
	devs := map[string]*Device{}
	vendor := func(mac string) string {
		if strings.HasPrefix(mac, "b8:27:eb") {
			return "Raspberry Pi"
		}
		return ""
	}
	list := []obs{
		{src: "self", mac: "02:00:00:00:00:01", ip: "192.0.2.2", name: "server", hostname: "server", seen: now, self: true, hostID: "server"},
		{src: "neigh", mac: "02:00:00:00:00:fe", ip: "192.0.2.1", seen: now, gateway: true},
		{src: "neigh", mac: "b8:27:eb:00:00:10", ip: "192.0.2.10", seen: now},
		{src: "neigh", mac: "02:00:00:00:00:20", ip: "192.0.2.20"}, // STALE: sin señal
		{src: "ha", mac: "02:00:00:00:00:20", ip: "192.0.2.20", name: "Celular de prueba", hostname: "android-1234",
			ha: &HAInfo{EntityID: "device_tracker.cel", State: "home"}, seen: now},
		{src: "nmap", mac: "02:00:00:00:00:30", ip: "192.0.2.30", hostname: "pc-escritorio.lan", seen: now},
		// AdGuard solo trae IP: se une por la IP vista por MAC en esta vuelta.
		{src: "adguard", ip: "192.0.2.30", name: "PC escritorio", seen: now},
		// Tailscale: la PC (mismo hostname) y un celular que solo está en el tailnet.
		{src: "tailscale", ts: &TSPeer{ID: "n1", HostName: "pc-escritorio", OS: "windows", IPs: []string{"100.64.0.30"}, Online: true},
			ips: []string{"100.64.0.30"}, hostname: "pc-escritorio", seen: now},
		{src: "tailscale", ts: &TSPeer{ID: "n2", HostName: "tel-viaje", OS: "iOS", IPs: []string{"100.64.0.40"}, Online: false},
			ips: []string{"100.64.0.40"}, hostname: "tel-viaje"},
		// El agente de Sentinel del hub empuja desde su IP de la LAN.
		{src: "sentinel", ip: "192.0.2.10", name: "hub", hostname: "hub", hostID: "hub", hostOS: "linux", hostArch: "arm64", seen: now},
		// Algo sin MAC ni coincidencia: se descarta.
		{src: "adguard", ip: "198.51.100.99", name: "nada"},
	}
	res := merge(devs, list, vendor, now)
	if len(devs) != 6 {
		ids := []string{}
		for id := range devs {
			ids = append(ids, id)
		}
		t.Fatalf("esperaba 6 equipos, hay %d: %v", len(devs), ids)
	}
	if len(res.added) != 6 {
		t.Errorf("added = %v", res.added)
	}
	pc := devs[macID("02:00:00:00:00:30")]
	if pc.AutoName != "PC escritorio" || pc.NameFrom != "adguard" {
		t.Errorf("nombre de la PC = %q (%s)", pc.AutoName, pc.NameFrom)
	}
	if pc.Tailscale == nil || pc.Tailscale.ID != "n1" || !contains(pc.IPs, "100.64.0.30") || pc.IP != "192.0.2.30" {
		t.Errorf("la PC no quedó unida a su peer de Tailscale: %+v", pc)
	}
	hub := devs[macID("b8:27:eb:00:00:10")]
	if hub.HostID != "hub" || hub.AutoName != "hub" || hub.Vendor != "Raspberry Pi" {
		t.Errorf("hub = %+v", hub)
	}
	cel := devs[macID("02:00:00:00:00:20")]
	if cel.HA == nil || cel.AutoName != "Celular de prueba" || cel.LastSeen != now.UnixMilli() || !cel.RandomMAC {
		t.Errorf("celular = %+v", cel)
	}
	viaje := devs[tsID("n2")]
	if viaje == nil || viaje.Net != "tailscale" || viaje.AutoName != "tel-viaje" {
		t.Fatalf("equipo solo del tailnet = %+v", viaje)
	}
	gw := devs[macID("02:00:00:00:00:fe")]
	if !gw.Gateway || gw.AutoName != "Equipo 192.0.2.1" {
		t.Errorf("router = %+v", gw)
	}
	self := devs[macID("02:00:00:00:00:01")]
	if !self.Self || self.HostID != "server" {
		t.Errorf("server = %+v", self)
	}

	// Tipos y en línea.
	for _, d := range devs {
		finish(d, nil, 10*time.Minute, now)
	}
	want := map[*Device]string{gw: KindRouter, self: KindServer, hub: KindRaspberry, pc: KindPC, viaje: KindPhone}
	for d, k := range want {
		if d.Kind != k {
			t.Errorf("%s: tipo %s (%s), esperaba %s", d.Name, d.Kind, d.KindWhy, k)
		}
	}
	if !cel.Online || viaje.Online {
		t.Errorf("en línea: celular %v, viaje %v", cel.Online, viaje.Online)
	}
	finish(cel, &Override{Name: "Mi celu", Kind: KindPhone}, 10*time.Minute, now.Add(time.Hour))
	if cel.Name != "Mi celu" || cel.AutoName != "Celular de prueba" || cel.Online || cel.Override == nil {
		t.Errorf("override o desconexión: %+v", cel)
	}

	// Segunda vuelta: el peer n2 aparece en la LAN con el mismo nombre → el equipo del tailnet
	// se une al de la LAN.
	later := now.Add(time.Minute)
	res = merge(devs, []obs{
		{src: "ha", mac: "02:00:00:00:00:40", ip: "192.0.2.40", hostname: "tel-viaje", ha: &HAInfo{State: "home"}, seen: later},
		{src: "tailscale", ts: &TSPeer{ID: "n2", HostName: "tel-viaje", OS: "iOS", IPs: []string{"100.64.0.40"}, Online: true},
			ips: []string{"100.64.0.40"}, hostname: "tel-viaje", seen: later},
	}, vendor, later)
	if len(res.removed) != 1 || devs[tsID("n2")] != nil {
		t.Errorf("el equipo del tailnet no se unió: removed=%v", res.removed)
	}
	tel := devs[macID("02:00:00:00:00:40")]
	if tel == nil || tel.Tailscale == nil || tel.Tailscale.ID != "n2" {
		t.Errorf("tel = %+v", tel)
	}
	// Un equipo que no se vio en la vuelta conserva sus datos.
	if pc.Tailscale == nil || pc.AutoName != "PC escritorio" {
		t.Errorf("la PC perdió datos en una vuelta sin observaciones: %+v", pc)
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.4": "", "02:00:00:aa:bb:cc": "", "unknown": "", " pc.lan. ": "pc.lan", "Tele living": "Tele living",
	} {
		if got := cleanName(in); got != want {
			t.Errorf("cleanName(%q) = %q, esperaba %q", in, got, want)
		}
	}
	if normHost("PC-Escritorio.example.ts.net") != "pcescritorio" {
		t.Error(normHost("PC-Escritorio.example.ts.net"))
	}
}

// ---------- conexiones ----------

func TestConnSnapshot(t *testing.T) {
	entries := parseConntrack(fixture(t, "conntrack.txt"))
	dev := &Device{ID: "mpc", Name: "PC escritorio", IPs: []string{"192.0.2.30"}}
	cc := &connCtx{
		selfIPs:    map[string]bool{"192.0.2.2": true},
		containers: map[string]string{"172.18.0.5": "homeassistant", "172.17.0.3": "frigate"},
		devByIP:    map[string]*Device{"192.0.2.30": dev},
		owners:     map[string]owner{"udp/53": {Name: "adguard", Container: true}},
		ipName: func(ip string) (string, string) {
			if ip == "198.51.100.5" {
				return "cdn.example.org", "adguard"
			}
			return "", ""
		},
		serverName: "server",
	}
	tr := &connTracker{}
	t0 := time.Unix(1_765_000_000, 0)
	snap := tr.build(entries, cc, true, t0)
	if !snap.Available || snap.Total != len(entries) || len(snap.Conns) == 0 {
		t.Fatalf("snapshot = %+v", snap)
	}
	for _, c := range snap.Conns {
		if c.Rate != nil {
			t.Fatalf("la primera lectura no tiene velocidad: %+v", c)
		}
	}
	var dnat, named, ctr, dns bool
	for _, c := range snap.Conns {
		if c.Src.DeviceID == "mpc" && c.Dst.Kind == "container" && c.Dst.Name == "homeassistant" && c.NAT {
			dnat = true
		}
		if c.Dst.Name == "cdn.example.org" && c.Dst.NameFrom == "adguard" {
			named = true
		}
		if c.Src.Kind == "container" && c.Src.Name == "frigate" && c.Unreplied {
			ctr = true
		}
		if c.Dst.Kind == "container" && c.Dst.Name == "adguard" && c.Dst.Port == 53 {
			dns = true
		}
	}
	if !dnat || !named || !ctr || !dns {
		t.Errorf("dnat=%v nombre=%v contenedor=%v dns=%v\n%+v", dnat, named, ctr, dns, snap.Conns)
	}
	// Segunda lectura 2 s después con más bytes: velocidad.
	for i := range entries {
		entries[i].Orig.Bytes += 2000
	}
	snap = tr.build(entries, cc, true, t0.Add(2*time.Second))
	found := false
	for _, c := range snap.Conns {
		if c.Rate != nil && *c.Rate == 1000 {
			found = true
		}
	}
	if !found {
		t.Errorf("sin velocidad de 1000 B/s: %+v", snap.Conns)
	}
	if len(snap.Flows) == 0 || snap.Flows[0].Rate == nil {
		t.Errorf("flujos = %+v", snap.Flows)
	}
	for _, f := range snap.Flows {
		if f.Dst.Kind == "internet" && f.Dst.Name != "" && f.Dst.IP != "" {
			t.Errorf("un flujo con nombre no lleva IP: %+v", f)
		}
	}
}

func TestIPNames(t *testing.T) {
	n := newIPNames()
	var mu sync.Mutex
	calls := 0
	n.lookup = func(ctx context.Context, ip string) ([]string, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return []string{"host.example.net."}, nil
	}
	n.learn("198.51.100.1", "example.com")
	if d, from := n.name("198.51.100.1", true); d != "example.com" || from != "adguard" {
		t.Errorf("adguard: %q %q", d, from)
	}
	if d, _ := n.name("198.51.100.2", false); d != "" {
		t.Error("sin rdns no se busca")
	}
	n.name("198.51.100.2", true)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if d, from := n.name("198.51.100.2", true); d == "host.example.net" && from == "dns" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("el DNS inverso no llegó")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if calls != 1 {
		t.Errorf("se buscó %d veces", calls)
	}
}

func TestParseContainers(t *testing.T) {
	b := []byte(`[{"Id":"abc","Names":["/frigate"],"Labels":{"com.docker.compose.project":"nvr"},
		"HostConfig":{"NetworkMode":"bridge"},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.17.0.3"}}}},
		{"Id":"def","Names":["/homeassistant"],"HostConfig":{"NetworkMode":"host"},"NetworkSettings":{"Networks":{"host":{"IPAddress":""}}}}]`)
	cs, err := parseContainers(b)
	if err != nil || len(cs) != 2 || cs[0].Name != "frigate" || cs[0].IPs[0] != "172.17.0.3" || !cs[1].HostNet || cs[0].Project != "nvr" {
		t.Fatalf("%v %+v", err, cs)
	}
	socks := parseProcSockets([]byte("  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 0100007F:0035 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 12345 1 0000000000000000 100 0 0 10 0\n"))
	if len(socks) != 1 || socks[0].port != 53 || socks[0].inode != 12345 {
		t.Errorf("%+v", socks)
	}
}

func TestLinkKind(t *testing.T) {
	for _, c := range []struct {
		attrs     map[string]any
		kind, lbl string
	}{
		{map[string]any{"connection": "wired"}, "wired", "cable"},
		{map[string]any{"connection": "host_5G"}, "wifi", "5 GHz"},
		{map[string]any{"band": "2.4G"}, "wifi", "2,4 GHz"},
		{nil, "lan", ""},
	} {
		if k, l := linkKind(c.attrs); k != c.kind || l != c.lbl {
			t.Errorf("%v → %s %s", c.attrs, k, l)
		}
	}
}

// ---------- base y pruner ----------

func openDB(t *testing.T) db {
	t.Helper()
	d, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := store.Migrate(d, "net", migrations); err != nil {
		t.Fatal(err)
	}
	return db{d}
}

func TestStoreAndPruner(t *testing.T) {
	ctx := context.Background()
	d := openDB(t)
	now := time.Unix(1_765_000_800, 0)
	dv := &Device{ID: "m020000000001", MAC: "02:00:00:00:00:01", IP: "192.0.2.5", AutoName: "Tele", AutoKind: KindTV,
		FirstSeen: now.Add(-40 * 24 * time.Hour).UnixMilli(), LastSeen: now.Add(-40 * 24 * time.Hour).UnixMilli(),
		Net: "lan", IPs: []string{"192.0.2.5"}, Ports: []Port{{Port: 8009, Proto: "tcp"}}, Sources: []string{"neigh"}}
	if err := d.saveDevice(ctx, dv); err != nil {
		t.Fatal(err)
	}
	fresh := *dv
	fresh.ID, fresh.LastSeen = "m020000000002", now.UnixMilli()
	if err := d.saveDevice(ctx, &fresh); err != nil {
		t.Fatal(err)
	}
	got, err := d.loadDevices(ctx)
	if err != nil || len(got) != 2 || got[dv.ID].AutoName != "Tele" || len(got[dv.ID].Ports) != 1 {
		t.Fatalf("%v %+v", err, got)
	}
	if err := d.saveOverride(ctx, fresh.ID, Override{Name: "Tele living"}, now); err != nil {
		t.Fatal(err)
	}
	ov, _ := d.loadOverrides(ctx)
	if ov[fresh.ID].Name != "Tele living" {
		t.Errorf("override = %+v", ov)
	}
	// Presencia: tres franjas en la misma hora → media hora.
	for _, m := range []int{0, 10, 20} {
		if err := d.markPresent(ctx, []string{fresh.ID}, now.Add(time.Duration(m)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	_ = d.markPresent(ctx, []string{fresh.ID}, now) // repetida: no suma
	p, err := d.presence(ctx, fresh.ID, now.Add(-time.Hour))
	if err != nil || len(p) == 0 {
		t.Fatalf("%v %+v", err, p)
	}
	total := 0.0
	for _, h := range p {
		total += h.Online
	}
	if total < 0.49 || total > 0.51 {
		t.Errorf("presencia = %+v", p)
	}
	// DNS por hora: se suma.
	h := now.Unix() / 3600 * 3600
	_ = d.addDNS(ctx, map[dnsKey]DNSCount{{fresh.ID, h}: {Queries: 3, Blocked: 1}})
	_ = d.addDNS(ctx, map[dnsKey]DNSCount{{fresh.ID, h}: {Queries: 2}, {"ip:192.0.2.9", h}: {Queries: 1}})
	hours, _ := d.dnsHours(ctx, fresh.ID, now.Add(-time.Hour))
	if len(hours) != 1 || hours[0].Queries != 5 || hours[0].Blocked != 1 {
		t.Errorf("dns = %+v", hours)
	}
	all, _ := d.dnsHours(ctx, "", now.Add(-time.Hour))
	if len(all) != 1 || all[0].Queries != 6 {
		t.Errorf("dns total = %+v", all)
	}
	// Historia vieja.
	old := now.Add(-40 * 24 * time.Hour)
	_ = d.markPresent(ctx, []string{dv.ID}, old)
	_ = d.addDNS(ctx, map[dnsKey]DNSCount{{dv.ID, old.Unix() / 3600 * 3600}: {Queries: 9}})
	gone, err := d.cleanup(ctx, 30, now)
	if err != nil || len(gone) != 1 || gone[0] != dv.ID {
		t.Fatalf("cleanup: %v %v", err, gone)
	}
	got, _ = d.loadDevices(ctx)
	if len(got) != 1 {
		t.Errorf("quedaron %d equipos", len(got))
	}
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM net_presence WHERE device=?`, dv.ID).Scan(&n)
	if n != 0 {
		t.Errorf("quedó presencia vieja")
	}
	// Pruner del presupuesto: borra lo más viejo de las dos tablas.
	for i := 0; i < 200; i++ {
		_ = d.markPresent(ctx, []string{fresh.ID}, now.Add(time.Duration(-i)*10*time.Minute))
	}
	var before int
	d.QueryRow(`SELECT COUNT(*) FROM net_presence`).Scan(&before)
	if err := d.prune(ctx, 200); err != nil {
		t.Fatal(err)
	}
	var after int
	d.QueryRow(`SELECT COUNT(*) FROM net_presence`).Scan(&after)
	if after >= before {
		t.Errorf("el pruner no borró: %d → %d", before, after)
	}
	var newest int64
	d.QueryRow(`SELECT MAX(ts) FROM net_presence`).Scan(&newest)
	if newest != now.Add(20*time.Minute).Unix()/slot*slot {
		t.Errorf("el pruner borró lo nuevo: %d de %d quedan, max %d", after, before, newest)
	}
}

// ---------- módulo de punta a punta, con fuentes falsas ----------

type memLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *memLog) Log(level, module, msg string, kv ...any) {
	l.mu.Lock()
	l.lines = append(l.lines, msg)
	l.mu.Unlock()
}

func (l *memLog) has(s string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, x := range l.lines {
		if x == s {
			return true
		}
	}
	return false
}

func newTestModule(t *testing.T) (*Module, *memLog, *core.Bus) {
	t.Helper()
	d := openDB(t)
	settings := map[string][]byte{}
	var mu sync.Mutex
	lg := &memLog{}
	bus := core.NewBus()
	env := core.Env{
		DB: d.DB, Bus: bus, Log: lg, DataDir: t.TempDir(), Prune: core.NewBudget(),
		Settings: &core.Store{
			Get: func(k string) ([]byte, bool) {
				mu.Lock()
				defer mu.Unlock()
				v, ok := settings[k]
				return v, ok
			},
			Set: func(k string, v []byte) error {
				mu.Lock()
				defer mu.Unlock()
				settings[k] = v
				return nil
			},
			Secret: func(k string) (string, bool) { return "", false },
		},
	}
	m := New(env).(*Module)
	_, ipnet, _ := net.ParseCIDR("192.0.2.2/24")
	ipnet.IP = net.ParseIP("192.0.2.2")
	m.iface = func() (string, string, *net.IPNet, string) { return "eth0", "192.0.2.1", ipnet, "02:00:00:00:00:02" }
	m.hostname = func() (string, error) { return "server", nil }
	m.readNeigh = func(ctx context.Context) ([]neighEntry, error) {
		return []neighEntry{
			{IP: "192.0.2.1", MAC: "02:00:00:00:00:01", Dev: "eth0", State: "REACHABLE"},
			{IP: "192.0.2.10", MAC: "b8:27:eb:00:00:10", Dev: "eth0", State: "REACHABLE"},
			{IP: "172.17.0.3", MAC: "02:42:ac:11:00:03", Dev: "docker0", State: "REACHABLE"},
		}, nil
	}
	m.readTS = func(ctx context.Context) ([]byte, error) { return nil, errors.New("no hay tailscale") }
	m.nmapBin = func() string { return "" }
	m.readCT = func() ([]byte, error) { return fixture(t, "conntrack.txt"), nil }
	m.ctAcct = func() bool { return true }
	m.side.containers = func(ctx context.Context) ([]container, error) {
		return []container{{ID: "x", Name: "frigate", IPs: []string{"172.17.0.3"}}}, nil
	}
	m.side.procRoot = t.TempDir()
	m.oui.set(map[uint32]string{macKey("b8:27:eb:00:00:00"): "Raspberry Pi Trading Ltd"}, "ieee")
	return m, lg, bus
}

func TestModuleRefresh(t *testing.T) {
	m, lg, bus := newTestModule(t)
	ctx := context.Background()
	now := time.Unix(1_765_000_000, 0)
	m.now = func() time.Time { return now }
	// home publica sus device_tracker; el módulo los recibe por el bus.
	bus.Publish("home.trackers", []map[string]any{{"id": "device_tracker.tele", "name": "Tele living", "state": "home",
		"ip": "192.0.2.50", "mac": "02:00:00:00:00:50", "attrs": map[string]any{"connection": "host_5G"}}})
	bus.Publish("hosts.live.hub", map[string]any{"id": "hub", "name": "hub", "hostname": "hub", "os": "linux", "arch": "arm64",
		"online": true, "last_seen": now.Unix(), "addr": "192.0.2.10"})
	drain(m)
	devCh, unsub := bus.Subscribe(TopicDevices)
	defer unsub()
	m.refresh(ctx)
	devs := m.Devices()
	if len(devs) != 4 {
		t.Fatalf("esperaba 4 equipos (router, server, hub, tele), hay %d: %+v", len(devs), devs)
	}
	if !devs[0].Gateway || devs[0].Kind != KindRouter || !devs[1].Self {
		t.Errorf("orden: %+v", devs[:2])
	}
	byName := map[string]Device{}
	for _, d := range devs {
		byName[d.Name] = d
	}
	if d := byName["Tele living"]; d.Kind != KindTV || !d.Online || d.HA == nil {
		t.Errorf("tele = %+v", d)
	}
	if d := byName["hub"]; d.HostID != "hub" || d.Kind != KindRaspberry {
		t.Errorf("hub = %+v", d)
	}
	if !lg.has("inventario inicial de la red") {
		t.Errorf("logs = %v", lg.lines)
	}
	select {
	case <-devCh:
	case <-time.After(time.Second):
		t.Error("no se publicó net.devices")
	}

	// Corrección del usuario.
	tele := byName["Tele living"]
	if _, err := m.setOverride(ctx, tele.ID, Override{Name: "Tele grande", Kind: KindTV}); err != nil {
		t.Fatal(err)
	}
	// Se va la tele (not_home) y pasan 15 minutos: desconectada y avisada en Logs.
	bus.Publish("home.trackers", []map[string]any{{"id": "device_tracker.tele", "name": "Tele living", "state": "not_home",
		"ip": "192.0.2.50", "mac": "02:00:00:00:00:50"}})
	drain(m)
	now = now.Add(15 * time.Minute)
	m.refresh(ctx)
	tv, _ := m.device(tele.ID)
	if tv.Online || tv.Name != "Tele grande" {
		t.Errorf("tele = %+v", tv)
	}
	if !lg.has("equipo desconectado de la red") {
		t.Errorf("logs = %v", lg.lines)
	}
	// Un equipo nuevo después del inventario inicial va a Logs.
	now = now.Add(15 * time.Minute)
	m.readNeigh = func(ctx context.Context) ([]neighEntry, error) {
		return []neighEntry{{IP: "192.0.2.60", MAC: "02:00:00:00:00:60", Dev: "eth0", State: "REACHABLE"}}, nil
	}
	m.refresh(ctx)
	if !lg.has("equipo nuevo en la red") {
		t.Errorf("logs = %v", lg.lines)
	}

	// Al reiniciar, el inventario y la corrección siguen ahí.
	m2 := New(m.env).(*Module)
	defer m2.unsub()
	if d, ok := m2.device(tele.ID); !ok || d.AutoName != "Tele living" {
		t.Errorf("después de reiniciar: %+v", d)
	}
	if m2.overrides[tele.ID].Name != "Tele grande" {
		t.Errorf("override perdido")
	}

	st := m.Status()
	if st.Subnet != "192.0.2.0/24" || st.Gateway != "192.0.2.1" || st.Devices != 5 {
		t.Errorf("status = %+v", st)
	}
}

func drain(m *Module) {
	for {
		select {
		case e := <-m.events:
			m.takeEvent(e)
		default:
			return
		}
	}
}

func TestAPI(t *testing.T) {
	m, _, _ := newTestModule(t)
	ctx := context.Background()
	m.refresh(ctx)
	mux := http.NewServeMux()
	m.Routes(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	get := func(path string, v any) int {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if v != nil {
			json.NewDecoder(resp.Body).Decode(v)
		}
		return resp.StatusCode
	}
	var devs []Device
	if get("/api/net/devices", &devs) != 200 || len(devs) != 3 {
		t.Fatalf("devices = %+v", devs)
	}
	var det DeviceDetail
	if get("/api/net/device/"+devs[0].ID, &det) != 200 || det.Device.ID != devs[0].ID || det.Presence == nil {
		t.Errorf("detalle = %+v", det)
	}
	if get("/api/net/device/nada", nil) != 404 {
		t.Error("sin 404")
	}
	var snap ConnSnapshot
	if get("/api/net/connections", &snap) != 200 || !snap.Available || len(snap.Conns) == 0 {
		t.Errorf("conexiones = %+v", snap)
	}
	var mp NetMap
	get("/api/net/map", &mp)
	kinds := map[string]bool{}
	for _, n := range mp.Nodes {
		kinds[n.Kind] = true
	}
	if !kinds["internet"] || !kinds["container"] || !kinds[KindRouter] || len(mp.Edges) < 3 {
		t.Errorf("mapa = %+v", mp)
	}
	var dns DNSReport
	if get("/api/net/dns", &dns) != 200 || dns.AdGuard.State != "unconfigured" {
		t.Errorf("dns = %+v", dns)
	}
	put := func(id, body string) (int, map[string]any) {
		req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/net/device/"+id, strings.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	if code, out := put(devs[0].ID, `{"name":"Router de casa","kind":"router"}`); code != 200 || out["name"] != "Router de casa" {
		t.Errorf("PUT = %d %v", code, out)
	}
	if code, _ := put(devs[0].ID, `{"kind":"heladera"}`); code != 400 {
		t.Errorf("tipo inválido = %d", code)
	}
	if code, out := put(devs[0].ID, `{}`); code != 200 || out["override"] != nil {
		t.Errorf("volver a automático = %d %v", code, out)
	}
	resp, _ := http.Post(srv.URL+"/api/net/device/"+devs[0].ID+"/scan", "application/json", nil)
	if resp.StatusCode != 503 {
		t.Errorf("escaneo sin nmap = %d", resp.StatusCode)
	}
	resp.Body.Close()
}

// AdGuard de punta a punta: el registro de consultas se suma por hora y equipo y da nombre a
// las IPs de las conexiones.
func TestAdGuardIngest(t *testing.T) {
	m, _, _ := newTestModule(t)
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "sentinel" || p != "clave" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/control/status":
			w.Write([]byte(`{"version":"v0.107.55"}`))
		case "/control/querylog":
			if r.URL.Query().Get("older_than") != "" {
				w.Write([]byte(`{"data":[],"oldest":""}`))
				return
			}
			w.Write(fixture(t, "adguard_querylog.json"))
		case "/control/clients":
			w.Write(fixture(t, "adguard_clients.json"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	m.env.Settings.Set("net.adguard_url", []byte(`"`+srv.URL+`"`))
	m.env.Settings.Set("net.adguard_user", []byte(`"sentinel"`))
	m.env.Settings.Secret = func(k string) (string, bool) { return "clave", true }
	m.onSetting("net.adguard_url")
	// El registro de prueba es de una fecha fija: el cursor arranca justo antes.
	items, _, err := m.adguard().querylog(ctx, "", "", 500)
	if err != nil || len(items) == 0 {
		t.Fatalf("%v %d", err, len(items))
	}
	oldest := items[len(items)-1].T
	m.now = func() time.Time { return time.UnixMilli(items[0].T).Add(time.Minute) }
	_ = m.db.setMeta(ctx, cursorKey, itoa(oldest-1))
	m.pollAdGuard(ctx)
	if st := m.Status().AdGuard; st.State != "ok" {
		t.Fatalf("adguard = %+v", st)
	}
	hours, _ := m.db.dnsHours(ctx, "", time.UnixMilli(oldest).Add(-2*time.Hour))
	total := 0
	for _, h := range hours {
		total += h.Queries
	}
	if total != len(items) {
		t.Errorf("se sumaron %d de %d consultas", total, len(items))
	}
	// Otra pasada no vuelve a sumar lo mismo.
	m.pollAdGuard(ctx)
	hours, _ = m.db.dnsHours(ctx, "", time.UnixMilli(oldest).Add(-2*time.Hour))
	again := 0
	for _, h := range hours {
		again += h.Queries
	}
	if again != total {
		t.Errorf("se sumó dos veces: %d → %d", total, again)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// Otra interfaz del mismo equipo (la Wi-Fi del server, que solo ve el router por HA) no es un
// equipo aparte: queda en macs e ips del principal.
func TestSecondaryInterface(t *testing.T) {
	now := time.Unix(1_765_000_000, 0)
	none := func(string) string { return "" }
	// Un equipo duplicado que dejó una versión anterior.
	devs := map[string]*Device{
		macID("02:00:00:00:00:b2"): {ID: macID("02:00:00:00:00:b2"), MAC: "02:00:00:00:00:b2", Net: "lan", IP: "192.0.2.2",
			FirstSeen: now.Add(-time.Hour).UnixMilli(), LastSeen: now.Add(-time.Hour).UnixMilli()},
	}
	round := func(t0 time.Time) mergeResult {
		return merge(devs, []obs{
			{src: "self", mac: "02:00:00:00:00:a1", ip: "192.0.2.2", name: "srv-casa", hostname: "srv-casa", seen: t0, self: true, hostID: "server"},
			// La Wi-Fi del server: otra MAC, la misma IP, el nombre en mayúsculas.
			{src: "ha", mac: "02:00:00:00:00:b2", ip: "192.0.2.2", name: "SRV-CASA", hostname: "SRV-CASA",
				ha: &HAInfo{EntityID: "device_tracker.srv_casa", State: "not_home", Changed: t0.Add(-2 * time.Hour).UnixMilli()}},
			// Una tele por cable y su Wi-Fi con la misma IP y el mismo nombre.
			{src: "neigh", mac: "02:00:00:00:00:c3", ip: "192.0.2.50", hostname: "tele-living", seen: t0},
			{src: "ha", mac: "02:00:00:00:00:d4", ip: "192.0.2.50", name: "Tele-Living", ha: &HAInfo{State: "home"}, seen: t0},
			// El mismo nombre con otra IP y sin ser host de Sentinel: son dos equipos.
			{src: "neigh", mac: "02:00:00:00:00:e5", ip: "192.0.2.60", hostname: "celu", seen: t0},
			{src: "ha", mac: "02:00:00:00:00:f6", ip: "192.0.2.61", name: "celu", ha: &HAInfo{State: "home"}, seen: t0},
		}, none, t0)
	}
	res := round(now)
	self := devs[macID("02:00:00:00:00:a1")]
	if self == nil || devs[macID("02:00:00:00:00:b2")] != nil {
		t.Fatalf("la Wi-Fi del server sigue como equipo aparte: %v", keys(devs))
	}
	if !contains(res.removed, macID("02:00:00:00:00:b2")) {
		t.Errorf("el duplicado viejo no se borra: removed=%v", res.removed)
	}
	if len(self.MACs) != 2 || self.MACs[0] != "02:00:00:00:00:a1" || self.MACs[1] != "02:00:00:00:00:b2" || self.IP != "192.0.2.2" || self.AutoName != "srv-casa" {
		t.Errorf("server = macs %v, ip %s, nombre %s", self.MACs, self.IP, self.AutoName)
	}
	tele := devs[macID("02:00:00:00:00:c3")]
	if tele == nil || devs[macID("02:00:00:00:00:d4")] != nil || !contains(tele.MACs, "02:00:00:00:00:d4") {
		t.Errorf("la tele quedó partida: %v", keys(devs))
	}
	if contains(res.added, macID("02:00:00:00:00:d4")) {
		t.Errorf("la segunda interfaz aparece como equipo nuevo: %v", res.added)
	}
	if devs[macID("02:00:00:00:00:e5")] == nil || devs[macID("02:00:00:00:00:f6")] == nil {
		t.Errorf("unió dos equipos con el mismo nombre y distinta IP: %v", keys(devs))
	}
	// Vueltas siguientes: la MAC secundaria va directo al principal, sin crear nada.
	res = round(now.Add(time.Minute))
	if len(res.added) != 0 || len(res.removed) != 0 || devs[macID("02:00:00:00:00:b2")] != nil || len(devs) != 4 {
		t.Errorf("segunda vuelta: added=%v removed=%v equipos=%v", res.added, res.removed, keys(devs))
	}
}

func keys(m map[string]*Device) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	return out
}

// "Última vez" sale de todas las fuentes, pero solo las señales de ahora cuentan para Online.
func TestLastSeenHints(t *testing.T) {
	now := time.Unix(1_765_000_000, 0)
	devs := map[string]*Device{}
	merge(devs, []obs{
		// Salió de casa hace 3 h según el router.
		{src: "ha", mac: "02:00:00:00:00:11", ip: "192.0.2.11", name: "celu",
			ha: &HAInfo{State: "not_home", Changed: now.Add(-3 * time.Hour).UnixMilli()}, hint: now.Add(-3 * time.Hour)},
		// HA se reinició hace un minuto: last_changed es de ahora, pero no dice que esté.
		{src: "ha", mac: "02:00:00:00:00:12", ip: "192.0.2.12", name: "visitas", hint: now.Add(-time.Minute)},
		// Un peer de Tailscale offline que se vio hace 20 min.
		{src: "neigh", mac: "02:00:00:00:00:13", ip: "192.0.2.13"},
		{src: "tailscale", ts: &TSPeer{ID: "n9", HostName: "x", IPs: []string{"192.0.2.13"}}, ips: []string{"192.0.2.13"}, hint: now.Add(-20 * time.Minute)},
	}, func(string) string { return "" }, now)
	cases := map[string]struct {
		last   time.Time
		online bool
	}{
		"02:00:00:00:00:11": {now.Add(-3 * time.Hour), false},
		"02:00:00:00:00:12": {now.Add(-time.Minute), false},
		"02:00:00:00:00:13": {now.Add(-20 * time.Minute), false},
	}
	for mac, want := range cases {
		d := devs[macID(mac)]
		finish(d, nil, 10*time.Minute, now)
		if d.LastSeen != want.last.UnixMilli() || d.Online != want.online {
			t.Errorf("%s: last_seen %v online %v, quiero %v %v", mac, time.UnixMilli(d.LastSeen), d.Online, want.last, want.online)
		}
	}
}

// Un equipo con consultas DNS recientes está online aunque ninguna otra fuente lo vea, y su
// "última vez" es su última consulta.
func TestOnlineByDNS(t *testing.T) {
	m, _, _ := newTestModule(t)
	ctx := context.Background()
	now := time.Unix(1_765_000_000, 0)
	m.now = func() time.Time { return now }
	id := macID("02:00:00:00:00:77")
	m.devs[id] = &Device{ID: id, MAC: "02:00:00:00:00:77", Net: "lan", IP: "192.0.2.77", FirstSeen: now.Add(-48 * time.Hour).UnixMilli()}
	m.refresh(ctx)
	if d, _ := m.device(id); d.Online || d.LastSeen != 0 {
		t.Fatalf("sin señales: %+v", d)
	}
	m.agDevLast[id] = now.Add(-2 * time.Minute)
	m.refresh(ctx)
	d, _ := m.device(id)
	if !d.Online || d.LastSeen != now.Add(-2*time.Minute).UnixMilli() {
		t.Errorf("con una consulta DNS hace 2 min: online %v, last_seen %v", d.Online, time.UnixMilli(d.LastSeen))
	}
}

// El registro de AdGuard se lee cortando en lo ya leído, lo de cada equipo sale de lo leído (no
// se le pide el registro a AdGuard en cada click) y los totales de toda la red, de sus estadísticas.
func TestAdGuardCheap(t *testing.T) {
	m, _, _ := newTestModule(t)
	ctx := context.Background()
	var mu sync.Mutex
	calls := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls[r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/control/status":
			w.Write([]byte(`{"version":"v0.107.55"}`))
		case "/control/querylog":
			if r.URL.Query().Get("older_than") != "" {
				w.Write([]byte(`{"data":[],"oldest":""}`))
				return
			}
			w.Write(fixture(t, "adguard_querylog.json"))
		case "/control/stats":
			w.Write(fixture(t, "adguard_stats.json"))
		case "/control/clients":
			w.Write(fixture(t, "adguard_clients.json"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	m.env.Settings.Set("net.adguard_url", []byte(`"`+srv.URL+`"`))
	m.onSetting("net.adguard_url")
	items, _, err := m.adguard().querylog(ctx, "", "", 500)
	if err != nil {
		t.Fatal(err)
	}
	m.now = func() time.Time { return time.UnixMilli(items[0].T).Add(time.Minute) }
	_ = m.db.setMeta(ctx, cursorKey, itoa(items[len(items)-1].T-1))
	m.refresh(ctx)
	m.pollAdGuard(ctx)
	if got := len(m.recent(nil, 0)); got != len(items) {
		t.Fatalf("buffer: %d de %d", got, len(items))
	}
	calls = map[string]int{}
	m.pollAdGuard(ctx) // nada nuevo: una sola página y nada duplicado
	if calls["/control/querylog"] != 1 || len(m.recent(nil, 0)) != len(items) {
		t.Errorf("segunda lectura: %d pedidos al registro, %d en el buffer", calls["/control/querylog"], len(m.recent(nil, 0)))
	}

	mux := http.NewServeMux()
	m.Routes(mux)
	get := func(path string, v any) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
			t.Fatal(err)
		}
	}
	calls = map[string]int{}
	var all DNSReport
	get("/api/net/dns", &all)
	get("/api/net/dns", &all)
	if all.HoursFrom != "adguard" || all.Queries != 300 || all.Blocked != 5 || len(all.Hours) != 24 || len(all.Recent) != len(items) {
		t.Errorf("toda la red: %s %d/%d, %d horas, %d recientes", all.HoursFrom, all.Queries, all.Blocked, len(all.Hours), len(all.Recent))
	}
	if calls["/control/stats"] != 1 || calls["/control/querylog"] != 0 {
		t.Errorf("pedidos a AdGuard: %v (stats cacheado, sin registro)", calls)
	}
	hub := macID("b8:27:eb:00:00:10") // 192.0.2.10 en el registro de prueba
	var det DeviceDetail
	get("/api/net/device/"+hub, &det)
	var one DNSReport
	get("/api/net/dns?device="+hub, &one)
	if calls["/control/querylog"] != 0 {
		t.Errorf("el detalle pidió el registro a AdGuard: %v", calls)
	}
	if len(det.Queries) == 0 || det.Queries[0].Client != "192.0.2.10" || det.Queries[0].DeviceID != hub || len(det.TopDomains) == 0 {
		t.Errorf("detalle: %+v", det.Queries)
	}
	if one.HoursFrom != "sentinel" || one.From == 0 || one.Queries == 0 || len(one.Recent) != len(det.Queries) {
		t.Errorf("un equipo: %s desde %d, %d consultas, %d recientes", one.HoursFrom, one.From, one.Queries, len(one.Recent))
	}
}
