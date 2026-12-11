// Package apps arma la lista de las apps vivas del server: contenedores de Docker
// (agrupados por proyecto de compose), programas nativos que escuchan en un puerto TCP y
// lo que publica `tailscale serve`. Para cada una calcula el link para abrirla por el
// tailnet, el logo (dashboard-icons o el favicon de la app, cacheado en
// DataDir/apps/icons), una descripción corta, el estado, el uptime y el uso de CPU y RAM
// (de su cgroup). El usuario puede pisar nombre, descripción, logo, link y ocultarla
// (tabla apps_overrides).
//
// Rutas: GET /api/apps, PUT /api/apps/{id}, POST /api/apps/refresh, GET /api/apps/icon/{id}.
// Topics: apps.list (cuando cambia algo), apps.states (id, nombre y estado de todas, también
// las ocultas, cuando cambia alguno; lo usan las alertas) y apps.stats (CPU y RAM, solo si
// alguien mira).
package apps

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Module es el módulo apps.
type Module struct {
	env    core.Env
	scan   *scanner
	prober *prober
	icons  *iconStore
	store  overrides

	// fuentes de datos (reemplazables en tests)
	listContainers func(ctx context.Context) ([]container, error)
	listListeners  func() ([]listener, error)
	readTS         func(ctx context.Context) tsInfo

	refreshMu sync.Mutex // una vuelta de descubrimiento a la vez
	kick      chan struct{}

	mu         sync.RWMutex
	base       []*App // lo detectado, sin overrides
	list       []*App // con overrides, ordenado
	overrides  map[string]Override
	lastWeb    map[string]bool // si cada app respondió web alguna vez (para las paradas)
	lastSig    string
	lastStates string // lo último publicado en apps.states
	cpuPrev    map[string]cpuSample
	errs       map[string]string // último error por fuente, para loguear solo los cambios

	// Sentinel mismo: sus puertos no son una app. Se leen una vez en New; los tests los
	// pisan porque el pid real del binario de test puede coincidir con uno del /proc falso.
	selfPid int
	selfCG  string
}

type cpuSample struct {
	usec uint64
	at   time.Time
}

// New crea el módulo apps.
func New(env core.Env) core.Module {
	m := &Module{
		env:       env,
		scan:      newScanner(),
		prober:    newProber(),
		icons:     newIconStore(filepath.Join(env.DataDir, "apps", "icons")),
		store:     overrides{db: env.DB},
		kick:      make(chan struct{}, 1),
		overrides: map[string]Override{},
		lastWeb:   map[string]bool{},
		cpuPrev:   map[string]cpuSample{},
		errs:      map[string]string{},
	}
	m.listContainers = func(ctx context.Context) ([]container, error) {
		return newDockerClient(m.str("apps.docker_socket")).containers(ctx)
	}
	m.listListeners = m.scan.listeners
	m.readTS = func(ctx context.Context) tsInfo { return readTailscale(ctx, "tailscale") }
	m.selfPid = os.Getpid()
	if cg := m.scan.cgroupOf(m.selfPid); strings.HasSuffix(cg, ".service") {
		m.selfCG = cg
	}

	ctx := context.Background()
	if err := m.store.init(ctx); err != nil {
		m.log("error", "no se pudo crear la tabla apps_overrides", "err", err)
	}
	if ov, err := m.store.load(ctx); err != nil {
		m.log("error", "no se pudieron leer los cambios de las apps", "err", err)
	} else {
		m.overrides = ov
	}
	if env.Settings != nil && env.Settings.OnChange != nil {
		env.Settings.OnChange("apps.", func(string) { m.trigger() })
	}
	if env.Prune != nil {
		// la tabla tiene una fila por app editada: no crece sola, no hay nada que podar
		env.Prune.Register("apps", 0.001, m.dbSize, func(context.Context, int64) error { return nil })
	}
	return m
}

func (m *Module) Name() string { return "apps" }

// Start descubre enseguida y después cada apps.refresh segundos o cuando se pide.
func (m *Module) Start(ctx context.Context) error {
	for {
		m.Refresh(ctx)
		t := time.NewTimer(time.Duration(m.num("apps.refresh")) * time.Second)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		case <-m.kick:
			t.Stop()
		}
	}
}

func (m *Module) trigger() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// Refresh hace una vuelta completa de descubrimiento y publica si cambió algo.
func (m *Module) Refresh(ctx context.Context) {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	conts, err := m.listContainers(ctx)
	m.noteErr("docker", err)
	ls, err := m.listListeners()
	m.noteErr("proc", err)
	ts := m.readTS(ctx)

	apps := buildApps(conts, ls, buildOpts{exclude: m.excludeSet(), selfPid: m.selfPid, selfCgroup: m.selfCG})
	host := ts.DNSName
	if m.str("apps.link_mode") == "manual" {
		host = strings.TrimSpace(m.str("apps.link_host"))
	}
	ttl := time.Duration(m.num("apps.probe_every")) * time.Second
	resolveLinks(ctx, apps, ts, host, func(ctx context.Context, addr string) probeResult {
		return m.prober.get(ctx, addr, ttl)
	})
	keep := map[string]bool{}
	for _, a := range apps {
		for i := range a.Ports {
			if a := probeAddr(&a.Ports[i]); a != "" {
				keep[a] = true
			}
		}
	}
	m.prober.forget(keep)
	m.measure(apps)

	m.mu.Lock()
	for _, a := range apps {
		if a.Web {
			m.lastWeb[a.ID] = true
		} else if a.State == "stopped" && m.lastWeb[a.ID] {
			a.Web = true // estaba andando como web antes de pararse
		}
		a.Auto = AutoInfo{Name: a.Name, Desc: a.Desc, URL: a.URL}
	}
	m.base = apps
	m.mu.Unlock()
	m.apply(ctx, true)
}

// apply pone los overrides y los logos sobre lo detectado, ordena y publica si cambió.
// fetch=false: solo logos que ya están en disco (para responder rápido a un PUT).
func (m *Module) apply(ctx context.Context, fetch bool) {
	m.mu.RLock()
	base := m.base
	ovs := make(map[string]Override, len(m.overrides))
	for k, v := range m.overrides {
		ovs[k] = v
	}
	m.mu.RUnlock()

	online := m.boolean("apps.icons_online")
	iconBase := m.str("apps.icon_base")
	list := make([]*App, 0, len(base))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, b := range base {
		a := *b
		a.Ports = append([]Port(nil), b.Ports...)
		a.Parts = append([]Part(nil), b.Parts...)
		a.Icon, a.iconKey, a.Override = nil, "", nil
		cands := a.iconCands
		if ov, ok := ovs[a.ID]; ok {
			ovc := ov
			a.Override = &ovc
			if ov.Name != "" {
				a.Name = ov.Name
			}
			if ov.Desc != "" {
				a.Desc = ov.Desc
			}
			if ov.URL != "" {
				a.URL = ov.URL
			}
			a.Hidden = ov.Hidden
			if ov.Icon != "" {
				c := iconCand{"slug", ov.Icon}
				if strings.Contains(ov.Icon, "://") {
					c.kind = "url"
				}
				cands = append([]iconCand{c}, cands...)
			}
		}
		ap := &a
		list = append(list, ap)
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			for _, c := range cands {
				var key string
				var ok bool
				if fetch {
					key, ok = m.icons.ensure(ctx, c, ap.ID, iconBase, online)
				} else {
					key = iconKey(c, ap.ID)
					_, ok = m.icons.cached(key)
				}
				if ok {
					ap.iconKey = key
					u := "/api/apps/icon/" + ap.ID + "?v=" + shortHash(key)
					ap.Icon = &u
					return
				}
			}
		}()
	}
	wg.Wait()
	sortApps(list)

	m.mu.Lock()
	m.list = list
	m.mu.Unlock()
	m.publish(list)
}

func sortApps(list []*App) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if (a.URL != "") != (b.URL != "") {
			return a.URL != ""
		}
		an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if an != bn {
			return an < bn
		}
		return a.ID < b.ID
	})
}

// visible filtra según los settings (ocultas, servicios sin web, paradas) y devuelve
// copias con el uptime al día.
func (m *Module) visible(list []*App, all bool) []App {
	out := make([]App, 0, len(list))
	showSvc, showStopped := m.boolean("apps.show_services"), m.boolean("apps.show_stopped")
	now := time.Now()
	for _, a := range list {
		if !all && (a.Hidden || (!a.Web && !showSvc) || (a.State == "stopped" && !showStopped)) {
			continue
		}
		c := *a
		if c.Ports == nil {
			c.Ports = []Port{}
		}
		if c.State != "stopped" {
			c.Uptime = sinceToUptime(c.Since, now)
		}
		out = append(out, c)
	}
	return out
}

// publish manda apps.list si cambió algo que importa (no el uptime ni el consumo) y
// apps.stats si alguien lo mira.
func (m *Module) publish(list []*App) {
	if m.env.Bus == nil {
		return
	}
	vis := m.visible(list, false)
	sig := signature(vis)
	m.mu.Lock()
	changed := sig != m.lastSig
	m.lastSig = sig
	m.mu.Unlock()
	if changed {
		m.env.Bus.Publish("apps.list", vis)
	}
	m.mu.RLock()
	var hidden []string
	for id, ov := range m.overrides {
		if ov.Hidden {
			hidden = append(hidden, id)
		}
	}
	m.mu.RUnlock()
	states := statesOf(list, hidden)
	ssig, _ := json.Marshal(states)
	m.mu.Lock()
	schanged := string(ssig) != m.lastStates
	m.lastStates = string(ssig)
	m.mu.Unlock()
	if schanged {
		m.env.Bus.Publish("apps.states", states)
	}
	if m.env.Bus.Subscribers("apps.stats") > 0 {
		type st struct {
			ID     string   `json:"id"`
			CPU    *float64 `json:"cpu"`
			RAM    *uint64  `json:"ram"`
			Uptime int64    `json:"uptime"`
		}
		out := make([]st, 0, len(vis))
		for _, a := range vis {
			out = append(out, st{a.ID, a.CPU, a.RAM, a.Uptime})
		}
		m.env.Bus.Publish("apps.stats", out)
	}
}

// AppState es un renglón de apps.states: el estado de cada app, también de las ocultas, las
// paradas y los servicios sin web (apps.list los filtra según Settings). Los contenedores que
// terminan bien y no se reinician (un "init" de compose) no van. Las ocultas van con Hidden
// (las alertas no avisan por ellas), incluso si ya no existen: así una app que se ocultó y
// después se borró no queda avisando que desapareció.
type AppState struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Kind   string      `json:"kind"`
	State  string      `json:"state"`
	Hidden bool        `json:"hidden,omitempty"`
	Parts  []PartState `json:"parts,omitempty"` // solo si la app tiene más de un contenedor
}

type PartState struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// statesOf arma apps.states; hidden son los ids que el usuario ocultó (existan o no).
func statesOf(list []*App, hidden []string) []AppState {
	out := make([]AppState, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, a := range list {
		seen[a.ID] = true
		s := AppState{ID: a.ID, Name: a.Name, Kind: a.Kind, State: a.State, Hidden: a.Hidden}
		if len(a.Parts) > 1 {
			for _, p := range a.Parts {
				if !p.oneShot {
					s.Parts = append(s.Parts, PartState{p.Name, p.State})
				}
			}
		}
		out = append(out, s)
	}
	sort.Strings(hidden)
	for _, id := range hidden {
		if !seen[id] {
			out = append(out, AppState{ID: id, Hidden: true})
		}
	}
	return out
}

// signature resume lo que, si cambia, merece avisar a la UI.
func signature(list []App) string {
	type part struct{ N, S string }
	type sig struct {
		ID, Name, Desc, URL, State, Kind string
		Icon                             string
		Web, Hidden                      bool
		Since                            int64
		Ports                            []string
		Parts                            []part
	}
	out := make([]sig, 0, len(list))
	for _, a := range list {
		s := sig{ID: a.ID, Name: a.Name, Desc: a.Desc, URL: a.URL, State: a.State, Kind: a.Kind, Web: a.Web, Hidden: a.Hidden, Since: a.Since}
		if a.Icon != nil {
			s.Icon = *a.Icon
		}
		for _, p := range a.Ports {
			s.Ports = append(s.Ports, p.Proto+"/"+p.Scope+"/"+p.URL+"/"+strconv.Itoa(p.Port))
		}
		for _, p := range a.Parts {
			s.Parts = append(s.Parts, part{p.Name, p.State + p.Health})
		}
		out = append(out, s)
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// measure lee CPU y RAM del cgroup de cada contenedor y de cada servicio nativo.
// CPU es % del equipo entero (100 = todos los núcleos al máximo).
func (m *Module) measure(apps []*App) {
	now := time.Now()
	ncpu := float64(runtime.NumCPU())
	next := map[string]cpuSample{}
	read := func(cg string) (*float64, *uint64) {
		usec, mem, ok := m.scan.cgroupUsage(cg)
		if !ok {
			return nil, nil
		}
		next[cg] = cpuSample{usec, now}
		ram := mem
		var cpu *float64
		if prev, ok := m.cpuPrev[cg]; ok && usec >= prev.usec {
			if el := now.Sub(prev.at).Microseconds(); el > 0 {
				v := float64(usec-prev.usec) / float64(el) / ncpu * 100
				// Cuatro decimales: lo que da menos de 0,05 % la UI lo muestra en milicores, y con
				// un decimal casi todas las apps quietas llegarían como 0.
				v = float64(int64(v*1e4+0.5)) / 1e4
				cpu = &v
			}
		}
		return cpu, &ram
	}
	add := func(a *App, cpu *float64, ram *uint64) {
		if cpu != nil {
			if a.CPU == nil {
				a.CPU = new(float64)
			}
			*a.CPU += *cpu
		}
		if ram != nil {
			if a.RAM == nil {
				a.RAM = new(uint64)
			}
			*a.RAM += *ram
		}
	}
	for _, a := range apps {
		for i := range a.Parts {
			p := &a.Parts[i]
			if p.pid <= 0 {
				continue
			}
			p.CPU, p.RAM = read(m.scan.cgroupOf(p.pid))
			add(a, p.CPU, p.RAM)
		}
		for _, cg := range a.cgroups {
			if _, seen := next[cg]; seen {
				continue // varios procesos del mismo cgroup
			}
			cpu, ram := read(cg)
			add(a, cpu, ram)
		}
		if a.CPU != nil {
			v := float64(int64(*a.CPU*1e4+0.5)) / 1e4 // cuatro decimales, como cada parte
			a.CPU = &v
		}
	}
	m.cpuPrev = next
}

func (m *Module) dbSize() int64 {
	if m.env.DB == nil {
		return 0
	}
	var n int64
	_ = m.env.DB.QueryRow(`SELECT COALESCE(SUM(LENGTH(id) + LENGTH(name) + LENGTH(description) + LENGTH(icon) + LENGTH(url) + 24), 0) FROM apps_overrides`).Scan(&n)
	return n
}

func (m *Module) noteErr(src string, err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	m.mu.Lock()
	old := m.errs[src]
	m.errs[src] = msg
	m.mu.Unlock()
	switch {
	case msg != "" && msg != old:
		m.log("warn", "no se pudo leer "+src, "err", msg)
	case msg == "" && old != "":
		m.log("info", "se pudo leer "+src+" de nuevo")
	}
}

func (m *Module) log(level, msg string, kv ...any) {
	if m.env.Log != nil {
		m.env.Log.Log(level, "apps", msg, kv...)
	}
}
