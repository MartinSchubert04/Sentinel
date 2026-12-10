package netmap

import (
	"net"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Unión del inventario. Cada fuente aporta observaciones (obs) y merge las junta en
// dispositivos: primero las que traen MAC (la MAC es la identidad en la LAN), después las que
// solo traen IP (se buscan por la IP vista en esta vuelta) y por último por nombre de equipo
// (así un peer de Tailscale se reconoce como la PC de la LAN con el mismo hostname). Un peer
// de Tailscale que no coincide con nada queda como equipo propio del tailnet.

// obs es lo que una fuente sabe de un equipo en esta vuelta.
type obs struct {
	src      string // neigh | nmap | ha | adguard | tailscale | sentinel | self
	mac, ip  string
	ips      []string // otras IPs (Tailscale)
	name     string   // nombre "de persona" (el de HA, AdGuard, Sentinel)
	hostname string   // nombre del equipo en la red
	vendor   string   // el fabricante que dijo nmap
	seen     time.Time
	gateway  bool
	self     bool
	ts       *TSPeer
	ha       *HAInfo
	hostID   string
	hostOS   string
	hostArch string
}

// namePriority: de qué fuente se prefiere el nombre automático.
var namePriority = []string{"sentinel", "ha", "adguard", "tailscale", "dns"}

// accum junta lo de una vuelta para un equipo.
type accum struct {
	names    map[string]string
	hostname string
	ip       string
	ips      []string
	vendor   string
	seen     time.Time
	sources  map[string]bool
	ts       *TSPeer
	ha       *HAInfo
	hostID   string
	hostOS   string
	hostArch string
	self     bool
	gateway  bool
}

func (a *accum) add(o obs) {
	a.sources[o.src] = true
	if o.seen.After(a.seen) {
		a.seen = o.seen
	}
	if n := cleanName(o.name); n != "" {
		src := o.src
		if src == "self" {
			src = "sentinel"
		}
		if _, ok := a.names[src]; !ok {
			a.names[src] = n
		}
	}
	if h := cleanName(o.hostname); h != "" {
		if a.hostname == "" {
			a.hostname = h
		}
		if _, ok := a.names["dns"]; !ok {
			a.names["dns"] = h
		}
	}
	if o.ip != "" && o.src != "tailscale" && (a.ip == "" || o.src == "neigh" || o.src == "self") {
		a.ip = o.ip
	}
	for _, ip := range o.ips {
		if !contains(a.ips, ip) {
			a.ips = append(a.ips, ip)
		}
	}
	if o.vendor != "" && a.vendor == "" {
		a.vendor = o.vendor
	}
	if o.ts != nil {
		a.ts = o.ts
		if o.ts.HostName != "" {
			a.names["tailscale"] = o.ts.HostName
		}
	}
	if o.ha != nil {
		a.ha = o.ha
	}
	if o.hostID != "" {
		a.hostID, a.hostOS, a.hostArch = o.hostID, o.hostOS, o.hostArch
	}
	a.self = a.self || o.self
	a.gateway = a.gateway || o.gateway
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var (
	reMACish = regexp.MustCompile(`(?i)^([0-9a-f]{2}[:-]){5}[0-9a-f]{2}$`)
	reUnsafe = regexp.MustCompile(`[^a-z0-9]+`)
)

// cleanName descarta nombres que no dicen nada (una IP, una MAC, "unknown").
func cleanName(s string) string {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "."))
	switch strings.ToLower(s) {
	case "", "unknown", "localhost", "*", "-", "none", "null":
		return ""
	}
	if net.ParseIP(s) != nil || reMACish.MatchString(s) {
		return ""
	}
	return s
}

// normHost deja un nombre de equipo comparable: minúsculas, sin dominio ni símbolos.
func normHost(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if net.ParseIP(s) != nil {
		return ""
	}
	s, _, _ = strings.Cut(s, ".")
	return reUnsafe.ReplaceAllString(s, "")
}

// macID es el id de un equipo con MAC.
func macID(mac string) string { return "m" + strings.ReplaceAll(mac, ":", "") }

// tsID es el id de un equipo que solo está en el tailnet.
func tsID(peerID string) string {
	return "t" + reUnsafe.ReplaceAllString(strings.ToLower(peerID), "")
}

// mergeResult dice qué cambió en la vuelta.
type mergeResult struct {
	added   []string
	removed []string        // equipos del tailnet que resultaron ser uno de la LAN
	touched map[string]bool // equipos con alguna observación en esta vuelta
}

// merge aplica las observaciones a devs. vendorOf busca el fabricante de una MAC.
func merge(devs map[string]*Device, list []obs, vendorOf func(string) string, now time.Time) mergeResult {
	res := mergeResult{touched: map[string]bool{}}
	acc := map[string]*accum{}
	get := func(id string) *accum {
		a := acc[id]
		if a == nil {
			a = &accum{names: map[string]string{}, sources: map[string]bool{}}
			acc[id] = a
		}
		return a
	}
	create := func(id, mac, network string) {
		if _, ok := devs[id]; ok {
			return
		}
		devs[id] = &Device{ID: id, MAC: mac, Net: network, FirstSeen: now.UnixMilli(), IPs: []string{}, Ports: []Port{}, Sources: []string{}}
		res.added = append(res.added, id)
	}

	ipIdx := map[string]string{}
	selfID := ""
	// 1. Con MAC.
	for _, o := range list {
		if o.mac == "" {
			continue
		}
		id := macID(o.mac)
		create(id, o.mac, "lan")
		get(id).add(o)
		if o.ip != "" {
			ipIdx[o.ip] = id
		}
		if o.self {
			selfID = id
		}
	}
	// IPs guardadas de equipos de la LAN, para lo que no se vio por MAC en esta vuelta
	// (solo si la IP no la tomó otro equipo).
	stored := map[string]string{}
	for id, d := range devs {
		if d.Net == "lan" && d.IP != "" {
			if old, ok := stored[d.IP]; !ok || devs[old].LastSeen < d.LastSeen {
				stored[d.IP] = id
			}
		}
	}
	hostIdx := map[string]string{}
	addHost := func(h, id string) {
		if k := normHost(h); k != "" {
			if old, ok := hostIdx[k]; !ok || (strings.HasPrefix(old, "t") && strings.HasPrefix(id, "m")) {
				hostIdx[k] = id
			}
		}
	}
	for id, d := range devs {
		addHost(d.Hostname, id)
	}
	for id, a := range acc {
		addHost(a.hostname, id)
		for _, n := range a.names {
			addHost(n, id)
		}
	}

	// 2. Sin MAC: por IP, por "es el server", por nombre; Tailscale crea su propio equipo.
	for _, o := range list {
		if o.mac != "" {
			continue
		}
		id := ""
		if o.self && selfID != "" {
			id = selfID
		}
		for _, ip := range append([]string{o.ip}, o.ips...) {
			if id != "" || ip == "" {
				break
			}
			if x, ok := ipIdx[ip]; ok {
				id = x
			} else if x, ok := stored[ip]; ok {
				id = x
			}
		}
		if id == "" {
			for _, h := range []string{o.hostname, o.name} {
				if x, ok := hostIdx[normHost(h)]; ok && normHost(h) != "" {
					id = x
					break
				}
			}
		}
		if o.ts != nil && !o.ts.Self {
			own := tsID(o.ts.ID)
			if id != "" && id != own && strings.HasPrefix(id, "m") {
				if _, ok := devs[own]; ok {
					res.removed = append(res.removed, own)
				}
			} else if id == "" || id == own {
				id = own
				create(id, "", "tailscale")
			}
		}
		if id == "" {
			continue
		}
		get(id).add(o)
		for _, ip := range append([]string{o.ip}, o.ips...) {
			if ip != "" {
				if _, ok := ipIdx[ip]; !ok {
					ipIdx[ip] = id
				}
			}
		}
	}
	for _, id := range res.removed {
		delete(devs, id)
		delete(acc, id)
	}

	// 3. Aplicar.
	for id, a := range acc {
		d := devs[id]
		if d == nil {
			continue
		}
		res.touched[id] = true
		d.Sources = d.Sources[:0]
		for s := range a.sources {
			d.Sources = append(d.Sources, s)
		}
		sort.Strings(d.Sources)
		if a.ip != "" {
			d.IP = a.ip
		}
		ips := []string{}
		if d.IP != "" {
			ips = append(ips, d.IP)
		}
		for _, ip := range a.ips {
			if !contains(ips, ip) {
				ips = append(ips, ip)
			}
		}
		d.IPs = ips
		if d.IP == "" && len(ips) > 0 {
			d.IP = ips[0]
		}
		if d.MAC != "" {
			d.RandomMAC = randomMAC(d.MAC)
			if v := vendorOf(d.MAC); v != "" {
				d.Vendor = v
			} else if a.vendor != "" {
				d.Vendor = a.vendor
			}
		}
		if a.hostname != "" {
			d.Hostname = a.hostname
		}
		d.Tailscale, d.HA = a.ts, a.ha
		d.HostID, d.hostOS, d.hostArch = a.hostID, a.hostOS, a.hostArch
		d.Self, d.Gateway = a.self, a.gateway
		if ms := a.seen.UnixMilli(); !a.seen.IsZero() && ms > d.LastSeen {
			d.LastSeen = ms
		}
		d.AutoName, d.NameFrom = "", ""
		for _, src := range namePriority {
			if n := a.names[src]; n != "" {
				d.AutoName, d.NameFrom = n, src
				break
			}
		}
		if d.HostID != "" && a.names["sentinel"] == "" {
			d.AutoName, d.NameFrom = d.HostID, "sentinel"
		}
	}
	for _, d := range devs {
		if d.AutoName == "" {
			switch {
			case d.Vendor != "" && d.IP != "":
				d.AutoName, d.NameFrom = d.Vendor+" ("+d.IP+")", "vendor"
			case d.IP != "":
				d.AutoName, d.NameFrom = "Equipo "+d.IP, "ip"
			default:
				d.AutoName, d.NameFrom = d.ID, "ip"
			}
		}
	}
	sort.Strings(res.added)
	return res
}

// finish completa lo que depende de los settings y del usuario: tipo, nombre visible, en línea.
func finish(d *Device, ov *Override, offlineAfter time.Duration, now time.Time) {
	in := kindInput{
		Vendor: d.Vendor, Ports: d.Ports, Gateway: d.Gateway, Self: d.Self, RandomMAC: d.RandomMAC,
		HostOS: d.hostOS, HostArch: d.hostArch,
	}
	for _, n := range []string{d.AutoName, d.Hostname} {
		if n != "" && d.NameFrom != "vendor" && d.NameFrom != "ip" {
			in.Names = append(in.Names, n)
		}
	}
	if d.Tailscale != nil {
		in.TSOS = d.Tailscale.OS
		in.Names = append(in.Names, d.Tailscale.HostName)
	}
	if d.HA != nil {
		in.HAAttrs = d.HA.Attrs
		in.Names = append(in.Names, d.HA.Name)
	}
	if d.HostID != "" {
		in.Names = append(in.Names, d.HostID)
	}
	d.AutoKind, d.KindWhy = classify(in)
	d.Name, d.Kind, d.Override = d.AutoName, d.AutoKind, nil
	if ov != nil && (ov.Name != "" || ov.Kind != "") {
		o := *ov
		d.Override = &o
		if o.Name != "" {
			d.Name = o.Name
		}
		if o.Kind != "" {
			d.Kind = o.Kind
		}
	}
	switch {
	case d.Self:
		d.Online = true
	case d.Net == "tailscale":
		d.Online = d.Tailscale != nil && d.Tailscale.Online
	default:
		d.Online = d.LastSeen > 0 && now.Sub(time.UnixMilli(d.LastSeen)) < offlineAfter
	}
	if d.IPs == nil {
		d.IPs = []string{}
	}
	if d.Ports == nil {
		d.Ports = []Port{}
	}
	if d.Sources == nil {
		d.Sources = []string{}
	}
}
