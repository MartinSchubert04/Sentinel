// Package home es la sección Hogar: lo que junta Home Assistant, en vivo y solo para mirar.
// La única acción que manda es notify.* (call_service), para los avisos de las alertas
// (core.Hooks.HomeNotify). Habla con HA por su WebSocket (/api/websocket) con el token de un
// usuario (setting secreto home.token; alcanza con un usuario sin administrador).
//
// Al conectarse pide get_config y auth/current_user (versión y usuario), los registros de
// áreas, pisos, dispositivos y entidades, entity/source, config_entries/get (integraciones
// que no arrancaron) y manifest/list (nombres de las integraciones). Después se suscribe a
// subscribe_entities (estados en formato comprimido: solo viajan las diferencias); si HA no
// lo tiene o no lo deja, usa subscribe_events state_changed + get_states. También escucha
// los *_registry_updated para releer los registros. Cada comando que falla por permisos
// queda anotado en el estado (Status.Missing) y lo que depende de él se oculta en la UI: no
// se le pide admin a nadie. Si se corta, reconecta con espera creciente (1 s → 1 min; 5 min
// si el token es inválido, o enseguida si cambia la URL o el token) y manda ping cada 30 s.
//
// El estado vive en memoria. Se publica en el bus solo si alguien mira: home.states (lo que
// cambió, agrupado cada 300 ms) y home.entity.<id> (la entidad completa, con atributos).
//
// Historia propia mínima: de los sensores numéricos seguidos (por tipo, home.track_classes,
// o por nombre, home.track; 300 como mucho) se guarda el promedio, mínimo y máximo por minuto
// (home_minute, home.minute_days días) y por hora (home_hour), con pruner en core.Budget. La
// historia de lo demás se le pide a HA (history/history_during_period) cuando alguien la mira.
//
// Salud (topic home.health, cada 30 s si alguien escucha y solo si cambió): la conexión, las
// entidades no disponibles, las de batería baja y las integraciones que no arrancaron. Es lo
// que miran las alertas: un resumen chico que no hace publicar home.states.
//
// Para el módulo net publica home.trackers: los device_tracker con IP o MAC (los clientes que
// ve la integración del router), solo si alguien escucha y solo cuando cambia alguno.
//
// Rutas: GET /api/home/status, /areas, /devices, /entities, /entity/{id}, /summary.
// Topics: home.states, home.entity.<id>, home.status, home.health, home.trackers.
package home

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

// errReconnect: cambiaron la URL o el token; se reconecta enseguida.
var errReconnect = errors.New("cambió la configuración")

// Module es el módulo home.
type Module struct {
	env core.Env
	err error
	now func() time.Time

	// tiempos (los tests los achican)
	backoffMin, backoffMax, authWait, pingEvery, regDebounce, pubDelay time.Duration

	reconnect chan struct{}
	regKick   chan struct{}

	cfgMu sync.RWMutex
	cfg   config

	mu          sync.RWMutex
	states      map[string]haState
	areas       map[string]regArea
	floors      map[string]string
	devices     map[string]regDevice
	regEntities map[string]regEntity
	sources     map[string]string // entity_id → integración (entity/source)
	entries     map[string]configEntry
	names       map[string]string // dominio de integración → nombre
	tracked     map[string]bool
	recent      []Change
	st          Status
	c           *conn

	pubMu    sync.Mutex
	pubIDs   map[string]bool
	pubTimer *time.Timer

	hist *recorder
}

// Status es el estado de la conexión con HA (GET /api/home/status, topic home.status).
type Status struct {
	Configured bool      `json:"configured"`
	State      string    `json:"state"` // unconfigured | connecting | connected | error | auth_invalid
	Error      string    `json:"error,omitempty"`
	URL        string    `json:"url"`
	Version    string    `json:"ha_version,omitempty"`
	Location   string    `json:"location,omitempty"`
	User       *User     `json:"user,omitempty"`
	Since      int64     `json:"since,omitempty"`    // ms: desde cuándo está en este estado
	RetryAt    int64     `json:"retry_at,omitempty"` // ms: próximo intento si está caído
	LastData   int64     `json:"last_data,omitempty"`
	Mode       string    `json:"mode,omitempty"` // subscribe_entities | state_changed
	Missing    []Missing `json:"missing"`
	Caps       Caps      `json:"caps"`
	Entities   int       `json:"entities"`
	Tracked    int       `json:"tracked"`
}

// User es el usuario de HA dueño del token.
type User struct {
	Name    string `json:"name"`
	IsAdmin bool   `json:"is_admin"`
	IsOwner bool   `json:"is_owner"`
}

// Missing es algo que HA no dejó hacer (o que esa versión no tiene).
type Missing struct {
	Command string `json:"command"`
	What    string `json:"what"`            // qué se pierde, en castellano
	Reason  string `json:"reason"`          // unauthorized | unknown_command | error
	Error   string `json:"error,omitempty"` // lo que dijo HA
	Admin   bool   `json:"admin,omitempty"` // HA pide admin para esto
}

// Caps dice qué partes andan, para que la UI oculte lo que no.
type Caps struct {
	Areas        bool `json:"areas"`
	Devices      bool `json:"devices"`
	Registry     bool `json:"registry"`
	Integrations bool `json:"integrations"` // estado de las integraciones (config_entries/get)
	History      bool `json:"history"`
}

// Change es un cambio de estado reciente (no de sensores numéricos: esos cambian siempre).
type Change struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
	From  string `json:"from,omitempty"`
	TS    int64  `json:"ts"` // ms
}

// New crea el módulo home.
func New(env core.Env) core.Module {
	m := &Module{
		env: env, now: time.Now,
		backoffMin: time.Second, backoffMax: time.Minute, authWait: 5 * time.Minute,
		pingEvery: 30 * time.Second, regDebounce: 3 * time.Second, pubDelay: 300 * time.Millisecond,
		reconnect: make(chan struct{}, 1), regKick: make(chan struct{}, 1),
		states: map[string]haState{}, areas: map[string]regArea{}, floors: map[string]string{},
		devices: map[string]regDevice{}, regEntities: map[string]regEntity{}, sources: map[string]string{},
		entries: map[string]configEntry{}, names: map[string]string{}, tracked: map[string]bool{},
		pubIDs: map[string]bool{},
	}
	m.hist = newRecorder()
	m.cfg = m.loadConfig()
	m.st = Status{State: "unconfigured", URL: m.cfg.url, Missing: []Missing{}}
	if env.DB != nil {
		if m.err = store.Migrate(env.DB, "home", migrations); m.err != nil {
			m.log("error", "no se pudo preparar la base", "err", m.err)
		}
	}
	if env.Settings != nil && env.Settings.OnChange != nil {
		env.Settings.OnChange("home.", m.onSetting)
	}
	core.Hooks.HomeNotify = m.Notify
	core.Hooks.HomeNotifyServices = m.NotifyServices
	core.Hooks.HomeSecurity = m.SecurityFacts
	return m
}

func (m *Module) Name() string { return "home" }

func (m *Module) log(level, msg string, kv ...any) {
	if m.env.Log != nil {
		m.env.Log.Log(level, "home", msg, kv...)
	}
}

func (m *Module) config() config {
	m.cfgMu.RLock()
	defer m.cfgMu.RUnlock()
	return m.cfg
}

func (m *Module) onSetting(key string) {
	old := m.config()
	c := m.loadConfig()
	m.cfgMu.Lock()
	m.cfg = c
	m.cfgMu.Unlock()
	if key == "home.token" || (key == "home.url" && c.url != old.url) {
		select {
		case m.reconnect <- struct{}{}:
		default:
		}
	}
}

func (m *Module) token() string {
	if m.env.Settings == nil || m.env.Settings.Secret == nil {
		return ""
	}
	t, _ := m.env.Settings.Secret("home.token")
	return strings.TrimSpace(t)
}

// Start conecta y reconecta hasta que se cancela ctx.
func (m *Module) Start(ctx context.Context) error {
	if m.err != nil {
		return m.err
	}
	if m.env.Prune != nil && m.env.DB != nil {
		m.env.Prune.Register("home", 0.05, func() int64 { return store.PrefixSize(ctx, m.env.DB, "home_") }, m.prune)
	}
	go m.historyLoop(ctx)
	go m.healthLoop(ctx)

	backoff := m.backoffMin
	for {
		cfg, token := m.config(), m.token()
		if token == "" {
			m.setStatus(func(s *Status) {
				*s = Status{State: "unconfigured", URL: cfg.url, Missing: []Missing{}, Since: m.now().UnixMilli()}
			})
			m.clear()
			select {
			case <-ctx.Done():
				return nil
			case <-m.reconnect:
				continue
			}
		}
		m.setStatus(func(s *Status) {
			s.Configured, s.URL, s.Error, s.RetryAt = true, cfg.url, "", 0
			if s.State != "connecting" {
				s.State, s.Since = "connecting", m.now().UnixMilli()
			}
		})
		start := m.now()
		c, err := dial(ctx, cfg.url, token)
		if err == nil {
			err = m.session(ctx, c)
		}
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, errReconnect) {
			backoff = m.backoffMin
			continue
		}
		if m.now().Sub(start) > 2*time.Minute {
			backoff = m.backoffMin
		}
		wait, state := backoff, "error"
		if errors.Is(err, errAuth) {
			wait, state = m.authWait, "auth_invalid"
		}
		m.log("warn", "sin conexión con Home Assistant", "err", err, "reintento", wait.String())
		m.setStatus(func(s *Status) {
			if s.State != state {
				s.Since = m.now().UnixMilli()
			}
			s.State, s.Error, s.RetryAt = state, errText(err), m.now().Add(wait).UnixMilli()
		})
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-m.reconnect:
			t.Stop()
			backoff = m.backoffMin
		case <-t.C:
			backoff = min(backoff*2, m.backoffMax)
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, errAuth) {
		return "Home Assistant rechazó el token: revisalo en Settings → Hogar."
	}
	return err.Error()
}

// clear olvida todo lo de HA (se borró el token).
func (m *Module) clear() {
	m.mu.Lock()
	m.states = map[string]haState{}
	m.areas, m.floors, m.devices = map[string]regArea{}, map[string]string{}, map[string]regDevice{}
	m.regEntities, m.sources, m.entries = map[string]regEntity{}, map[string]string{}, map[string]configEntry{}
	m.recent = nil
	m.mu.Unlock()
	m.publishTrackers(nil, true)
}

func (m *Module) setStatus(fn func(*Status)) {
	m.mu.Lock()
	before := m.st.State + m.st.Error
	fn(&m.st)
	m.st.Entities = len(m.states)
	changed := before != m.st.State+m.st.Error
	st := m.statusCopy()
	m.mu.Unlock()
	if changed && m.env.Bus != nil && m.env.Bus.Subscribers("home.status") > 0 {
		m.env.Bus.Publish("home.status", st)
	}
}

// statusCopy: con m.mu tomado.
func (m *Module) statusCopy() Status {
	s := m.st
	s.Missing = append([]Missing{}, m.st.Missing...)
	s.Entities = len(m.states)
	s.Tracked = len(m.tracked)
	return s
}

// Status devuelve el estado de la conexión.
func (m *Module) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.statusCopy()
}

// ---------- una sesión ----------

// what describe en castellano qué se pierde sin cada comando.
var what = map[string]string{
	"get_config":                    "leer la versión y el nombre de la casa",
	"auth/current_user":             "saber qué usuario es",
	"config/area_registry/list":     "ver las áreas (la navegación por áreas no aparece)",
	"config/floor_registry/list":    "ver los pisos",
	"config/device_registry/list":   "ver los dispositivos (las entidades se agrupan por integración)",
	"config/entity_registry/list":   "ver el registro de entidades (dispositivo, área e integración de cada una)",
	"entity/source":                 "saber de qué integración es cada entidad",
	"config_entries/get":            "ver el estado de las integraciones (cuáles no arrancaron)",
	"manifest/list":                 "ver los nombres de las integraciones",
	"subscribe_events":              "enterarse al momento de los cambios de áreas y dispositivos (se releen al reconectar)",
	"history/history_during_period": "pedir la historia de las entidades que Sentinel no sigue",
}

func missingFrom(cmd string, err error) Missing {
	ms := Missing{Command: cmd, What: what[cmd], Reason: "error", Error: err.Error()}
	var he *haError
	if errors.As(err, &he) {
		ms.Error = he.Message
		switch he.Code {
		case "unauthorized":
			ms.Reason, ms.Admin = "unauthorized", true
		case "unknown_command":
			ms.Reason = "unknown_command"
		}
	}
	return ms
}

func (m *Module) session(ctx context.Context, c *conn) error {
	defer c.close()
	m.mu.Lock()
	m.c = c
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.c == c {
			m.c = nil
		}
		m.mu.Unlock()
	}()

	var missing []Missing
	var miss = func(cmd string, err error) error {
		if c.err() != nil {
			return c.err()
		}
		missing = append(missing, missingFrom(cmd, err))
		return nil
	}

	var location string
	var user *User
	if raw, err := c.call(ctx, map[string]any{"type": "get_config"}); err != nil {
		if e := miss("get_config", err); e != nil {
			return e
		}
	} else {
		var gc struct {
			LocationName string `json:"location_name"`
			Version      string `json:"version"`
		}
		json.Unmarshal(raw, &gc)
		location = gc.LocationName
		if gc.Version != "" {
			c.version = gc.Version
		}
	}
	if raw, err := c.call(ctx, map[string]any{"type": "auth/current_user"}); err != nil {
		if e := miss("auth/current_user", err); e != nil {
			return e
		}
	} else {
		var u User
		if json.Unmarshal(raw, &u) == nil {
			user = &u
		}
	}

	regMissing, err := m.loadRegistries(ctx, c)
	if err != nil {
		return err
	}
	missing = append(missing, regMissing...)

	// Estados: subscribe_entities (comprimido) y, si no se puede, state_changed + get_states.
	mode := "subscribe_entities"
	first := true
	err = c.subscribe(ctx, map[string]any{"type": "subscribe_entities"}, func(raw json.RawMessage) {
		var ev entitiesEvent
		if json.Unmarshal(raw, &ev) != nil {
			return
		}
		m.onEntities(ev, first)
		first = false
	})
	if err != nil {
		if c.err() != nil {
			return c.err()
		}
		mode = "state_changed"
		if err := c.subscribe(ctx, map[string]any{"type": "subscribe_events", "event_type": "state_changed"}, m.onStateChanged); err != nil {
			if c.err() != nil {
				return c.err()
			}
			return fmt.Errorf("Home Assistant no deja seguir los estados: %w", err)
		}
		raw, err := c.call(ctx, map[string]any{"type": "get_states"})
		if err != nil {
			if c.err() != nil {
				return c.err()
			}
			return fmt.Errorf("Home Assistant no deja leer los estados: %w", err)
		}
		var list []fullState
		if err := json.Unmarshal(raw, &list); err != nil {
			return fmt.Errorf("get_states: %w", err)
		}
		m.replaceStates(list)
	}

	// Cambios en los registros: se releen (agrupados) para tener áreas y nombres al día.
	regFail := false
	for _, ev := range []string{"area_registry_updated", "floor_registry_updated", "device_registry_updated", "entity_registry_updated"} {
		err := c.subscribe(ctx, map[string]any{"type": "subscribe_events", "event_type": ev}, func(json.RawMessage) {
			select {
			case m.regKick <- struct{}{}:
			default:
			}
		})
		if err != nil {
			if c.err() != nil {
				return c.err()
			}
			if !regFail {
				regFail = true
				missing = append(missing, missingFrom("subscribe_events", err))
			}
		}
	}

	now := m.now().UnixMilli()
	m.setStatus(func(s *Status) {
		s.State, s.Error, s.RetryAt, s.Since = "connected", "", 0, now
		s.Version, s.Location, s.User, s.Mode = c.version, location, user, mode
		s.Missing = mergeMissing(missing, s.Missing)
		s.Caps = capsFrom(s.Missing)
		s.LastData = now
	})
	m.log("info", "conectado a Home Assistant", "version", c.version, "modo", mode, "faltan", len(missing))

	ping := time.NewTicker(m.pingEvery)
	defer ping.Stop()
	var regTimer <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-c.done:
			return fmt.Errorf("se cortó la conexión con Home Assistant: %w", c.err())
		case <-m.reconnect:
			return errReconnect
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := c.ping(pctx)
			cancel()
			if err != nil {
				return fmt.Errorf("Home Assistant no respondió el ping: %w", err)
			}
		case <-m.regKick:
			if regTimer == nil {
				regTimer = time.After(m.regDebounce)
			}
		case <-regTimer:
			regTimer = nil
			regMissing, err := m.loadRegistries(ctx, c)
			if err != nil {
				return err
			}
			m.setStatus(func(s *Status) {
				keep := []Missing{}
				for _, x := range s.Missing {
					if !registryCmd(x.Command) {
						keep = append(keep, x)
					}
				}
				s.Missing = mergeMissing(regMissing, keep)
				s.Caps = capsFrom(s.Missing)
			})
			m.publishAll()
		}
	}
}

func registryCmd(cmd string) bool {
	switch cmd {
	case "config/area_registry/list", "config/floor_registry/list", "config/device_registry/list",
		"config/entity_registry/list", "entity/source", "config_entries/get", "manifest/list":
		return true
	}
	return false
}

// mergeMissing junta sin repetir comandos; la historia (que se anota al pedirla) se conserva.
func mergeMissing(now, prev []Missing) []Missing {
	out := []Missing{}
	seen := map[string]bool{}
	for _, x := range now {
		if !seen[x.Command] {
			seen[x.Command] = true
			out = append(out, x)
		}
	}
	for _, x := range prev {
		if x.Command == "history/history_during_period" && !seen[x.Command] {
			seen[x.Command] = true
			out = append(out, x)
		}
	}
	return out
}

func capsFrom(missing []Missing) Caps {
	c := Caps{Areas: true, Devices: true, Registry: true, Integrations: true, History: true}
	for _, x := range missing {
		switch x.Command {
		case "config/area_registry/list":
			c.Areas = false
		case "config/device_registry/list":
			c.Devices = false
		case "config/entity_registry/list":
			c.Registry = false
		case "config_entries/get":
			c.Integrations = false
		case "history/history_during_period":
			c.History = false
		}
	}
	return c
}

// loadRegistries lee los registros. Lo que falla por permisos se devuelve como Missing; un
// error de la conexión corta la sesión.
func (m *Module) loadRegistries(ctx context.Context, c *conn) ([]Missing, error) {
	var missing []Missing
	get := func(cmd string, extra map[string]any, into any) bool {
		q := map[string]any{"type": cmd}
		for k, v := range extra {
			q[k] = v
		}
		raw, err := c.call(ctx, q)
		if err == nil {
			err = json.Unmarshal(raw, into)
		}
		if err != nil {
			if c.err() == nil {
				missing = append(missing, missingFrom(cmd, err))
			}
			return false
		}
		return true
	}
	var areas []regArea
	var floors []struct {
		FloorID string `json:"floor_id"`
		Name    string `json:"name"`
	}
	var devices []regDevice
	var ents []regEntity
	var sources map[string]struct {
		Domain string `json:"domain"`
	}
	var entries []configEntry
	get("config/area_registry/list", nil, &areas)
	get("config/floor_registry/list", nil, &floors)
	get("config/device_registry/list", nil, &devices)
	get("config/entity_registry/list", nil, &ents)
	get("entity/source", nil, &sources)
	get("config_entries/get", nil, &entries)
	if err := c.err(); err != nil {
		return nil, err
	}

	// Nombres de las integraciones que se usan.
	domains := map[string]bool{}
	for _, e := range ents {
		domains[e.Platform] = true
	}
	for _, s := range sources {
		domains[s.Domain] = true
	}
	for _, e := range entries {
		domains[e.Domain] = true
	}
	delete(domains, "")
	var mans []manifest
	okM := false
	if len(domains) > 0 {
		list := make([]string, 0, len(domains))
		for d := range domains {
			list = append(list, d)
		}
		sort.Strings(list)
		okM = get("manifest/list", map[string]any{"integrations": list}, &mans)
		if err := c.err(); err != nil {
			return nil, err
		}
	}

	// Lo que no se pudo leer queda vacío: sin permiso no hay dato (y no queda el de otra
	// conexión, por ejemplo si cambió la URL o al usuario le sacaron un permiso).
	m.mu.Lock()
	m.areas = map[string]regArea{}
	for _, a := range areas {
		m.areas[a.AreaID] = a
	}
	m.floors = map[string]string{}
	for _, f := range floors {
		m.floors[f.FloorID] = f.Name
	}
	m.devices = map[string]regDevice{}
	for _, d := range devices {
		m.devices[d.ID] = d
	}
	m.regEntities = map[string]regEntity{}
	for _, e := range ents {
		m.regEntities[e.EntityID] = e
	}
	m.sources = map[string]string{}
	for id, s := range sources {
		m.sources[id] = s.Domain
	}
	m.entries = map[string]configEntry{}
	for _, e := range entries {
		m.entries[e.EntryID] = e
	}
	if okM {
		for _, mf := range mans {
			if mf.Name != "" {
				m.names[mf.Domain] = mf.Name
			}
		}
	}
	m.mu.Unlock()
	return missing, nil
}

// ---------- estados ----------

func (m *Module) onEntities(ev entitiesEvent, first bool) {
	cfg := m.config()
	now := m.now()
	var changed []string
	m.mu.Lock()
	if first {
		// La foto inicial reemplaza todo: lo que se borró mientras estábamos desconectados se va.
		for id := range m.states {
			if _, ok := ev.A[id]; !ok {
				delete(m.states, id)
				changed = append(changed, id)
			}
		}
	}
	for id, s := range ev.A {
		if s.LU == 0 {
			s.LU = s.LC
		}
		if s.A == nil {
			s.A = map[string]any{}
		}
		m.states[id] = s
		changed = append(changed, id)
		m.sampleLocked(&cfg, id, s, now)
	}
	for id, d := range ev.C {
		old, ok := m.states[id]
		if !ok {
			continue
		}
		n := applyDiff(old, d)
		m.states[id] = n
		changed = append(changed, id)
		m.noteChangeLocked(&cfg, id, old, n)
		m.sampleLocked(&cfg, id, n, now)
	}
	for _, id := range ev.R {
		delete(m.states, id)
		changed = append(changed, id)
	}
	m.st.LastData = now.UnixMilli()
	m.mu.Unlock()
	m.queuePublish(changed)
}

func (m *Module) onStateChanged(raw json.RawMessage) {
	var ev stateChangedEvent
	if json.Unmarshal(raw, &ev) != nil || ev.Data.EntityID == "" {
		return
	}
	cfg := m.config()
	now := m.now()
	id := ev.Data.EntityID
	m.mu.Lock()
	if ev.Data.NewState == nil {
		delete(m.states, id)
	} else {
		n := fromFull(ev.Data.NewState)
		if n.A == nil {
			n.A = map[string]any{}
		}
		if old, ok := m.states[id]; ok {
			m.noteChangeLocked(&cfg, id, old, n)
		}
		m.states[id] = n
		m.sampleLocked(&cfg, id, n, now)
	}
	m.st.LastData = now.UnixMilli()
	m.mu.Unlock()
	m.queuePublish([]string{id})
}

func (m *Module) replaceStates(list []fullState) {
	cfg := m.config()
	now := m.now()
	m.mu.Lock()
	m.states = make(map[string]haState, len(list))
	for i := range list {
		s := fromFull(&list[i])
		if s.A == nil {
			s.A = map[string]any{}
		}
		m.states[list[i].EntityID] = s
		m.sampleLocked(&cfg, list[i].EntityID, s, now)
	}
	m.st.LastData = now.UnixMilli()
	m.mu.Unlock()
	m.publishAll()
}

// noteChangeLocked anota en "últimos cambios" los cambios de estado que no son de sensores.
func (m *Module) noteChangeLocked(cfg *config, id string, old, n haState) {
	d := domainOf(id)
	if old.S == n.S || d == "sensor" || d == "number" || d == "input_number" || d == "counter" ||
		cfg.hidden(id, d) || m.regHiddenLocked(id) {
		return
	}
	name := attrStr(n.A, "friendly_name")
	if name == "" {
		name = id
	}
	ts := ms(n.LC)
	if ts == 0 {
		ts = m.now().UnixMilli()
	}
	m.recent = append(m.recent, Change{ID: id, Name: name, State: n.S, From: old.S, TS: ts})
	if len(m.recent) > 30 {
		m.recent = m.recent[len(m.recent)-30:]
	}
}

func (m *Module) regHiddenLocked(id string) bool {
	r, ok := m.regEntities[id]
	return ok && (r.HiddenBy != nil || r.DisabledBy != nil)
}

// sampleLocked le pasa el valor al acumulador de la historia propia si la entidad se sigue.
func (m *Module) sampleLocked(cfg *config, id string, s haState, now time.Time) {
	if domainOf(id) != "sensor" || !cfg.tracks(id, attrStr(s.A, "device_class")) {
		return
	}
	if v, ok := parseNum(s.S); ok {
		m.hist.add(id, v, now)
	}
}

// ---------- publicación ----------

func (m *Module) queuePublish(ids []string) {
	if len(ids) == 0 || m.env.Bus == nil {
		return
	}
	m.pubMu.Lock()
	for _, id := range ids {
		m.pubIDs[id] = true
	}
	if m.pubTimer == nil {
		m.pubTimer = time.AfterFunc(m.pubDelay, m.flushPublish)
	}
	m.pubMu.Unlock()
}

// publishAll avisa que cambió todo (después de releer registros o get_states).
func (m *Module) publishAll() {
	m.mu.RLock()
	ids := make([]string, 0, len(m.states))
	for id := range m.states {
		ids = append(ids, id)
	}
	m.mu.RUnlock()
	m.queuePublish(ids)
}

// StatesDelta es lo que viaja en home.states.
type StatesDelta struct {
	Changed []Entity `json:"changed"`
	Removed []string `json:"removed"`
}

func (m *Module) flushPublish() {
	m.pubMu.Lock()
	ids := m.pubIDs
	m.pubIDs = map[string]bool{}
	m.pubTimer = nil
	m.pubMu.Unlock()
	m.publishTrackers(ids, false)
	bus := m.env.Bus
	wantStates := bus.Subscribers("home.states") > 0
	cfg := m.config()
	d := StatesDelta{Changed: []Entity{}, Removed: []string{}}
	type one struct {
		topic string
		e     Entity
	}
	var singles []one
	m.mu.RLock()
	for id := range ids {
		s, ok := m.states[id]
		if !ok {
			if wantStates {
				d.Removed = append(d.Removed, id)
			}
			continue
		}
		topic := "home.entity." + id
		if bus.Subscribers(topic) > 0 {
			singles = append(singles, one{topic, m.entityLocked(&cfg, id, s, true)})
		}
		if wantStates {
			e := m.entityLocked(&cfg, id, s, false)
			if e.Hidden {
				d.Removed = append(d.Removed, id)
			} else {
				d.Changed = append(d.Changed, e)
			}
		}
	}
	m.mu.RUnlock()
	for _, s := range singles {
		bus.Publish(s.topic, s.e)
	}
	if wantStates && (len(d.Changed) > 0 || len(d.Removed) > 0) {
		sort.Slice(d.Changed, func(i, j int) bool { return d.Changed[i].ID < d.Changed[j].ID })
		sort.Strings(d.Removed)
		bus.Publish("home.states", d)
	}
}
