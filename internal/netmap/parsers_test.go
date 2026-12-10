package netmap

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseConntrack(t *testing.T) {
	got := parseConntrack(fixture(t, "conntrack.txt"))
	if len(got) != 8 {
		t.Fatalf("entradas = %d, quiero 8: %+v", len(got), got)
	}
	tcp := got[0]
	want := ctEntry{Family: "ipv4", Proto: "tcp", State: "ESTABLISHED", Assured: true,
		Orig:  ctTuple{Src: "192.0.2.10", Dst: "198.51.100.5", Sport: 51234, Dport: 443, Packets: 10, Bytes: 1200, HasAcct: true},
		Reply: ctTuple{Src: "198.51.100.5", Dst: "192.0.2.10", Sport: 443, Dport: 51234, Packets: 8, Bytes: 4000, HasAcct: true}}
	if !reflect.DeepEqual(tcp, want) {
		t.Errorf("tcp:\n got %+v\nwant %+v", tcp, want)
	}
	udp := got[1]
	if udp.Proto != "udp" || udp.State != "" || udp.Orig.Dport != 53 || udp.Reply.Bytes != 120 || udp.Assured {
		t.Errorf("udp: %+v", udp)
	}
	unr := got[2]
	if !unr.Unreplied || unr.Orig.HasAcct || unr.Reply.Dst != "192.0.2.2" || unr.Orig.Src != "172.17.0.3" {
		t.Errorf("unreplied: %+v", unr)
	}
	icmp := got[3]
	if icmp.Proto != "icmp" || icmp.Orig.Sport != 0 || icmp.Orig.Dport != 0 || icmp.Orig.Bytes != 84 {
		t.Errorf("icmp: %+v", icmp)
	}
	nat := got[4]
	if nat.State != "TIME_WAIT" || nat.Reply.Src != "172.18.0.5" || nat.Orig.Dst != "192.0.2.2" {
		t.Errorf("dnat: %+v", nat)
	}
	v6 := got[5]
	if v6.Family != "ipv6" || v6.Orig.Src != "2001:db8::10" || v6.Orig.Dport != 22 || v6.Reply.Bytes != 9000 {
		t.Errorf("ipv6: %+v", v6)
	}
	if got[6].State != "SYN_SENT" || !got[6].Unreplied {
		t.Errorf("syn_sent: %+v", got[6])
	}
	if got[7].Proto != "unknown" {
		t.Errorf("proto desconocido: %+v", got[7])
	}
	if tcp.key() == got[1].key() || tcp.key() != parseConntrack(fixture(t, "conntrack.txt"))[0].key() {
		t.Error("key no es estable o no distingue")
	}
	if len(parseConntrack(nil)) != 0 {
		t.Error("vacío")
	}
}

func TestParseNeigh(t *testing.T) {
	got, err := parseIPNeighJSON(fixture(t, "neigh.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := []neighEntry{
		{IP: "192.0.2.1", MAC: "02:00:00:00:00:01", Dev: "eth0", State: "REACHABLE"},
		{IP: "192.0.2.10", MAC: "b8:27:eb:00:00:10", Dev: "eth0", State: "STALE"},
		{IP: "192.0.2.13", MAC: "02:00:00:00:00:13", Dev: "eth0", State: "DELAY"},
		{IP: "2001:db8::20", MAC: "02:00:00:00:00:20", Dev: "eth0", State: "REACHABLE"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("neigh:\n got %+v\nwant %+v", got, want)
	}
	if _, err := parseIPNeighJSON([]byte("no json")); err == nil {
		t.Error("quería error")
	}
	arp := parseProcARP(fixture(t, "arp.txt"))
	wantARP := []neighEntry{
		{IP: "192.0.2.1", MAC: "02:00:00:00:00:01", Dev: "eth0", State: "STALE"},
		{IP: "192.0.2.10", MAC: "b8:27:eb:00:00:10", Dev: "eth0", State: "STALE"},
		{IP: "192.0.2.14", MAC: "02:00:00:00:00:14", Dev: "eth0", State: "PERMANENT"},
	}
	if !reflect.DeepEqual(arp, wantARP) {
		t.Errorf("arp:\n got %+v\nwant %+v", arp, wantARP)
	}
	for s, want := range map[string]bool{"REACHABLE": true, "DELAY": true, "PROBE": true, "PERMANENT": true, "STALE": false, "FAILED": false, "": false} {
		if neighActive(s) != want {
			t.Errorf("neighActive(%q) = %v", s, !want)
		}
	}
}

func TestParseRoute(t *testing.T) {
	iface, gw := parseRoute(fixture(t, "route.txt"))
	if iface != "eth0" || gw != "192.0.2.1" {
		t.Errorf("route = %q %q", iface, gw)
	}
	if i, g := parseRoute([]byte("Iface\tDestination\n")); i != "" || g != "" {
		t.Errorf("sin ruta por defecto: %q %q", i, g)
	}
}

func TestSubnetSize(t *testing.T) {
	for cidr, want := range map[string]int{"192.0.2.0/24": 256, "192.0.2.0/22": 1024, "192.0.2.7/32": 1, "2001:db8::/64": 1 << 30} {
		n, err := subnetSize(cidr)
		if err != nil || n != want {
			t.Errorf("subnetSize(%q) = %d, %v; quiero %d", cidr, n, err, want)
		}
	}
	if _, err := subnetSize("192.0.2.0"); err == nil {
		t.Error("quería error sin máscara")
	}
}

func TestParseNmap(t *testing.T) {
	hosts, err := parseNmapXML(fixture(t, "nmap_sn.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 3 {
		t.Fatalf("hosts = %d", len(hosts))
	}
	if h := hosts[0]; h.IP != "192.0.2.1" || h.MAC != "02:00:00:00:00:01" || h.Vendor != "Example Networks" || h.Hostname != "router.example.lan" || !h.Up {
		t.Errorf("router: %+v", h)
	}
	if h := hosts[1]; h.MAC != "b8:27:eb:00:00:10" || h.Hostname != "" {
		t.Errorf("pi: %+v", h)
	}
	if h := hosts[2]; h.MAC != "" || h.Hostname != "server.example.lan" {
		t.Errorf("server: %+v", h)
	}
	ports, err := parseNmapXML(fixture(t, "nmap_ports.xml"))
	if err != nil || len(ports) != 1 {
		t.Fatalf("puertos: %v %d", err, len(ports))
	}
	want := []Port{{80, "tcp", "http"}, {631, "tcp", "ipp"}, {9100, "tcp", "jetdirect"}}
	if !reflect.DeepEqual(ports[0].Ports, want) {
		t.Errorf("puertos = %+v", ports[0].Ports)
	}
	if _, err := parseNmapXML([]byte("<nmaprun><host>")); err == nil {
		t.Error("quería error con XML roto")
	}
	if a := pingScanArgs("192.0.2.0/24"); a[0] != "-sn" || a[len(a)-1] != "192.0.2.0/24" || hasArg(a, "-n") {
		t.Errorf("pingScanArgs = %v", a)
	}
	if a := portScanArgs("192.0.2.40"); !hasArg(a, "--open") || a[len(a)-1] != "192.0.2.40" {
		t.Errorf("portScanArgs = %v", a)
	}
}

func hasArg(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestMAC(t *testing.T) {
	for in, want := range map[string]string{
		"B8:27:EB:00:00:10": "b8:27:eb:00:00:10", "b8-27-eb-00-00-10": "b8:27:eb:00:00:10",
		"b827.eb00.0010": "b8:27:eb:00:00:10", "B827EB000010": "b8:27:eb:00:00:10", "2:0:0:0:0:a": "02:00:00:00:00:0a",
		"": "", "00:00:00:00:00:00": "", "zz:27:eb:00:00:10": "", "b8:27:eb:00:00": "", "b8:27:eb:00:00:10:11": "",
	} {
		if got := normMAC(in); got != want {
			t.Errorf("normMAC(%q) = %q, quiero %q", in, got, want)
		}
	}
	if !randomMAC("02:00:00:00:00:01") || !randomMAC("DA:00:00:00:00:01") || randomMAC("b8:27:eb:00:00:10") || randomMAC("x") {
		t.Error("randomMAC")
	}
	if macKey("b8:27:eb:00:00:10") != 0xb827eb || macKey("nada") != 0 {
		t.Error("macKey")
	}
}

func TestOUI(t *testing.T) {
	f, _ := os.Open(filepath.Join("testdata", "oui.csv"))
	defer f.Close()
	m, err := parseOUICSV(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 4 || m[0xb827eb] != "Raspberry Pi Foundation" || m[0xa0b1c2] != "TP-LINK TECHNOLOGIES CO.,LTD." {
		t.Errorf("csv = %v", m)
	}
	np := parseNmapPrefixes(strings.NewReader(string(fixture(t, "nmap-mac-prefixes"))))
	if len(np) != 3 || np[0x24a160] != "Espressif" || np[0x001a11] != "Google" {
		t.Errorf("nmap-mac-prefixes = %v", np)
	}
	db := newOUIDB()
	if db.info().State != "missing" || db.lookup("b8:27:eb:00:00:10") != "" {
		t.Error("base vacía")
	}
	db.setDownloading()
	if db.info().State != "downloading" {
		t.Error("downloading")
	}
	db.setError(errors.New("sin internet"))
	if i := db.info(); i.State != "error" || i.Error != "sin internet" {
		t.Errorf("error: %+v", i)
	}
	db.set(m, "ieee")
	if i := db.info(); i.State != "ready" || i.Source != "ieee" || i.Entries != 4 || i.Error != "" {
		t.Errorf("info = %+v", i)
	}
	for mac, want := range map[string]string{
		"B8:27:EB:12:34:56": "Raspberry Pi Foundation", "dc:a6:32:00:00:01": "Raspberry Pi Trading",
		"a0:b1:c2:00:00:01": "TP-Link", "24:a1:60:00:00:01": "Espressif", "02:00:00:00:00:01": "", "nada": "",
	} {
		if got := db.lookup(mac); got != want {
			t.Errorf("lookup(%q) = %q, quiero %q", mac, got, want)
		}
	}
	db.setError(errors.New("otra vez"))
	if db.info().State != "ready" {
		t.Error("un error nuevo no tiene que tirar la base que ya andaba")
	}
	// Archivo de la IEEE bajado de un server falso: chico, no alcanza las 1000 entradas.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.UserAgent(), "Sentinel") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Write(fixture(t, "oui.csv"))
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "oui.csv")
	if err := downloadOUI(context.Background(), srv.URL, dest); err == nil {
		t.Error("quería error con pocas entradas")
	}
	if _, err := os.Stat(dest); err == nil {
		t.Error("no tenía que dejar el archivo")
	}
	big := &strings.Builder{}
	big.WriteString("Registry,Assignment,Organization Name,Organization Address\n")
	for i := 0; i < 1200; i++ {
		big.WriteString("MA-L," + strings.ToUpper(hex6(i)) + ",Example Org " + hex6(i) + " Inc.,Somewhere\n")
	}
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(big.String())) }))
	defer srv2.Close()
	if err := downloadOUI(context.Background(), srv2.URL, dest); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadOUIFile(dest)
	if err != nil || len(loaded) != 1200 {
		t.Errorf("loadOUIFile: %v %d", err, len(loaded))
	}
}

func hex6(i int) string {
	const h = "0123456789abcdef"
	b := make([]byte, 6)
	for j := 5; j >= 0; j-- {
		b[j] = h[i&0xf]
		i >>= 4
	}
	return string(b)
}

func TestShortVendor(t *testing.T) {
	for in, want := range map[string]string{
		"Raspberry Pi Trading Ltd":            "Raspberry Pi Trading",
		"TP-LINK TECHNOLOGIES CO.,LTD.":       "TP-Link",
		"Espressif Inc.":                      "Espressif",
		"Intel Corporate":                     "Intel Corporate",
		"Apple, Inc.":                         "Apple",
		"SAMSUNG ELECTRO-MECHANICS(THAILAND)": "Samsung Electro-Mechanics(thailand)",
		"Hon Hai Precision Ind. Co.,Ltd.":     "Foxconn",
		"Sony Interactive Entertainment Inc.": "Sony Interactive Entertainment",
		"":                                    "",
	} {
		if got := shortVendor(in); got != want {
			t.Errorf("shortVendor(%q) = %q, quiero %q", in, got, want)
		}
	}
}

func TestTailscale(t *testing.T) {
	self, peers, suffix := parseTSStatus(fixture(t, "ts_status.json"))
	if suffix != "example.ts.net" {
		t.Errorf("suffix = %q", suffix)
	}
	if self == nil || !self.Self || self.HostName != "server" || self.DNSName != "server.example.ts.net" || self.LastSeen != 0 {
		t.Errorf("self = %+v", self)
	}
	if len(peers) != 2 || peers[0].HostName != "Main-PC" || peers[1].HostName != "phone" {
		t.Fatalf("peers = %+v", peers)
	}
	pc, ph := peers[0], peers[1]
	if !pc.Online || !pc.ExitNode || !pc.ExitNodeOption || !pc.Direct || pc.OS != "windows" || pc.RxBytes != 12345 || pc.IPs[0] != "100.64.0.2" || pc.LastSeen != 0 {
		t.Errorf("pc = %+v", pc)
	}
	if ph.Online || ph.Direct || ph.Relay != "sao" || ph.LastSeen == 0 || ph.DNSName != "phone.example.ts.net" {
		t.Errorf("phone = %+v", ph)
	}
	if s, p, x := parseTSStatus([]byte("nada")); s != nil || p != nil || x != "" {
		t.Error("JSON roto")
	}
}

func fakeAdGuard(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "sentinel" || p != "clave" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/control/status":
			w.Write([]byte(`{"version":"v0.107.55","running":true,"protection_enabled":true}`))
		case "/control/querylog":
			if r.URL.Query().Get("limit") != "50" || r.URL.Query().Get("search") != "192.0.2.13" || r.URL.Query().Get("older_than") != "2026-12-10T10:05:00Z" {
				t.Errorf("querylog query = %v", r.URL.RawQuery)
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
}

func TestAdGuard(t *testing.T) {
	srv := fakeAdGuard(t)
	defer srv.Close()
	ctx := context.Background()

	if _, err := newAdGuard(srv.URL, "sentinel", "mala").status(ctx); !errors.Is(err, errAdGuardAuth) {
		t.Errorf("clave mala: %v", err)
	}
	a := newAdGuard(srv.URL+"/", "sentinel", "clave")
	v, err := a.status(ctx)
	if err != nil || v != "0.107.55" {
		t.Errorf("status = %q %v", v, err)
	}

	qs, oldest, err := a.querylog(ctx, "2026-12-10T10:05:00Z", "192.0.2.13", 50)
	if err != nil {
		t.Fatal(err)
	}
	if oldest != "2026-12-10T10:00:00Z" || len(qs) != 3 {
		t.Fatalf("querylog: %q %d", oldest, len(qs))
	}
	q0 := qs[0]
	if q0.Domain != "video.example.com" || q0.Type != "A" || q0.Client != "192.0.2.10" || q0.Blocked || !q0.Cached ||
		q0.Ms != 0.5 || q0.Answer != "cdn.example.net" || len(q0.Answers) != 2 || q0.Answers[1] != "198.51.100.20" ||
		q0.ClientName != "tele" || q0.T != time.Date(2026, 12, 10, 13, 0, 2, 123456789, time.UTC).UnixMilli() {
		t.Errorf("q0 = %+v", q0)
	}
	if !qs[1].Blocked || qs[1].Reason != "FilteredBlackList" || qs[1].Ms != 1.25 || qs[1].ClientName != "" {
		t.Errorf("q1 = %+v", qs[1])
	}
	if qs[2].Blocked || qs[2].Ms != 12.5 || qs[2].Answer != "" {
		t.Errorf("q2 (safe search no es bloqueo) = %+v", qs[2])
	}

	st, err := a.stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Queries != 1500 || st.Blocked != 120 || st.Period != "24 horas" {
		t.Errorf("stats = %+v", st)
	}
	// La serie por hora: 24 puntos, el último es la hora en curso.
	now := time.Date(2026, 12, 10, 15, 42, 0, 0, time.UTC)
	st2, err := a.statsAt(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	hours, q, b, ok := st2.Last24()
	if !ok || len(hours) != 24 || q != 300 || b != 5 || hours[23].T != now.Truncate(time.Hour).UnixMilli() ||
		hours[0].T != now.Truncate(time.Hour).Add(-23*time.Hour).UnixMilli() || hours[23].Queries != 24 || hours[23].Blocked != 3 {
		t.Errorf("serie por hora: ok=%v %d puntos, %d consultas, %d bloqueadas, %+v", ok, len(hours), q, b, hours)
	}
	if _, _, _, ok := (adStats{}).Last24(); ok {
		t.Error("sin serie por hora no hay Last24")
	}
	if st.TopDomains[0] != (DomainCount{"api.example.net", 500}) || st.TopBlocked[0].Domain != "ads.example.org" || st.TopClients[0] != (ClientCount{IP: "192.0.2.10", N: 900}) {
		t.Errorf("tops = %+v %+v %+v", st.TopDomains, st.TopBlocked, st.TopClients)
	}

	cl, err := a.clients(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cl) != 2 || cl[0].Name != "Tele del living" || cl[0].Auto || len(cl[0].IDs) != 2 || !cl[1].Auto || cl[1].Source != "rDNS" || cl[1].IDs[0] != "192.0.2.13" {
		t.Errorf("clients = %+v", cl)
	}

	// Sin usuario no manda Authorization.
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("mandó Authorization sin usuario: %q", r.Header.Get("Authorization"))
		}
		w.Write([]byte(`{"version":"0.107.1"}`))
	}))
	defer srv2.Close()
	if v, err := newAdGuard(srv2.URL, "", "").status(ctx); err != nil || v != "0.107.1" {
		t.Errorf("sin auth: %q %v", v, err)
	}
}

func TestPeriodText(t *testing.T) {
	for h, want := range map[int]string{24: "24 horas", 6: "6 horas", 168: "7 días", 48: "2 días", 0: ""} {
		if got := periodText(timeHours(h)); got != want {
			t.Errorf("periodText(%d h) = %q, quiero %q", h, got, want)
		}
	}
}

func timeHours(h int) time.Duration { return time.Duration(h) * time.Hour }
