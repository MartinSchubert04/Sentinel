// Package security es la sección Seguridad: corre chequeos de solo lectura sobre el server, los
// agentes, Docker, la red, Tailscale, Home Assistant y Sentinel mismo, y guarda los hallazgos
// con su historia (primera y última vez visto, resuelto, aceptado con un motivo).
//
// Cuándo corre. Al arrancar (con un minuto de espera, para que los demás módulos tengan
// datos), cada security.every (6 h) y a pedido (POST /api/security/scan). Lo caro va solo a
// pedido: el escaneo de puertos de toda la LAN (nmap -F de a un equipo, por el escaneo a pedido
// de Red: core.Hooks.NetScanPorts) y la búsqueda de CVEs con trivy o grype.
//
// De dónde sale cada cosa (ninguna hace trabajar caro a otro módulo):
//   - El server: internal/secfacts en proceso (ss, sshd -T, apt list, nft, /etc/passwd...).
//   - Los agentes: el mismo secfacts, en cada equipo, cuando el server lo pide en la respuesta
//     del push (core.Hooks.AgentSecurity, que llama hosts): cada security.every o después de un
//     escaneo a pedido. Un agente viejo no manda el campo y queda el hallazgo "actualizalo".
//   - Discos, versiones y estado de los hosts: hosts.live. (se publica siempre).
//   - Red: el topic net.devices (la lista que Red arma igual cada 30 s; escucharlo solo hace
//     que la publique).
//   - Home Assistant: core.Hooks.HomeSecurity (lo que Hogar ya tiene en memoria).
//   - Tailscale: tailscale status --json y tailscale serve status --json.
//   - Sentinel: core.Hooks.Listen y el setting core.allowed_hosts.
//
// Tablas: security_findings (con pruner: borra los resueltos de más de security.history_days),
// security_checks (el último resultado de cada chequeo por host), security_facts (el último
// informe de cada agente) y security_kv. Rutas: /api/security/. Topics: security.summary (para
// la UI) y security.findings (los hallazgos open; lo escucha Alertas), siempre: son chicos y
// cambian pocas veces.
package security

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/secfacts"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

const name = "security"

// Module es el módulo security.
type Module struct {
	env core.Env
	err error
	db  db
	now func() time.Time

	// dependencias que los tests reemplazan
	collect   func(ctx context.Context) *core.SecurityFacts
	tailscale func(ctx context.Context) tsData
	home      func() *core.HomeFacts
	listen    func() []string
	lookPath  func(string) (string, error)
	version   string // la versión de agente que pide este server (core.AgentVersion)
	startWait time.Duration

	mu       sync.Mutex
	findings map[string]*Finding
	checks   map[string]*Check
	facts    map[string]*core.SecurityFacts // informe de cada agente
	factsAt  map[string]int64               // ms
	server   *core.SecurityFacts            // el último del server (para los CVEs)
	agents   map[string]*agentState
	hosts    map[string]*hostSnap
	devices  []netDevice
	devOK    bool
	netDirty bool // terminó el escaneo de la LAN: analizar la red con la próxima lista

	last    *ScanInfo
	running bool
	nextAt  int64
	scanReq int64 // ms: el último escaneo a pedido (los agentes con un informe anterior lo mandan de nuevo)
	lan     LANScan
	cve     CVEInfo
	pubSig  string

	kick    chan string // trigger de un escaneo
	factsCh chan string // llegó el informe de un agente
	lanCh   chan struct{}
	cveCh   chan struct{}
}

// New crea el módulo: tablas, hallazgos guardados y los hooks.
func New(env core.Env) core.Module {
	m := &Module{
		env: env, now: time.Now, db: db{env.DB},
		collect:   nil,
		tailscale: readTailscale,
		lookPath:  exec.LookPath,
		version:   core.AgentVersion,
		startWait: time.Minute,
		findings:  map[string]*Finding{}, checks: map[string]*Check{}, facts: map[string]*core.SecurityFacts{},
		factsAt: map[string]int64{}, agents: map[string]*agentState{}, hosts: map[string]*hostSnap{},
		kick: make(chan string, 1), factsCh: make(chan string, 64), lanCh: make(chan struct{}, 1), cveCh: make(chan struct{}, 1),
	}
	m.collect = func(ctx context.Context) *core.SecurityFacts {
		return secfacts.Collect(ctx, secfacts.Options{SecretsFile: filepath.Join(env.DataDir, "secrets.json")})
	}
	m.home = func() *core.HomeFacts {
		if core.Hooks.HomeSecurity == nil {
			return nil
		}
		h := core.Hooks.HomeSecurity()
		return &h
	}
	m.listen = func() []string {
		if core.Hooks.Listen == nil {
			return nil
		}
		return core.Hooks.Listen()
	}
	if env.DB != nil {
		if m.err = store.Migrate(env.DB, name, migrations); m.err == nil {
			m.err = m.load()
		}
		if m.err != nil {
			m.log("error", "no se pudo preparar la base", "err", m.err)
		}
	}
	core.Hooks.AgentSecurity = m.agentHook
	return m
}

func (m *Module) Name() string { return name }

func (m *Module) log(level, msg string, kv ...any) {
	if m.env.Log != nil {
		m.env.Log.Log(level, name, msg, kv...)
	}
}

func (m *Module) load() error {
	var err error
	if m.findings, err = m.db.loadFindings(); err != nil {
		return err
	}
	if m.checks, err = m.db.loadChecks(); err != nil {
		return err
	}
	for _, c := range m.checks {
		fillCheck(c)
	}
	if m.facts, m.factsAt, err = m.db.loadFacts(); err != nil {
		return err
	}
	var last ScanInfo
	if m.db.kvGet("last_scan", &last) {
		m.last = &last
	}
	return nil
}

func fillCheck(c *Check) {
	if d, ok := checkDefs[c.ID]; ok {
		c.Title, c.Source = d.Title, d.Source
	} else {
		c.Title = c.ID
	}
}

// ---------- settings ----------

func f64(v float64) *float64 { return &v }

func (m *Module) Settings() []core.Section {
	return []core.Section{{
		ID: name, Title: "Seguridad",
		Help: "Chequeos de seguridad de solo lectura sobre el server, los agentes, Docker, la red, Tailscale y Home Assistant.",
		Fields: []core.Field{
			{
				Key: "security.every", Label: "Cada cuánto escanear", Type: "duration", Unit: "s", Default: 21600, Min: f64(900), Max: f64(7 * 86400),
				Help: "Cada cuánto corren todos los chequeos en el server y se les pide el informe de seguridad a los agentes " +
					"(lo mandan en su próximo envío). También corren al arrancar y con \"Escanear ahora\". Ninguno cambia nada: " +
					"leen archivos y corren comandos que solo miran (ss, apt list, sshd -T...). Más corto es más al día a cambio " +
					"de unos segundos de trabajo en cada host. El cambio vale desde el próximo escaneo.",
			},
			{
				Key: "security.image_max_age_days", Label: "Antigüedad máxima de una imagen", Type: "number", Unit: "días", Default: 90, Min: f64(7), Max: f64(3650),
				Help: "Un container que usa una imagen :latest (o sin tag) más vieja que esto se marca como info (y como warn si tiene " +
					"más del cuádruple): con :latest la idea es seguir las versiones nuevas. La fecha es la de la imagen local, de la " +
					"API de Docker. El cambio vale desde el próximo escaneo.",
			},
			{
				Key: "security.new_device_days", Label: "Device nuevo durante", Type: "number", Unit: "días", Default: 7, Min: f64(1), Max: f64(90),
				Help: "Cuántos días un device que apareció en la red (según Red) figura como \"Device nuevo\". No cuentan los que ya " +
					"estaban en el primer inventario ni los que tienen un nombre puesto en Red. El cambio vale desde el próximo escaneo.",
			},
			{
				Key: "security.key_expiry_days", Label: "Avisar vencimiento de llaves de Tailscale", Type: "number", Unit: "días", Default: 14, Min: f64(1), Max: f64(90),
				Help: "Con cuántos días de anticipación se marca que la llave de un nodo del tailnet vence (sale de tailscale status " +
					"--json en el server). Un nodo con la llave vencida no se conecta hasta que alguien vuelve a iniciar sesión. El " +
					"cambio vale desde el próximo escaneo.",
			},
			{
				Key: "security.history_days", Label: "Días de historial resuelto", Type: "number", Unit: "días", Default: 90, Min: f64(7), Max: f64(3650),
				Help: "Cuántos días se guardan los hallazgos resueltos (para ver qué se arregló y cuándo). Los open y los accepted no " +
					"se borran. Bajarlo borra los viejos en la próxima limpieza (una vez por hora).",
			},
		},
	}}
}

func (m *Module) every() time.Duration {
	return max(store.Duration(m.env.Settings, "security.every", 6*time.Hour), 15*time.Minute)
}

func (m *Module) intSetting(key string, def int) int { return store.Int(m.env.Settings, key, def) }

// ---------- loop ----------

// topics que escucha (ver el comentario del paquete).
var topics = []string{"hosts.live.", "hosts.removed", "net.devices"}

func (m *Module) Start(ctx context.Context) error {
	if m.err != nil {
		return m.err
	}
	if m.env.Prune != nil {
		m.env.Prune.Register(name, 0.01, func() int64 { return m.db.size(ctx) }, m.prune)
	}
	var events <-chan core.Event
	if m.env.Bus != nil {
		ch, unsub := m.env.Bus.Subscribe(topics...)
		defer unsub()
		events = ch
	}
	m.mu.Lock()
	m.nextAt = m.now().Add(m.startWait).UnixMilli()
	m.mu.Unlock()
	m.publish(true)
	timer := time.NewTimer(m.startWait)
	defer timer.Stop()
	trigger := "start"
	clean := time.NewTicker(time.Hour)
	defer clean.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case e := <-events:
			m.take(ctx, e)
		case t := <-m.kick:
			m.scan(ctx, t)
			timer.Reset(m.every())
			m.setNext(m.every())
		case <-timer.C:
			m.scan(ctx, trigger)
			trigger = "timer"
			timer.Reset(m.every())
			m.setNext(m.every())
		case host := <-m.factsCh:
			m.analyzeAgent(host)
		case <-m.lanCh:
			go m.lanScan(ctx)
		case <-m.cveCh:
			go m.cveScan(ctx)
		case <-clean.C:
			m.cleanup()
		}
	}
}

func (m *Module) setNext(d time.Duration) {
	m.mu.Lock()
	m.nextAt = m.now().Add(d).UnixMilli()
	m.mu.Unlock()
	m.publish(false)
}

// take guarda lo que dicen los topics que escucha.
func (m *Module) take(ctx context.Context, e core.Event) {
	raw, err := json.Marshal(e.Data)
	if err != nil {
		return
	}
	switch {
	case strings.HasPrefix(e.Topic, "hosts.live."):
		var h hostSnap
		if json.Unmarshal(raw, &h) == nil && h.ID != "" {
			m.mu.Lock()
			m.hosts[h.ID] = &h
			m.mu.Unlock()
		}
	case e.Topic == "hosts.removed":
		var v struct{ ID string }
		if json.Unmarshal(raw, &v) == nil && v.ID != "" {
			m.forgetHost(v.ID)
		}
	case e.Topic == "net.devices":
		var devs []netDevice
		if json.Unmarshal(raw, &devs) == nil {
			m.mu.Lock()
			m.devices, m.devOK = devs, true
			dirty := m.netDirty
			m.netDirty = false
			m.mu.Unlock()
			if dirty {
				// Terminó el escaneo de la LAN: la red con los puertos nuevos.
				now := m.now()
				m.apply(netRuns(devs, true, now, m.intSetting("security.new_device_days", 7)), now,
					func(c *Check) bool { return c.Category == catNet })
				m.publish(true)
			}
		}
	}
}

// forgetHost borra lo de un agente dado de baja.
func (m *Module) forgetHost(id string) {
	m.mu.Lock()
	delete(m.hosts, id)
	delete(m.facts, id)
	delete(m.factsAt, id)
	delete(m.agents, id)
	var ids []string
	var keys [][2]string
	for fid, f := range m.findings {
		if f.Host == id {
			ids = append(ids, fid)
			delete(m.findings, fid)
		}
	}
	for k, c := range m.checks {
		if c.Host == id {
			keys = append(keys, [2]string{c.ID, c.Host})
			delete(m.checks, k)
		}
	}
	m.mu.Unlock()
	if m.env.DB != nil {
		_ = m.db.deleteFindings(ids)
		_ = m.db.deleteChecks(keys)
		_ = m.db.deleteHost(id)
	}
	m.publish(true)
}

// ---------- escaneo ----------

// Scan pide un escaneo ya (POST /api/security/scan). Los agentes mandan su informe en el
// próximo push.
func (m *Module) Scan() {
	m.mu.Lock()
	m.scanReq = m.now().UnixMilli()
	m.mu.Unlock()
	select {
	case m.kick <- "manual":
	default:
	}
}

// scan corre todos los chequeos.
func (m *Module) scan(ctx context.Context, trigger string) {
	start := m.now()
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return
	}
	m.running = true
	m.mu.Unlock()
	m.publish(true)

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	server := m.collect(ctx)
	ts := m.tailscale(ctx)
	home := m.home()
	listen := m.listen()
	allowed := store.List(m.env.Settings, "core.allowed_hosts")
	now := m.now()

	m.mu.Lock()
	m.server = server
	hosts := map[string]*hostSnap{}
	for k, v := range m.hosts {
		c := *v
		hosts[k] = &c
	}
	devs, devOK := slices.Clone(m.devices), m.devOK
	facts := map[string]*core.SecurityFacts{}
	for k, v := range m.facts {
		facts[k] = v
	}
	factsAt := map[string]int64{}
	for k, v := range m.factsAt {
		factsAt[k] = v
	}
	agents := map[string]*agentState{}
	for k, v := range m.agents {
		c := *v
		agents[k] = &c
	}
	m.mu.Unlock()

	runs := m.analyzeAll(now, server, hosts, devs, devOK, ts, home, listen, allowed, facts, factsAt, agents)
	m.apply(runs, now, func(c *Check) bool { return c.ID != "docker_cves" })

	end := m.now()
	info := &ScanInfo{Started: start.UnixMilli(), Ended: end.UnixMilli(), TookMS: end.Sub(start).Milliseconds(), Trigger: trigger}
	m.mu.Lock()
	m.running, m.last = false, info
	m.mu.Unlock()
	if m.env.DB != nil {
		_ = m.db.kvSet("last_scan", info)
	}
	m.log("info", "escaneo de seguridad", "trigger", trigger, "ms", info.TookMS, "chequeos", len(runs))
	m.publish(true)
}

// analyzeAll arma los runs de todos los chequeos.
func (m *Module) analyzeAll(now time.Time, server *core.SecurityFacts, hosts map[string]*hostSnap, devs []netDevice, devOK bool,
	ts tsData, home *core.HomeFacts, listen, allowed []string, facts map[string]*core.SecurityFacts, factsAt map[string]int64,
	agents map[string]*agentState) []*run {
	var runs []*run
	selfPorts := portsOf(listen)
	if server != nil {
		runs = append(runs, hostRuns(m.hostCtx("server", hosts, now, selfPorts), server)...)
	}
	for id, f := range facts {
		if id == "server" {
			continue
		}
		runs = append(runs, hostRuns(m.hostCtx(id, hosts, now, nil), f)...)
	}
	// Discos de los agentes sin informe (el disco viene en hosts.live). Una placa no tiene disco.
	for id, h := range hosts {
		if id != "server" && h.Kind != "device" && facts[id] == nil {
			c := m.hostCtx(id, hosts, now, nil)
			runs = append(runs, diskRun(newRun("disk", catAgents, id), c))
		}
	}
	runs = append(runs, m.cveToolRun())
	runs = append(runs, netRuns(devs, devOK, now, m.intSetting("security.new_device_days", 7))...)
	runs = append(runs, tsRuns(ts, now, m.intSetting("security.key_expiry_days", 14))...)
	runs = append(runs, homeRuns(home)...)
	runs = append(runs, sentinelRuns(sentinelIn{listen: listen, allowed: allowed, version: m.version, hosts: hosts})...)
	runs = append(runs, agentReportRuns(hosts, agents, factsAt, now, m.every())...)
	return runs
}

func (m *Module) hostCtx(id string, hosts map[string]*hostSnap, now time.Time, selfPorts []int) hostCtx {
	cat := catAgents
	if id == "server" {
		cat = catServer
	}
	return hostCtx{host: id, category: cat, link: "#/hosts/" + id, snap: hosts[id], now: now, selfPorts: selfPorts,
		imageMaxAge: m.intSetting("security.image_max_age_days", 90)}
}

func portsOf(listen []string) []int {
	var out []int
	for _, a := range listen {
		if i := strings.LastIndexByte(a, ':'); i >= 0 {
			n := 0
			for _, c := range a[i+1:] {
				if c < '0' || c > '9' {
					n = 0
					break
				}
				n = n*10 + int(c-'0')
			}
			if n > 0 && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// analyzeAgent analiza el informe que acaba de llegar de un agente.
func (m *Module) analyzeAgent(id string) {
	now := m.now()
	m.mu.Lock()
	f := m.facts[id]
	hosts := map[string]*hostSnap{}
	for k, v := range m.hosts {
		c := *v
		hosts[k] = &c
	}
	agents := map[string]*agentState{}
	for k, v := range m.agents {
		c := *v
		agents[k] = &c
	}
	factsAt := map[string]int64{id: m.factsAt[id]}
	m.mu.Unlock()
	if f == nil {
		return
	}
	runs := hostRuns(m.hostCtx(id, hosts, now, nil), f)
	for _, r := range agentReportRuns(map[string]*hostSnap{id: hostsOr(hosts, id)}, agents, factsAt, now, m.every()) {
		runs = append(runs, r)
	}
	m.apply(runs, now, func(c *Check) bool {
		return c.Host == id && (c.Category == catAgents || c.Category == catDocker) && c.ID != "docker_cves"
	})
	m.publish(true)
}

func hostsOr(h map[string]*hostSnap, id string) *hostSnap {
	if s := h[id]; s != nil {
		return s
	}
	return &hostSnap{ID: id, Kind: "agent"}
}

// agentHook es core.Hooks.AgentSecurity: hosts lo llama en cada push de un agente. Devuelve si
// hay que pedirle el informe: si nunca mandó, si el último tiene más de security.every o si
// hubo un escaneo a pedido después.
func (m *Module) agentHook(id string, f *core.SecurityFacts) bool {
	now := m.now()
	m.mu.Lock()
	a := m.agents[id]
	if a == nil {
		a = &agentState{}
		m.agents[id] = a
	}
	a.lastPush = now
	if f != nil {
		m.facts[id], m.factsAt[id] = f, now.UnixMilli()
		a.asks, a.firstAsk = 0, time.Time{}
		m.mu.Unlock()
		if m.env.DB != nil {
			if err := m.db.saveFacts(id, now.UnixMilli(), f); err != nil {
				m.log("warn", "no se pudo guardar el informe de un agente", "host", id, "err", err)
			}
		}
		select {
		case m.factsCh <- id:
		default:
		}
		return false
	}
	at := m.factsAt[id]
	due := at == 0 || now.UnixMilli()-at >= m.every().Milliseconds() || m.scanReq > at
	if due {
		if a.asks == 0 {
			a.firstAsk = now
		}
		a.asks++
	}
	m.mu.Unlock()
	return due
}

// ---------- aplicar resultados ----------

// apply guarda los resultados: actualiza los hallazgos de cada run y marca resueltos los que
// ya no aparecen. scope dice qué chequeos guardados se dan por corridos en esta pasada: los que
// no volvieron a aparecer se borran (y sus hallazgos se resuelven), por ejemplo los de Docker en
// un equipo que ya no lo tiene.
func (m *Module) apply(runs []*run, now time.Time, scope func(*Check) bool) {
	ms := now.UnixMilli()
	m.mu.Lock()
	var changed []*Finding
	var checks []*Check
	ran := map[string]bool{}
	for _, r := range runs {
		key := checkKey(r.Check, r.Host)
		ran[key] = true
		c := &Check{ID: r.Check, Category: r.Category, Host: r.Host, Result: r.result(), Note: r.Note, RanAt: ms}
		fillCheck(c)
		m.checks[key] = c
		checks = append(checks, c)
		if c.Result == resSkip || c.Result == resErr {
			continue
		}
		seen := map[string]bool{}
		for i := range r.Findings {
			nf := r.Findings[i]
			nf.ID = findingID(nf.Check, nf.Host, nf.Resource)
			if seen[nf.ID] {
				continue
			}
			seen[nf.ID] = true
			old := m.findings[nf.ID]
			if old == nil {
				nf.FirstSeen, nf.LastSeen, nf.present = ms, ms, true
				nf.updateState()
				f := nf
				m.findings[f.ID] = &f
				changed = append(changed, &f)
				continue
			}
			old.Category, old.Severity, old.Title, old.Detail, old.Fix, old.Command, old.Link =
				nf.Category, nf.Severity, nf.Title, nf.Detail, nf.Fix, nf.Command, nf.Link
			old.LastSeen, old.present, old.ResolvedAt = ms, true, 0
			old.updateState()
			changed = append(changed, old)
		}
		for _, f := range m.findings {
			if f.Check == r.Check && f.Host == r.Host && f.present && !seen[f.ID] {
				f.present, f.ResolvedAt = false, ms
				f.updateState()
				changed = append(changed, f)
			}
		}
	}
	// Chequeos del alcance que esta vez no corrieron: ya no aplican.
	var gone [][2]string
	for key, c := range m.checks {
		if ran[key] || scope == nil || !scope(c) {
			continue
		}
		gone = append(gone, [2]string{c.ID, c.Host})
		delete(m.checks, key)
		for _, f := range m.findings {
			if f.Check == c.ID && f.Host == c.Host && f.present {
				f.present, f.ResolvedAt = false, ms
				f.updateState()
				changed = append(changed, f)
			}
		}
	}
	m.mu.Unlock()
	if m.env.DB != nil {
		if err := m.db.save(changed, checks); err != nil {
			m.log("warn", "no se pudieron guardar los hallazgos", "err", err)
		}
		if err := m.db.deleteChecks(gone); err != nil {
			m.log("warn", "no se pudieron borrar chequeos viejos", "err", err)
		}
	}
}

// ---------- aceptar ----------

var (
	errNotFound = &apiErr{404, "no hay ningún hallazgo con ese id"}
	errReason   = &apiErr{400, "falta el motivo (por qué se acepta o no aplica)"}
	errLong     = &apiErr{400, "el motivo es de 300 caracteres como mucho"}
)

type apiErr struct {
	status int
	msg    string
}

func (e *apiErr) Error() string { return e.msg }

// Accept marca un hallazgo como aceptado (no cuenta para el score) con un motivo.
func (m *Module) Accept(id, reason string) (Finding, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Finding{}, errReason
	}
	if len([]rune(reason)) > 300 {
		return Finding{}, errLong
	}
	return m.setAccepted(id, reason)
}

// Unaccept saca la aceptación.
func (m *Module) Unaccept(id string) (Finding, error) { return m.setAccepted(id, "") }

func (m *Module) setAccepted(id, reason string) (Finding, error) {
	m.mu.Lock()
	f := m.findings[id]
	if f == nil {
		m.mu.Unlock()
		return Finding{}, errNotFound
	}
	if reason == "" {
		f.AcceptedAt, f.AcceptedReason = 0, ""
	} else {
		f.AcceptedAt, f.AcceptedReason = m.now().UnixMilli(), reason
	}
	f.updateState()
	out := *f
	m.mu.Unlock()
	if m.env.DB != nil {
		if err := m.db.save([]*Finding{&out}, nil); err != nil {
			return Finding{}, err
		}
	}
	m.log("info", map[bool]string{true: "hallazgo aceptado", false: "hallazgo vuelve a contar"}[reason != ""], "titulo", out.Title, "host", out.Host)
	m.publish(true)
	return out, nil
}

// ---------- lecturas ----------

// Filter es lo que se puede filtrar en GET /api/security/findings.
type Filter struct {
	Severity, Category, Host, State string
}

// Findings devuelve los hallazgos filtrados, de más grave a menos y después por última vez visto.
func (m *Module) Findings(fl Filter) []Finding {
	m.mu.Lock()
	out := []Finding{}
	for _, f := range m.findings {
		if fl.Severity != "" && sevRank[f.Severity] < sevRank[fl.Severity] ||
			fl.Category != "" && f.Category != fl.Category || fl.Host != "" && f.Host != fl.Host ||
			fl.State != "" && f.State != fl.State {
			continue
		}
		out = append(out, *f)
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.State == stOpen) != (b.State == stOpen) {
			return a.State == stOpen
		}
		if sevRank[a.Severity] != sevRank[b.Severity] {
			return sevRank[a.Severity] > sevRank[b.Severity]
		}
		if a.LastSeen != b.LastSeen {
			return a.LastSeen > b.LastSeen
		}
		return a.ID < b.ID
	})
	return out
}

var catOrder = map[string]int{catServer: 0, catDocker: 1, catNet: 2, catTailscale: 3, catHome: 4, catSentinel: 5, catAgents: 6}

// Checks devuelve el último resultado de cada chequeo en cada host, por categoría.
func (m *Module) Checks() []Check {
	m.mu.Lock()
	open := map[string]int{}
	for _, f := range m.findings {
		if f.State == stOpen {
			open[checkKey(f.Check, f.Host)]++
		}
	}
	out := make([]Check, 0, len(m.checks))
	for k, c := range m.checks {
		cc := *c
		cc.Open = open[k]
		out = append(out, cc)
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if catOrder[a.Category] != catOrder[b.Category] {
			return catOrder[a.Category] < catOrder[b.Category]
		}
		if a.Host != b.Host {
			return a.Host < b.Host
		}
		return a.Title < b.Title
	})
	return out
}

// Summary arma el resumen.
func (m *Module) Summary() Summary {
	tool := m.cveTool()
	_, nmapErr := m.lookPath("nmap")
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Summary{How: scoreHow, Counts: map[string]int{sevOK: 0, sevInfo: 0, sevWarn: 0, sevCrit: 0}, LastScan: m.last,
		Running: m.running, Every: int(m.every().Seconds()), LANScan: m.lan, CVE: m.cve}
	for _, f := range m.findings {
		switch f.State {
		case stOpen:
			s.Counts[f.Severity]++
		case stAccepted:
			s.Accepted++
		}
	}
	for _, c := range m.checks {
		s.Checks++
		if c.Result == sevOK {
			s.Counts[sevOK]++
		}
	}
	s.Score, s.Grade = Score(s.Counts[sevCrit], s.Counts[sevWarn], s.Counts[sevInfo])
	if m.nextAt > 0 {
		n := m.nextAt
		s.NextAt = &n
	}
	s.LANScan.Available = core.Hooks.NetScanPorts != nil && nmapErr == nil
	s.CVE.Tool = tool
	for id, a := range m.agents {
		if a.asks > 0 && m.factsAt[id] < a.firstAsk.UnixMilli() && m.now().Sub(a.firstAsk) < 5*time.Minute {
			s.Pending++
		}
	}
	return s
}

// publish manda security.summary (si cambió o force) y security.findings.
func (m *Module) publish(force bool) {
	if m.env.Bus == nil {
		return
	}
	s := m.Summary()
	b, _ := json.Marshal(s)
	m.mu.Lock()
	same := string(b) == m.pubSig
	m.pubSig = string(b)
	var open []openRef
	var scanAt int64
	if m.last != nil {
		scanAt = m.last.Ended
	}
	if force || !same {
		open = []openRef{}
		for _, f := range m.findings {
			if f.State == stOpen && f.Severity != sevOK {
				open = append(open, openRef{ID: f.ID, Check: f.Check, Category: f.Category, Host: f.Host, Severity: f.Severity, Title: f.Title, Link: f.Link})
			}
		}
		sort.Slice(open, func(i, j int) bool { return open[i].ID < open[j].ID })
	}
	m.mu.Unlock()
	if same && !force {
		return
	}
	m.env.Bus.Publish("security.summary", s)
	m.env.Bus.Publish("security.findings", map[string]any{"scan_at": scanAt, "open": open})
}

// ---------- limpieza ----------

func (m *Module) cleanup() {
	days := m.intSetting("security.history_days", 90)
	cut := m.now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	m.mu.Lock()
	var ids []string
	for id, f := range m.findings {
		if !f.present && f.ResolvedAt > 0 && f.ResolvedAt < cut {
			ids = append(ids, id)
			delete(m.findings, id)
		}
	}
	m.mu.Unlock()
	if m.env.DB != nil && len(ids) > 0 {
		_ = m.db.deleteFindings(ids)
	}
}

// prune libera espacio si la base se pasa: borra los resueltos más viejos (nunca los open ni
// los accepted).
func (m *Module) prune(ctx context.Context, bytes int64) error {
	n, err := m.db.pruneResolved(ctx, bytes)
	if err != nil || n == 0 {
		return err
	}
	fs, err := m.db.loadFindings()
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.findings = fs
	m.mu.Unlock()
	return nil
}
