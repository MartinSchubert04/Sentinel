package netmap

import (
	"context"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Conexiones vivas del server, de nf_conntrack. Cada entrada tiene la tupla original (quien
// abrió la conexión) y la de respuesta; si la respuesta viene de otra IP es NAT (un puerto
// publicado de Docker que va a un contenedor, o un contenedor que sale a internet).

const (
	maxConns = 300
	maxFlows = 40
)

// connCtx es lo que hace falta para ponerle nombre a cada lado.
type connCtx struct {
	selfIPs    map[string]bool
	containers map[string]string // IP → nombre
	devByIP    map[string]*Device
	owners     map[string]owner                    // "tcp/puerto" → dueño (red del host)
	ipName     func(ip string) (name, from string) // nombre de una IP de internet
	serverName string
}

func (c *connCtx) endpoint(ip string, port int, proto string, localPort int) Endpoint {
	e := Endpoint{IP: ip, Port: port}
	parsed := net.ParseIP(ip)
	switch {
	case c.containers[ip] != "":
		e.Kind, e.Name = "container", c.containers[ip]
	case c.selfIPs[ip] || (parsed != nil && parsed.IsLoopback()):
		e.Kind, e.Name = "server", c.serverName
		if o, ok := c.owners[proto+"/"+strconv.Itoa(localPort)]; ok && localPort > 0 {
			e.Name = o.Name
			if o.Container {
				e.Kind = "container"
			} else {
				e.Kind = "process"
			}
		}
		if d := c.devByIP[ip]; d != nil {
			e.DeviceID = d.ID
		}
	case c.devByIP[ip] != nil:
		d := c.devByIP[ip]
		e.Kind, e.DeviceID, e.Name = "device", d.ID, d.Name
	case parsed != nil && (parsed.IsPrivate() || parsed.IsLinkLocalUnicast() || isCGNAT(parsed) || parsed.IsMulticast()):
		e.Kind = "other"
	default:
		e.Kind = "internet"
		if c.ipName != nil {
			e.Name, e.NameFrom = c.ipName(ip)
		}
	}
	return e
}

func isCGNAT(ip net.IP) bool {
	v4 := ip.To4()
	return v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64
}

// prevCT es la lectura anterior de una conexión, para calcular la velocidad.
type prevCT struct {
	bytes int64
}

// connTracker guarda la lectura anterior entre snapshots.
type connTracker struct {
	mu   sync.Mutex
	prev map[string]prevCT
	at   time.Time
}

// build arma el snapshot desde las entradas de conntrack. acct dice si el kernel cuenta bytes.
func (t *connTracker) build(entries []ctEntry, cc *connCtx, acct bool, now time.Time) ConnSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	snap := ConnSnapshot{TS: now.UnixMilli(), Available: true, Acct: acct, Total: len(entries),
		Conns: []Conn{}, Flows: []Flow{}, ByProto: map[string]int{}}
	dt := now.Sub(t.at).Seconds()
	havePrev := t.prev != nil && dt > 0.5 && dt < 60
	next := make(map[string]prevCT, len(entries))
	conns := make([]Conn, 0, len(entries))
	for _, e := range entries {
		snap.ByProto[e.Proto]++
		o, r := e.Orig, e.Reply
		if isLoop(o.Src) && isLoop(o.Dst) {
			continue
		}
		c := Conn{
			Proto: e.Proto, State: e.State, Assured: e.Assured, Unreplied: e.Unreplied,
			BytesOut: o.Bytes, BytesIn: r.Bytes, PktsOut: o.Packets, PktsIn: r.Packets,
			NAT: r.Src != o.Dst || r.Dst != o.Src,
		}
		c.Src = cc.endpoint(o.Src, o.Sport, e.Proto, o.Sport)
		dst := o.Dst
		dport := o.Dport
		// DNAT (puerto publicado de Docker): el que contesta es el contenedor.
		if r.Src != o.Dst && cc.containers[r.Src] != "" {
			dst = r.Src
		}
		c.Dst = cc.endpoint(dst, dport, e.Proto, dport)
		if c.Dst.IP != o.Dst {
			c.Dst.IP = o.Dst
		}
		if acct {
			k := e.key()
			total := o.Bytes + r.Bytes
			next[k] = prevCT{bytes: total}
			if havePrev {
				var rate float64
				if p, ok := t.prev[k]; ok {
					rate = float64(max(total-p.bytes, 0)) / dt
				} else {
					rate = float64(total) / dt // apareció en este intervalo
				}
				c.Rate = &rate
			}
		}
		conns = append(conns, c)
	}
	if acct {
		t.prev, t.at = next, now
	}

	// Flujos: origen → destino (el nombre si es de internet, si no la IP o el equipo).
	type fkey struct{ src, dst string }
	flows := map[fkey]*Flow{}
	ports := map[fkey]map[int]int{}
	for _, c := range conns {
		k := fkey{label(c.Src), label(c.Dst)}
		f := flows[k]
		if f == nil {
			s, d := c.Src, c.Dst
			s.Port = 0
			if d.Name != "" && d.Kind == "internet" {
				d.IP = ""
			}
			f = &Flow{Src: s, Dst: d}
			flows[k] = f
			ports[k] = map[int]int{}
		}
		f.Conns++
		f.Bytes += c.BytesOut + c.BytesIn
		if c.Rate != nil {
			r := *c.Rate
			if f.Rate != nil {
				r += *f.Rate
			}
			f.Rate = &r
		}
		ports[k][c.Dst.Port]++
	}
	for k, f := range flows {
		best, n := 0, -1
		for p, c := range ports[k] {
			if c > n || (c == n && p < best) {
				best, n = p, c
			}
		}
		f.Dst.Port = best
		snap.Flows = append(snap.Flows, *f)
	}
	sort.Slice(snap.Flows, func(i, j int) bool { return flowLess(snap.Flows[i], snap.Flows[j]) })
	if len(snap.Flows) > maxFlows {
		snap.Flows = snap.Flows[:maxFlows]
	}
	sort.SliceStable(conns, func(i, j int) bool {
		ri, rj := rateOf(conns[i].Rate), rateOf(conns[j].Rate)
		if ri != rj {
			return ri > rj
		}
		return conns[i].BytesOut+conns[i].BytesIn > conns[j].BytesOut+conns[j].BytesIn
	})
	if len(conns) > maxConns {
		conns = conns[:maxConns]
	}
	snap.Conns = conns
	return snap
}

func flowLess(a, b Flow) bool {
	if ra, rb := rateOf(a.Rate), rateOf(b.Rate); ra != rb {
		return ra > rb
	}
	if a.Bytes != b.Bytes {
		return a.Bytes > b.Bytes
	}
	if a.Conns != b.Conns {
		return a.Conns > b.Conns
	}
	return label(a.Src)+label(a.Dst) < label(b.Src)+label(b.Dst)
}

func rateOf(r *float64) float64 {
	if r == nil {
		return 0
	}
	return *r
}

func label(e Endpoint) string {
	switch {
	case e.DeviceID != "" && e.Kind == "device":
		return "d:" + e.DeviceID
	case e.Kind == "container" || e.Kind == "process":
		return e.Kind + ":" + e.Name
	case e.Kind == "server":
		return "server"
	case e.Kind == "internet" && e.Name != "":
		return "n:" + e.Name
	}
	return "ip:" + e.IP
}

func isLoop(ip string) bool {
	p := net.ParseIP(ip)
	return p != nil && p.IsLoopback()
}

// localIPs devuelve las IPs de todas las interfaces del server.
func localIPs() map[string]bool {
	out := map[string]bool{}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return out
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			out[n.IP.String()] = true
		}
	}
	return out
}

// ipNames es la caché IP → nombre: lo que resolvió AdGuard y el DNS inverso.
type ipNames struct {
	mu      sync.Mutex
	adguard map[string]string // IP → dominio que la devolvió
	order   []string          // para descartar los más viejos
	rdns    map[string]rdnsEntry
	pending map[string]bool
	sem     chan struct{}
	lookup  func(ctx context.Context, ip string) ([]string, error)
}

type rdnsEntry struct {
	name string
	at   time.Time
}

const maxIPNames = 20000

func newIPNames() *ipNames {
	return &ipNames{adguard: map[string]string{}, rdns: map[string]rdnsEntry{}, pending: map[string]bool{},
		sem: make(chan struct{}, 4), lookup: net.DefaultResolver.LookupAddr}
}

// learn anota el dominio que devolvió una IP (del registro de AdGuard).
func (n *ipNames) learn(ip, domain string) {
	if ip == "" || domain == "" || net.ParseIP(ip) == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, ok := n.adguard[ip]; !ok {
		n.order = append(n.order, ip)
	}
	n.adguard[ip] = domain
	if len(n.order) > maxIPNames {
		drop := n.order[:len(n.order)-maxIPNames]
		for _, x := range drop {
			delete(n.adguard, x)
		}
		n.order = append([]string{}, n.order[len(drop):]...)
	}
}

// name devuelve el nombre conocido; si no hay y rdns está activo, lo busca en segundo plano
// (la próxima lectura ya lo tiene).
func (n *ipNames) name(ip string, rdns bool) (string, string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if d, ok := n.adguard[ip]; ok {
		return d, "adguard"
	}
	if e, ok := n.rdns[ip]; ok && time.Since(e.at) < time.Hour {
		if e.name == "" {
			return "", ""
		}
		return e.name, "dns"
	}
	if rdns && !n.pending[ip] && len(n.pending) < 64 {
		n.pending[ip] = true
		go n.resolve(ip)
	}
	return "", ""
}

func (n *ipNames) resolve(ip string) {
	n.sem <- struct{}{}
	defer func() { <-n.sem }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	names, _ := n.lookup(ctx, ip)
	name := ""
	if len(names) > 0 {
		name = cleanName(names[0])
	}
	n.mu.Lock()
	delete(n.pending, ip)
	if len(n.rdns) > maxIPNames {
		n.rdns = map[string]rdnsEntry{}
	}
	n.rdns[ip] = rdnsEntry{name: name, at: time.Now()}
	n.mu.Unlock()
}
