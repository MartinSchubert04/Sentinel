// Package netmap es la sección Red (módulo "net"): el inventario de los equipos de la LAN y
// del tailnet, su tipo, el mapa de la red, las conexiones vivas que pasan por el server y el
// DNS de cada equipo.
//
// Inventario (cada 30 s): une la tabla de vecinos del server (`ip -j neigh`, o /proc/net/arp),
// el último escaneo `nmap -sn` de la subred (cada net.scan_every, apagable), los device_tracker
// del router que publica home en home.trackers (sin que home trabaje de más: ver
// internal/home/trackers.go), los clientes y las últimas consultas de AdGuard Home, los peers
// de `tailscale status --json` y los equipos de Sentinel (hosts.live.<id>, con la IP desde la
// que empuja cada agente). La identidad en la LAN es la MAC; lo que trae solo IP se une por
// la IP vista en la misma vuelta y, si no, por el nombre del equipo (así un peer de Tailscale
// es la misma PC de la LAN). El fabricante sale de la lista OUI de la IEEE (bajada una vez a
// DataDir/net/oui.csv; sin internet, la de nmap). El tipo (router, PC, celular, tele...) sale
// de reglas por puerta de enlace, fabricante, nombre, puertos (escaneo a pedido, nunca
// automático), Tailscale y lo que corrigió el usuario (net_overrides).
//
// Un equipo está en línea si alguna fuente lo vio en net.offline_after (también una consulta
// DNS). "Última vez" toma además pistas que no dicen que esté ahora (el last_changed de un
// device_tracker en not_home, el last_seen de Tailscale o del agente). Otra interfaz del mismo
// equipo (mismo nombre que un host de Sentinel, o que otro equipo con la misma IP) se une a él
// (Device.MACs). La presencia se guarda de a 10 minutos (net_presence) y las consultas DNS por
// hora y equipo (net_dns_hour); las dos se podan a net.history_days y por core.Budget. Los
// equipos nuevos y los que se desconectan van a Logs (net.log_presence).
//
// AdGuard: el registro de consultas se lee cada net.dns_every, solo lo nuevo (corta en la
// última leída), y las últimas ringMax quedan en memoria para lo de cada equipo; /control/stats
// (totales y serie por hora de toda la red) se cachea un minuto y los clientes, diez.
//
// Conexiones: /proc/net/nf_conntrack se lee solo mientras alguien mira (topic net.conns cada
// 3 s, o GET /api/net/connections). Cada lado se nombra como equipo de la red, contenedor (por
// IP de Docker, o el contenedor que contesta un puerto publicado), proceso del server (dueño
// del puerto local) o dominio de internet (lo que resolvió AdGuard o DNS inverso cacheado).
// El tráfico por equipo de la LAN no se ve sin el router: solo lo que pasa por el server.
//
// Rutas: GET /api/net/status, /devices, /device/{id}, /connections, /dns, /map;
// PUT /api/net/device/{id} (nombre y tipo); POST /api/net/device/{id}/scan (puertos, a pedido);
// POST /api/net/scan (escanear la LAN ya). Topics: net.devices, net.conns, net.status.
package netmap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

const (
	refreshEvery  = 30 * time.Second
	connsEvery    = 3 * time.Second
	clientsEvery  = 10 * time.Minute
	statsTTL      = time.Minute // /control/stats se pide como mucho una vez por minuto
	ringMax       = 5000        // consultas leídas que se guardan en memoria (para "por equipo")
	pageSize      = 500
	ouiMaxAge     = 90 * 24 * time.Hour
	ouiRetry      = 24 * time.Hour
	maxScanHosts  = 1024
	saveSeenEvery = 5 * time.Minute

	TopicDevices = "net.devices"
	TopicConns   = "net.conns"
	TopicStatus  = "net.status"
)

// Module es el módulo net.
type Module struct {
	env core.Env
	err error
	now func() time.Time
	db  db
	oui *ouiDB

	// fuentes (reemplazables en tests)
	readNeigh func(ctx context.Context) ([]neighEntry, error)
	readTS    func(ctx context.Context) ([]byte, error)
	readCT    func() ([]byte, error)
	ctAcct    func() bool
	iface     func() (iface, gateway string, ipnet *net.IPNet, mac string)
	nmap      func(ctx context.Context, args []string) ([]byte, error)
	nmapBin   func() string
	hostname  func() (string, error)

	side   *serverSide
	names  *ipNames
	ct     connTracker
	events <-chan core.Event
	unsub  func()

	kick      chan struct{}
	scanKick  chan struct{}
	forceScan atomic.Bool
	agKick    chan struct{}
	portMu    sync.Mutex

	cfgMu sync.RWMutex
	cfg   config

	mu        sync.RWMutex
	devs      map[string]*Device
	overrides map[string]Override
	byIP      map[string]string // IP → id (de la última vuelta)
	saved     map[string]string // id → JSON guardado
	savedSeen map[string]int64
	wasOnline map[string]bool
	firstRun  bool
	started   time.Time
	emptyDB   bool
	dnsDay    map[string]DNSCount

	trackers   []trackerEv
	haSeen     bool
	hosts      map[string]hostEv
	nmapHosts  []nmapHost
	nmapAt     time.Time
	agNames    map[string]string // IP o MAC → nombre del cliente en AdGuard
	agLast     map[string]time.Time
	agDevLast  map[string]time.Time // equipo → su última consulta DNS
	agSince    int64                // desde cuándo hay consultas leídas sin cortes (ms)
	agClients  int
	agClientAt time.Time
	agInfo     AdGuardInfo
	ifaceName  string
	gateway    string
	subnet     string
	tsPeers    int
	src        map[string]SourceInfo
	scan       ScanInfo
	lastStatus string

	// Lo ya leído del registro de AdGuard (las últimas ringMax), para lo de cada equipo y las
	// últimas consultas sin volver a pedirle el registro a AdGuard.
	ringMu     sync.Mutex
	ring       []Query
	ringFilled bool

	statsMu  sync.Mutex
	statsAt  time.Time
	statsVal adStats
	statsErr error
}

// trackerEv es un device_tracker de home.trackers.
type trackerEv struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	State      string         `json:"state"`
	IP         string         `json:"ip"`
	MAC        string         `json:"mac"`
	HostName   string         `json:"host_name"`
	SourceType string         `json:"source_type"`
	Attrs      map[string]any `json:"attrs"`
	Changed    int64          `json:"changed"`
}

// hostEv es un equipo de Sentinel de hosts.live.<id>.
type hostEv struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Kind     string `json:"kind"`
	Online   bool   `json:"online"`
	LastSeen int64  `json:"last_seen"` // segundos
	Addr     string `json:"addr"`
}

// New crea el módulo net.
func New(env core.Env) core.Module {
	m := &Module{
		env: env, now: time.Now, db: db{env.DB}, oui: newOUIDB(),
		readNeigh: readNeigh, readTS: readTSStatus, readCT: readConntrack, ctAcct: conntrackAcct,
		iface: mainIface, nmap: runNmap, nmapBin: nmapPath, hostname: os.Hostname,
		side: newServerSide(), names: newIPNames(),
		kick: make(chan struct{}, 1), scanKick: make(chan struct{}, 1), agKick: make(chan struct{}, 1),
		devs: map[string]*Device{}, overrides: map[string]Override{}, byIP: map[string]string{},
		saved: map[string]string{}, savedSeen: map[string]int64{}, wasOnline: map[string]bool{},
		firstRun: true, dnsDay: map[string]DNSCount{}, hosts: map[string]hostEv{},
		agNames: map[string]string{}, agLast: map[string]time.Time{}, agDevLast: map[string]time.Time{},
		src: map[string]SourceInfo{},
	}
	m.cfg = m.loadConfig()
	m.agInfo = AdGuardInfo{State: "unconfigured", URL: m.cfg.adguardURL}
	if env.DB != nil {
		if m.err = store.Migrate(env.DB, "net", migrations); m.err != nil {
			m.log("error", "no se pudo preparar la base", "err", m.err)
		} else {
			ctx := context.Background()
			if devs, err := m.db.loadDevices(ctx); err == nil {
				m.devs = devs
				for id, d := range devs {
					m.savedSeen[id] = d.LastSeen
				}
			}
			m.emptyDB = len(m.devs) == 0
			m.agSince, _ = strconv.ParseInt(m.db.meta(ctx, sinceKey), 10, 64)
			if ov, err := m.db.loadOverrides(ctx); err == nil {
				m.overrides = ov
			}
		}
	}
	// Se suscribe ya (y no en Start) para no perderse el primer home.trackers.
	if env.Bus != nil {
		m.events, m.unsub = env.Bus.Subscribe("home.trackers", "hosts.live.")
	}
	if env.Settings != nil && env.Settings.OnChange != nil {
		env.Settings.OnChange("net.", m.onSetting)
	}
	// Seguridad: "Escanear puertos de toda la LAN" usa el mismo escaneo a pedido.
	core.Hooks.NetScanPorts = func(ctx context.Context, id string) error { _, err := m.scanPorts(ctx, id); return err }
	return m
}

func (m *Module) Name() string { return "net" }

func (m *Module) log(level, msg string, kv ...any) {
	if m.env.Log != nil {
		m.env.Log.Log(level, "net", msg, kv...)
	}
}

func (m *Module) config() config {
	m.cfgMu.RLock()
	defer m.cfgMu.RUnlock()
	return m.cfg
}

func (m *Module) onSetting(key string) {
	c := m.loadConfig()
	m.cfgMu.Lock()
	m.cfg = c
	m.cfgMu.Unlock()
	switch {
	case strings.HasPrefix(key, "net.adguard") || key == "net.dns_every":
		poke(m.agKick)
	case key == "net.scan" || key == "net.scan_every" || key == "net.subnet":
		poke(m.scanKick)
	default:
		poke(m.kick)
	}
}

func poke(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// Start corre los loops hasta que se cancela ctx.
func (m *Module) Start(ctx context.Context) error {
	if m.unsub != nil {
		defer m.unsub()
	}
	if m.err != nil {
		return m.err
	}
	if m.env.Prune != nil && m.env.DB != nil {
		m.env.Prune.Register("net", 0.03, func() int64 { return store.PrefixSize(ctx, m.env.DB, "net_") }, m.db.prune)
	}
	go m.ouiLoop(ctx)
	go m.scanLoop(ctx)
	go m.adguardLoop(ctx)
	go m.connLoop(ctx)

	m.refresh(ctx)
	tick := time.NewTicker(refreshEvery)
	defer tick.Stop()
	clean := time.NewTicker(time.Hour)
	defer clean.Stop()
	m.cleanup(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case e, ok := <-m.events:
			if ok {
				m.takeEvent(e)
			}
		case <-tick.C:
			m.refresh(ctx)
		case <-m.kick:
			m.refresh(ctx)
		case <-clean.C:
			m.cleanup(ctx)
		}
	}
}

func (m *Module) takeEvent(e core.Event) {
	raw, err := json.Marshal(e.Data)
	if err != nil {
		return
	}
	switch {
	case e.Topic == "home.trackers":
		var list []trackerEv
		if json.Unmarshal(raw, &list) != nil {
			return
		}
		m.mu.Lock()
		m.trackers, m.haSeen = list, true
		m.mu.Unlock()
	case strings.HasPrefix(e.Topic, "hosts.live."):
		var h hostEv
		if json.Unmarshal(raw, &h) != nil || h.ID == "" {
			return
		}
		m.mu.Lock()
		m.hosts[h.ID] = h
		m.mu.Unlock()
	}
}

func (m *Module) cleanup(ctx context.Context) {
	if m.env.DB == nil {
		return
	}
	gone, err := m.db.cleanup(ctx, m.config().historyDays, m.now())
	if err != nil {
		m.log("warn", "no se pudo limpiar la historia de la red", "err", err)
	}
	if len(gone) > 0 {
		m.mu.Lock()
		for _, id := range gone {
			delete(m.devs, id)
			delete(m.saved, id)
			delete(m.savedSeen, id)
			delete(m.wasOnline, id)
		}
		m.mu.Unlock()
	}
}

// ---------- inventario ----------

// observations arma las observaciones de la vuelta (con m.mu tomado).
func (m *Module) observationsLocked(now time.Time, neigh []neighEntry, self *TSPeer, peers []TSPeer,
	selfMAC string, selfNet *net.IPNet, gateway, iface string, offline time.Duration) []obs {
	var list []obs
	host, _ := m.hostname()
	if selfMAC != "" || selfNet != nil {
		o := obs{src: "self", mac: selfMAC, name: host, hostname: host, seen: now, self: true, hostID: "server"}
		if selfNet != nil {
			o.ip = selfNet.IP.String()
		}
		if h, ok := m.hosts["server"]; ok {
			o.hostOS, o.hostArch = h.OS, h.Arch
		}
		list = append(list, o)
	}
	for _, n := range neigh {
		if iface != "" && n.Dev != "" && n.Dev != iface {
			continue
		}
		if iface == "" && virtualIface(n.Dev) {
			continue
		}
		o := obs{src: "neigh", mac: n.MAC, ip: n.IP, gateway: n.IP == gateway && gateway != ""}
		if neighActive(n.State) {
			o.seen = now
		}
		list = append(list, o)
	}
	for _, h := range m.nmapHosts {
		if !h.Up || (h.MAC == "" && h.IP == "") {
			continue
		}
		list = append(list, obs{src: "nmap", mac: h.MAC, ip: h.IP, vendor: h.Vendor, hostname: h.Hostname,
			seen: m.nmapAt, gateway: h.IP == gateway && gateway != ""})
	}
	for _, t := range m.trackers {
		mac := normMAC(t.MAC)
		info := &HAInfo{EntityID: t.ID, Name: t.Name, State: t.State, SourceType: t.SourceType, Attrs: t.Attrs, Changed: t.Changed}
		o := obs{src: "ha", mac: mac, ip: t.IP, name: t.Name, hostname: t.HostName, ha: info}
		if t.State == "home" {
			o.seen = now
		} else if t.Changed > 0 {
			// not_home desde last_changed: hasta ahí estuvo (no dice que esté ahora).
			o.hint = time.UnixMilli(t.Changed)
		}
		list = append(list, o)
	}
	for key, name := range m.agNames {
		if mac := normMAC(key); mac != "" {
			list = append(list, obs{src: "adguard", mac: mac, name: name})
		}
	}
	for ip, t := range m.agLast {
		if now.Sub(t) > 24*time.Hour {
			continue
		}
		list = append(list, obs{src: "adguard", ip: ip, name: m.agNames[ip], seen: t})
	}
	if self != nil {
		s := *self
		s.Self = true
		list = append(list, obs{src: "tailscale", ts: &s, ips: s.IPs, self: true, seen: now})
	}
	for i := range peers {
		p := peers[i]
		o := obs{src: "tailscale", ts: &p, ips: p.IPs, hostname: p.HostName}
		if p.Online {
			o.seen = now
		} else if p.LastSeen > 0 {
			o.hint = time.UnixMilli(p.LastSeen)
		}
		list = append(list, o)
	}
	for _, h := range m.hosts {
		if h.ID == "server" {
			continue
		}
		o := obs{src: "sentinel", ip: h.Addr, name: h.Name, hostname: h.Hostname, hostID: h.ID, hostOS: h.OS, hostArch: h.Arch}
		if h.LastSeen > 0 {
			if h.Online {
				o.seen = time.Unix(h.LastSeen, 0)
			} else {
				o.hint = time.Unix(h.LastSeen, 0)
			}
		}
		list = append(list, o)
	}
	return list
}

func virtualIface(dev string) bool {
	for _, p := range []string{"docker", "br-", "veth", "tailscale", "virbr", "cni", "flannel", "lo"} {
		if strings.HasPrefix(dev, p) {
			return true
		}
	}
	return false
}

// refresh es una vuelta del inventario.
func (m *Module) refresh(ctx context.Context) {
	now := m.now()
	cfg := m.config()
	iface, gw, ipnet, selfMAC := m.iface()
	neigh, nerr := m.readNeigh(ctx)
	var tsSelf *TSPeer
	var tsPeers []TSPeer
	tsRaw, tserr := m.readTS(ctx)
	if tserr == nil {
		tsSelf, tsPeers, _ = parseTSStatus(tsRaw)
	}
	dnsDay := map[string]DNSCount{}
	if m.env.DB != nil {
		if d, err := m.db.dnsByDevice(ctx, now.Add(-24*time.Hour)); err == nil {
			dnsDay = d
		}
	}

	type logLine struct {
		msg string
		kv  []any
	}
	var logs []logLine
	var toSave []Device
	var present []string

	m.mu.Lock()
	m.ifaceName, m.gateway = iface, gw
	m.subnet = cfg.subnet
	if m.subnet == "" && ipnet != nil {
		m.subnet = (&net.IPNet{IP: ipnet.IP.Mask(ipnet.Mask), Mask: ipnet.Mask}).String()
	}
	m.tsPeers = len(tsPeers)
	m.dnsDay = dnsDay
	list := m.observationsLocked(now, neigh, tsSelf, tsPeers, selfMAC, ipnet, gw, iface, cfg.offlineAfter)
	res := merge(m.devs, list, m.oui.lookup, now)
	// La última consulta DNS de cada equipo (contada por equipo al leer el registro) es una
	// señal aunque la IP no se haya podido unir en esta vuelta.
	for id, t := range m.agDevLast {
		if d := m.devs[id]; d != nil {
			ms := t.UnixMilli()
			d.LastSeen, d.signal = max(d.LastSeen, ms), max(d.signal, ms)
		}
	}
	byIP := map[string]string{}
	online := 0
	for id, d := range m.devs {
		ov, ok := m.overrides[id]
		var ovp *Override
		if ok {
			ovp = &ov
		}
		finish(d, ovp, cfg.offlineAfter, now)
		if c, ok := dnsDay[id]; ok {
			c := c
			d.DNS = &c
		} else {
			d.DNS = nil
		}
		for _, ip := range d.IPs {
			if old, ok := byIP[ip]; !ok || m.devs[old].LastSeen < d.LastSeen {
				byIP[ip] = id
			}
		}
		if d.Online {
			online++
			present = append(present, id)
		}
		// Persistir si cambió lo automático o si pasó un rato desde el último "visto".
		c := *d
		c.Online, c.Name, c.Kind, c.Override, c.DNS = false, "", "", nil, nil
		c.LastSeen = 0
		sig, _ := json.Marshal(c)
		if string(sig) != m.saved[id] || d.LastSeen-m.savedSeen[id] >= saveSeenEvery.Milliseconds() {
			m.saved[id], m.savedSeen[id] = string(sig), d.LastSeen
			toSave = append(toSave, *d)
		}
		was, known := m.wasOnline[id]
		if known && was && !d.Online && cfg.logPresence && !m.firstRun {
			logs = append(logs, logLine{"equipo desconectado de la red", []any{"nombre", d.Name, "ip", d.IP, "tipo", kindLabel(d.Kind)}})
		}
		m.wasOnline[id] = d.Online
	}
	m.byIP = byIP
	for _, id := range res.removed {
		delete(m.saved, id)
		delete(m.savedSeen, id)
		delete(m.wasOnline, id)
	}
	if cfg.logPresence {
		// Con la base vacía (primera vez), los primeros minutos todo es "nuevo": se resume en
		// una línea por vuelta en vez de una por equipo.
		if m.started.IsZero() {
			m.started = now
		}
		initial := m.emptyDB && now.Sub(m.started) < 10*time.Minute
		if initial && len(res.added) > 0 {
			logs = append(logs, logLine{"inventario inicial de la red", []any{"equipos", len(res.added)}})
		} else if !initial {
			for _, id := range res.added {
				d := m.devs[id]
				if d == nil {
					continue
				}
				logs = append(logs, logLine{"equipo nuevo en la red", []any{"nombre", d.Name, "ip", d.IP, "mac", d.MAC,
					"fabricante", d.Vendor, "tipo", kindLabel(d.Kind)}})
			}
		}
	}
	m.firstRun = false
	m.setSource("neigh", "Vecinos del server (ip neigh)", nerr == nil, len(neigh), errDetail(nerr, "No se pudo leer la tabla de vecinos"), now)
	tsDetail := ""
	if tserr != nil {
		tsDetail = "Tailscale no está o no responde en este equipo."
	}
	m.setSource("tailscale", "Tailscale", tserr == nil, len(tsPeers), tsDetail, now)
	haDetail := ""
	if !m.haSeen {
		haDetail = "Hogar todavía no mandó nada: conectá Home Assistant en Settings → Hogar."
	} else if len(m.trackers) == 0 {
		haDetail = "Home Assistant no tiene device_tracker con IP o MAC: hace falta la integración del router."
	}
	m.setSource("ha", "Home Assistant (router)", m.haSeen && len(m.trackers) > 0, len(m.trackers), haDetail, now)
	nh := 0
	for _, h := range m.hosts {
		if h.ID != "server" {
			nh++
		}
	}
	m.setSource("sentinel", "Hosts de Sentinel", true, nh+1, "", now)
	devs := m.listLocked()
	m.mu.Unlock()

	if m.env.DB != nil {
		for _, id := range res.removed {
			_ = m.db.deleteDevice(ctx, id)
		}
		for i := range toSave {
			if err := m.db.saveDevice(ctx, &toSave[i]); err != nil {
				m.log("warn", "no se pudo guardar un equipo", "id", toSave[i].ID, "err", err)
				break
			}
		}
		if err := m.db.markPresent(ctx, present, now); err != nil {
			m.log("warn", "no se pudo guardar la presencia", "err", err)
		}
	}
	for _, l := range logs {
		m.log("info", l.msg, l.kv...)
	}
	_ = online
	if bus := m.env.Bus; bus != nil {
		if bus.Subscribers(TopicDevices) > 0 {
			bus.Publish(TopicDevices, devs)
		}
		m.publishStatus()
	}
}

func errDetail(err error, prefix string) string {
	if err == nil {
		return ""
	}
	return prefix + ": " + err.Error()
}

// setSource anota el estado de una fuente (con m.mu tomado).
func (m *Module) setSource(id, label string, ok bool, count int, detail string, now time.Time) {
	s := SourceInfo{ID: id, Label: label, OK: ok, Count: count, Detail: detail}
	if ok {
		s.LastAt = now.UnixMilli()
	} else if old, had := m.src[id]; had {
		s.LastAt = old.LastAt
	}
	m.src[id] = s
}

// listLocked devuelve los equipos ordenados (con m.mu tomado).
func (m *Module) listLocked() []Device {
	out := make([]Device, 0, len(m.devs))
	for _, d := range m.devs {
		out = append(out, copyDevice(d))
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Gateway != b.Gateway {
			return a.Gateway
		}
		if a.Self != b.Self {
			return a.Self
		}
		if a.Online != b.Online {
			return a.Online
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out
}

func copyDevice(d *Device) Device {
	c := *d
	c.IPs = append([]string{}, d.IPs...)
	c.MACs = append([]string{}, d.MACs...)
	c.Sources = append([]string{}, d.Sources...)
	c.Ports = append([]Port{}, d.Ports...)
	return c
}

// Devices devuelve el inventario.
func (m *Module) Devices() []Device {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.listLocked()
}

func (m *Module) device(id string) (Device, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	d, ok := m.devs[id]
	if !ok {
		return Device{}, false
	}
	return copyDevice(d), true
}

// deviceForIP devuelve el id del equipo con esa IP ("ip:<ip>" si no se conoce).
func (m *Module) deviceForIP(ip string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if id, ok := m.byIP[ip]; ok {
		return id
	}
	return "ip:" + ip
}

// setOverride guarda lo que corrigió el usuario.
func (m *Module) setOverride(ctx context.Context, id string, o Override) (Device, error) {
	m.mu.Lock()
	d, ok := m.devs[id]
	if !ok {
		m.mu.Unlock()
		return Device{}, errNotFound
	}
	if o.Name == "" && o.Kind == "" {
		delete(m.overrides, id)
	} else {
		m.overrides[id] = o
	}
	var ovp *Override
	if o.Name != "" || o.Kind != "" {
		ovp = &o
	}
	finish(d, ovp, m.config().offlineAfter, m.now())
	out := copyDevice(d)
	devs := m.listLocked()
	m.mu.Unlock()
	if m.env.DB != nil {
		if err := m.db.saveOverride(ctx, id, o, m.now()); err != nil {
			return Device{}, err
		}
	}
	if bus := m.env.Bus; bus != nil && bus.Subscribers(TopicDevices) > 0 {
		bus.Publish(TopicDevices, devs)
	}
	return out, nil
}

var (
	errNotFound = errors.New("no hay ningún equipo con ese id")
	errBusy     = errors.New("ya hay un escaneo de puertos corriendo: esperá a que termine")
	errNoNmap   = errors.New("nmap no está instalado en el server")
)

// ---------- estado ----------

// Status devuelve el estado de las fuentes.
func (m *Module) Status() Status {
	cfg := m.config()
	m.mu.RLock()
	defer m.mu.RUnlock()
	st := Status{
		Subnet: m.subnet, SubnetAuto: cfg.subnet == "", Iface: m.ifaceName, Gateway: m.gateway,
		Root: os.Geteuid() == 0, Devices: len(m.devs), Scan: m.scan, OUI: m.oui.info(), AdGuard: m.agInfo,
		Sources: []SourceInfo{},
	}
	st.Scan.Enabled, st.Scan.Every = cfg.scan, int(cfg.scanEvery.Seconds())
	st.AdGuard.URL, st.AdGuard.Configured = cfg.adguardURL, cfg.adguardURL != ""
	if !st.AdGuard.Configured {
		st.AdGuard.State = "unconfigured"
	}
	for _, d := range m.devs {
		if d.Online {
			st.Online++
		}
	}
	for _, id := range []string{"neigh", "nmap", "ha", "adguard", "tailscale", "sentinel", "conntrack"} {
		if s, ok := m.src[id]; ok {
			st.Sources = append(st.Sources, s)
		}
	}
	return st
}

// publishStatus publica net.status si cambió y alguien mira.
func (m *Module) publishStatus() {
	bus := m.env.Bus
	if bus == nil || bus.Subscribers(TopicStatus) == 0 {
		return
	}
	st := m.Status()
	b, _ := json.Marshal(st)
	m.mu.Lock()
	changed := string(b) != m.lastStatus
	m.lastStatus = string(b)
	m.mu.Unlock()
	if changed {
		bus.Publish(TopicStatus, st)
	}
}

// ---------- OUI ----------

func (m *Module) ouiLoop(ctx context.Context) {
	path := filepath.Join(m.env.DataDir, "net", "oui.csv")
	loaded := false
	if st, err := os.Stat(path); err == nil {
		if mp, err := loadOUIFile(path); err == nil && len(mp) > 0 {
			m.oui.set(mp, "ieee")
			loaded = true
			if time.Since(st.ModTime()) < ouiMaxAge {
				poke(m.kick)
				return
			}
		}
	}
	if !loaded {
		if mp := nmapPrefixes(); len(mp) > 0 {
			m.oui.set(mp, "nmap")
			poke(m.kick)
		}
	}
	for {
		url := m.config().ouiURL
		if url != "" && m.env.DataDir != "" {
			if !loaded {
				m.oui.setDownloading()
			}
			_ = os.MkdirAll(filepath.Dir(path), 0o755)
			err := downloadOUI(ctx, url, path)
			if err == nil {
				if mp, err2 := loadOUIFile(path); err2 == nil {
					m.oui.set(mp, "ieee")
					m.log("info", "lista de fabricantes (OUI) actualizada", "entradas", len(mp))
					poke(m.kick)
					return
				} else {
					err = err2
				}
			}
			if ctx.Err() != nil {
				return
			}
			m.log("warn", "no se pudo bajar la lista de fabricantes", "err", err)
			if !loaded {
				m.oui.setError(err) // si ya está la de nmap, queda esa
			}
		} else if m.oui.info().Source == "" {
			m.oui.setMissing()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(ouiRetry):
		}
	}
}

func nmapPrefixes() map[uint32]string {
	for _, p := range []string{"/usr/share/nmap/nmap-mac-prefixes", "/usr/local/share/nmap/nmap-mac-prefixes"} {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		mp := parseNmapPrefixes(f)
		f.Close()
		if len(mp) > 0 {
			return mp
		}
	}
	return nil
}

// ---------- escaneo ----------

func (m *Module) scanLoop(ctx context.Context) {
	// El primer escaneo, al minuto de arrancar (no compite con el arranque de todo lo demás).
	next := m.now().Add(time.Minute)
	for {
		cfg := m.config()
		on := cfg.scan && m.nmapBin() != ""
		m.mu.Lock()
		m.scan.Available = m.nmapBin() != ""
		m.scan.NextAt = 0
		if on {
			m.scan.NextAt = next.UnixMilli()
		}
		m.mu.Unlock()
		wait := time.Hour
		if on {
			wait = max(time.Until(next), 0)
		}
		t := time.NewTimer(wait)
		fire := false
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-m.scanKick:
			t.Stop()
			// Un setting cambió (se recalcula cuándo toca) o pidieron escanear ya.
			fire = m.forceScan.Swap(false)
			m.mu.RLock()
			last := m.scan.LastAt
			m.mu.RUnlock()
			if last > 0 {
				next = time.UnixMilli(last).Add(m.config().scanEvery)
			}
		case <-t.C:
			fire = on
		}
		if fire {
			m.scanLAN(ctx)
			next = m.now().Add(m.config().scanEvery)
		}
	}
}

// requestScan pide un escaneo de la LAN ya.
func (m *Module) requestScan() {
	m.forceScan.Store(true)
	poke(m.scanKick)
}

// scanLAN corre nmap -sn sobre la subred.
func (m *Module) scanLAN(ctx context.Context) {
	if m.nmapBin() == "" {
		return
	}
	m.mu.Lock()
	subnet := m.subnet
	if m.scan.Running {
		m.mu.Unlock()
		return
	}
	m.scan.Running = true
	m.mu.Unlock()
	start := m.now()
	var hosts []nmapHost
	err := func() error {
		if subnet == "" {
			return errors.New("no se sabe qué subred escanear: cargala en Settings → Red")
		}
		n, err := subnetSize(subnet)
		if err != nil {
			return fmt.Errorf("subred inválida %q: %w", subnet, err)
		}
		if n > maxScanHosts {
			return fmt.Errorf("la subred %s tiene %d direcciones (el tope es %d)", subnet, n, maxScanHosts)
		}
		c, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		out, err := m.nmap(c, pingScanArgs(subnet))
		if err != nil {
			return err
		}
		hosts, err = parseNmapXML(out)
		return err
	}()
	now := m.now()
	up := 0
	for _, h := range hosts {
		if h.Up {
			up++
		}
	}
	m.mu.Lock()
	m.scan.Running = false
	m.scan.LastAt, m.scan.LastTook = now.UnixMilli(), now.Sub(start).Milliseconds()
	if err != nil {
		m.scan.Error = err.Error()
	} else {
		m.scan.Error, m.scan.LastFound = "", up
		m.nmapHosts, m.nmapAt = hosts, now
	}
	m.setSource("nmap", "Escaneo con nmap", err == nil, up, errDetail(err, "Falló el escaneo"), now)
	m.mu.Unlock()
	if err != nil && ctx.Err() == nil {
		m.log("warn", "falló el escaneo de la red", "err", err)
	}
	poke(m.kick)
}

// scanPorts escanea los puertos de un equipo (a pedido).
func (m *Module) scanPorts(ctx context.Context, id string) (Device, error) {
	d, ok := m.device(id)
	if !ok {
		return Device{}, errNotFound
	}
	if m.nmapBin() == "" {
		return Device{}, errNoNmap
	}
	ip := d.IP
	if ip == "" {
		return Device{}, errors.New("el equipo no tiene IP conocida")
	}
	if !m.portMu.TryLock() {
		return Device{}, errBusy
	}
	defer m.portMu.Unlock()
	c, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := m.nmap(c, portScanArgs(ip))
	if err != nil {
		return Device{}, fmt.Errorf("falló nmap: %w", err)
	}
	hosts, err := parseNmapXML(out)
	if err != nil {
		return Device{}, err
	}
	ports := []Port{}
	for _, h := range hosts {
		if h.IP == ip {
			ports = append(ports, h.Ports...)
		}
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i].Port < ports[j].Port })
	now := m.now()
	m.mu.Lock()
	dv, ok := m.devs[id]
	if !ok {
		m.mu.Unlock()
		return Device{}, errNotFound
	}
	dv.Ports, dv.PortsAt = ports, now.UnixMilli()
	var ovp *Override
	if ov, ok := m.overrides[id]; ok {
		ovp = &ov
	}
	finish(dv, ovp, m.config().offlineAfter, now)
	res := copyDevice(dv)
	m.mu.Unlock()
	if m.env.DB != nil {
		_ = m.db.saveDevice(ctx, &res)
	}
	m.log("info", "escaneo de puertos", "equipo", res.Name, "ip", ip, "abiertos", len(ports))
	return res, nil
}

// ---------- AdGuard ----------

func (m *Module) adguard() *adguard {
	cfg := m.config()
	if cfg.adguardURL == "" {
		return nil
	}
	return newAdGuard(cfg.adguardURL, cfg.adguardUser, m.adguardPassword())
}

func (m *Module) adguardLoop(ctx context.Context) {
	t := time.NewTimer(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.agKick:
			m.mu.Lock()
			m.agClientAt = time.Time{}
			m.mu.Unlock()
			m.statsMu.Lock()
			m.statsAt = time.Time{}
			m.statsMu.Unlock()
		}
		m.pollAdGuard(ctx)
		t.Reset(m.config().dnsEvery)
	}
}

// adStats devuelve /control/stats, pedido como mucho una vez por statsTTL.
func (m *Module) adStats(ctx context.Context, a *adguard) (adStats, error) {
	m.statsMu.Lock()
	defer m.statsMu.Unlock()
	if !m.statsAt.IsZero() && time.Since(m.statsAt) < statsTTL {
		return m.statsVal, m.statsErr
	}
	m.statsVal, m.statsErr = a.stats(ctx)
	if ctx.Err() == nil {
		m.statsAt = time.Now()
	}
	return m.statsVal, m.statsErr
}

// recent devuelve las consultas ya leídas, de la más nueva a la más vieja, de los clientes
// que pase keep (nil = todas), hasta n (0 = todas).
func (m *Module) recent(keep func(client string) bool, n int) []Query {
	m.ringMu.Lock()
	defer m.ringMu.Unlock()
	out := []Query{}
	for i := len(m.ring) - 1; i >= 0; i-- {
		q := m.ring[i]
		if keep != nil && !keep(q.Client) {
			continue
		}
		out = append(out, q)
		if n > 0 && len(out) >= n {
			break
		}
	}
	return out
}

// addRing guarda consultas leídas (en cualquier orden) y se queda con las últimas ringMax.
func (m *Module) addRing(qs []Query) {
	if len(qs) == 0 {
		return
	}
	sort.SliceStable(qs, func(i, j int) bool { return qs[i].T < qs[j].T })
	m.ringMu.Lock()
	defer m.ringMu.Unlock()
	m.ring = append(m.ring, qs...)
	sort.SliceStable(m.ring, func(i, j int) bool { return m.ring[i].T < m.ring[j].T })
	if len(m.ring) > ringMax {
		m.ring = append([]Query(nil), m.ring[len(m.ring)-ringMax:]...)
	}
	m.ringFilled = true
}

// dnsSince es desde cuándo cubren las 24 h de consultas leídas (ms): hace 24 h, o desde que
// Sentinel empezó a leer el registro si fue después.
func (m *Module) dnsSince(now time.Time) int64 {
	m.mu.RLock()
	since := m.agSince
	m.mu.RUnlock()
	return max(now.Add(-24*time.Hour).UnixMilli(), since)
}

func (m *Module) setAdGuard(info AdGuardInfo) {
	m.mu.Lock()
	m.agInfo = info
	ok := info.State == "ok"
	detail := ""
	switch info.State {
	case "unconfigured":
		detail = "Sin configurar: cargá la URL, el usuario y la clave en Settings → Red."
	case "auth_invalid":
		detail = "AdGuard rechazó el usuario o la clave."
	case "error":
		detail = info.Error
	}
	m.setSource("adguard", "AdGuard Home", ok, m.agClients, detail, m.now())
	m.mu.Unlock()
}

func (m *Module) pollAdGuard(ctx context.Context) {
	cfg := m.config()
	a := m.adguard()
	if a == nil {
		m.setAdGuard(AdGuardInfo{State: "unconfigured"})
		return
	}
	info := AdGuardInfo{Configured: true, URL: cfg.adguardURL, State: "ok"}
	ver, err := a.status(ctx)
	if err != nil {
		info.State, info.Error = "error", err.Error()
		if errors.Is(err, errAdGuardAuth) {
			info.State, info.Error = "auth_invalid", "AdGuard rechazó el usuario o la clave: revisalos en Settings → Red."
		}
		if ctx.Err() == nil {
			m.mu.RLock()
			was := m.agInfo.State
			m.mu.RUnlock()
			if was != info.State {
				m.log("warn", "sin conexión con AdGuard Home", "err", err)
			}
		}
		m.setAdGuard(info)
		return
	}
	info.Version, info.LastAt = ver, m.now().UnixMilli()

	m.mu.RLock()
	needClients := time.Since(m.agClientAt) > clientsEvery
	m.mu.RUnlock()
	if needClients {
		if cl, err := a.clients(ctx); err == nil {
			names := map[string]string{}
			for _, c := range cl {
				for _, id := range c.IDs {
					id = strings.TrimSpace(id)
					if mac := normMAC(id); mac != "" {
						names[mac] = c.Name
					} else if net.ParseIP(id) != nil {
						names[net.ParseIP(id).String()] = c.Name
					}
				}
			}
			m.mu.Lock()
			m.agNames, m.agClients, m.agClientAt = names, len(cl), m.now()
			m.mu.Unlock()
		}
	}
	if err := m.ingestQueries(ctx, a); err != nil && ctx.Err() == nil {
		info.State, info.Error = "error", "no se pudo leer el registro de consultas: "+err.Error()
	}
	m.setAdGuard(info)
}

const (
	cursorKey = "adguard_cursor"
	sinceKey  = "adguard_since"
)

// ingestQueries lee el registro de consultas desde la última vez y suma por hora y equipo.
func (m *Module) ingestQueries(ctx context.Context, a *adguard) error {
	now := m.now()
	var cursor, since int64
	if m.env.DB != nil {
		cursor, _ = strconv.ParseInt(m.db.meta(ctx, cursorKey), 10, 64)
		since, _ = strconv.ParseInt(m.db.meta(ctx, sinceKey), 10, 64)
	}
	if cursor == 0 || now.UnixMilli()-cursor > 24*time.Hour.Milliseconds() {
		// Primera vez o un corte largo: se lee la última hora y desde ahí hay datos.
		cursor = now.Add(-time.Hour).UnixMilli()
		since = cursor
	} else if since == 0 {
		since = cursor
		if m.env.DB != nil {
			if t := m.db.firstDNS(ctx); t > 0 {
				since = t
			}
		}
	}
	m.ringMu.Lock()
	backfill := !m.ringFilled // la primera lectura del proceso llena el buffer con lo ya contado
	m.ringMu.Unlock()
	counts := map[dnsKey]DNSCount{}
	last := map[string]time.Time{}
	devLast := map[string]time.Time{}
	names := map[string]string{}
	var fresh []Query
	newest := cursor
	older := ""
	// El registro viene de la consulta más nueva a la más vieja: se corta apenas aparece una
	// ya leída (cursor). Con una consulta cada pocos segundos, alcanza con una página.
	for page := 0; page < 20; page++ {
		items, oldest, err := a.querylog(ctx, older, "", pageSize)
		if err != nil {
			return err
		}
		stop := false
		for _, q := range items {
			if q.T <= cursor {
				stop = true
				if !backfill {
					break
				}
				fresh = append(fresh, q.Query)
				continue
			}
			newest = max(newest, q.T)
			fresh = append(fresh, q.Query)
			dev := m.deviceForIP(q.Client)
			if t := time.UnixMilli(q.T); !strings.HasPrefix(dev, "ip:") && t.After(devLast[dev]) {
				devLast[dev] = t
			}
			k := dnsKey{device: dev, hour: q.T / 1000 / 3600 * 3600}
			c := counts[k]
			c.Queries++
			if q.Blocked {
				c.Blocked++
			}
			counts[k] = c
			if t := time.UnixMilli(q.T); t.After(last[q.Client]) {
				last[q.Client] = t
			}
			if q.ClientName != "" && q.ClientName != q.Client {
				names[q.Client] = q.ClientName
			}
			if !q.Blocked {
				for _, ans := range q.Answers {
					m.names.learn(ans, q.Domain)
				}
			}
		}
		if stop || len(items) < pageSize || oldest == "" {
			break
		}
		older = oldest
	}
	if m.env.DB != nil {
		if err := m.db.addDNS(ctx, counts); err != nil {
			return err
		}
		if err := m.db.setMeta(ctx, cursorKey, strconv.FormatInt(newest, 10)); err != nil {
			return err
		}
		if err := m.db.setMeta(ctx, sinceKey, strconv.FormatInt(since, 10)); err != nil {
			return err
		}
	}
	m.addRing(fresh)
	m.mu.Lock()
	m.agSince = since
	for id, t := range devLast {
		if t.After(m.agDevLast[id]) {
			m.agDevLast[id] = t
		}
	}
	for id, t := range m.agDevLast {
		if now.Sub(t) > 24*time.Hour {
			delete(m.agDevLast, id)
		}
	}
	for ip, t := range last {
		if t.After(m.agLast[ip]) {
			m.agLast[ip] = t
		}
	}
	for ip := range m.agLast {
		if now.Sub(m.agLast[ip]) > 24*time.Hour {
			delete(m.agLast, ip)
		}
	}
	for ip, n := range names {
		if _, ok := m.agNames[ip]; !ok {
			m.agNames[ip] = n
		}
	}
	m.mu.Unlock()
	return nil
}

// ---------- conexiones ----------

func (m *Module) connLoop(ctx context.Context) {
	t := time.NewTicker(connsEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		bus := m.env.Bus
		if bus == nil || bus.Subscribers(TopicConns) == 0 {
			m.ct.mu.Lock()
			m.ct.prev = nil
			m.ct.mu.Unlock()
			continue
		}
		bus.Publish(TopicConns, m.connections(ctx, &m.ct))
	}
}

// Connections lee nf_conntrack y arma un snapshot suelto (sin velocidades: para eso hay que
// mirar net.conns, que compara con la lectura anterior).
func (m *Module) Connections(ctx context.Context) ConnSnapshot {
	return m.connections(ctx, &connTracker{})
}

func (m *Module) connections(ctx context.Context, tr *connTracker) ConnSnapshot {
	now := m.now()
	raw, err := m.readCT()
	if err != nil {
		msg := "No se pudo leer /proc/net/nf_conntrack: " + err.Error()
		if errors.Is(err, os.ErrNotExist) {
			msg = "Este equipo no tiene /proc/net/nf_conntrack (el módulo nf_conntrack no está cargado o no es Linux)."
		} else if errors.Is(err, os.ErrPermission) {
			msg = "Sin permiso para leer /proc/net/nf_conntrack: Sentinel tiene que correr como root."
		}
		m.mu.Lock()
		m.setSource("conntrack", "Conexiones (nf_conntrack)", false, 0, msg, now)
		m.mu.Unlock()
		return ConnSnapshot{TS: now.UnixMilli(), Error: msg, Conns: []Conn{}, Flows: []Flow{}, ByProto: map[string]int{}}
	}
	entries := parseConntrack(raw)
	cc := m.connContext(ctx)
	snap := tr.build(entries, cc, m.ctAcct(), now)
	snap.Max = conntrackMax()
	m.mu.Lock()
	detail := ""
	if !snap.Acct {
		detail = "El kernel no cuenta bytes por conexión (net.netfilter.nf_conntrack_acct=0): se ve cuántas hay, no cuánto tráfico."
	}
	m.setSource("conntrack", "Conexiones (nf_conntrack)", true, snap.Total, detail, now)
	m.mu.Unlock()
	return snap
}

func (m *Module) connContext(ctx context.Context) *connCtx {
	cfg := m.config()
	cc := &connCtx{selfIPs: localIPs(), containers: map[string]string{}, devByIP: map[string]*Device{}}
	if ctrs, err := m.side.list(ctx); err == nil {
		for _, c := range ctrs {
			for _, ip := range c.IPs {
				cc.containers[ip] = c.Name
			}
		}
	}
	cc.owners = m.side.ports(ctx)
	cc.ipName = func(ip string) (string, string) { return m.names.name(ip, cfg.reverseDNS) }
	m.mu.RLock()
	for ip, id := range m.byIP {
		if d := m.devs[id]; d != nil {
			c := copyDevice(d)
			cc.devByIP[ip] = &c
			if d.Self && cc.serverName == "" {
				cc.serverName = d.Name
			}
		}
	}
	m.mu.RUnlock()
	if cc.serverName == "" {
		cc.serverName, _ = m.hostname()
	}
	return cc
}
