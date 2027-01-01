// Package hosts es el lado receptor de los equipos: el server mismo (su agente corre en
// proceso y entra por Accept) y los agentes de los demás equipos (POST /api/hosts/push con su
// token). Guarda el resumen por minuto y por hora, publica en vivo y pide el detalle caro
// (núcleos, procesos, discos...) solo mientras alguien lo mira: una pestaña o Home Assistant
// (ha.go: endpoint chato para sensores REST y el package de HA que los arma).
//
// Topics: hosts.live.<id> (resumen en cada push), hosts.detail.<id> (lo caro), hosts.removed
// ({id}, al dar de baja un equipo) y hosts.agent_update (pedidos de actualización de los
// agentes desde la UI, update.go). El detalle se le pide al agente solo si alguien está
// suscripto a hosts.detail.<id>: la lista de equipos, el módulo de energía y las alertas
// escuchan hosts.live. y no hacen medir caro a nadie. Al arrancar se publica una vez el
// resumen de los equipos conocidos que todavía no mandaron datos.
package hosts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

// LocalID es el id del server mismo.
const LocalID = "server"

type Module struct {
	env core.Env

	mu     sync.Mutex
	hosts  map[string]*host
	tokens map[string]string // sha256 del token -> id del agente
	names  map[string]string // id del agente -> nombre que le dieron al crearlo
	kinds  map[string]string // id del agente -> agent | device
	powerW map[string]float64
	// haUntil: hasta cuándo un equipo cuenta como mirado por Home Assistant (ver ha.go).
	haUntil map[string]time.Time
	now     func() time.Time
	err     error // de la migración, se devuelve en Start

	// Actualización de los agentes desde la UI (update.go).
	updates    map[string]*AgentUpdate
	ghLatest   string    // último release de GitHub (X.Y.Z), si se consultó
	ghChecked  time.Time // última consulta a GitHub
	ghBusy     bool
	releaseURL string

	// Placas (devices.go, builder.go, install.go).
	deviceMoved chan struct{} // cambió hosts.device_listen
	builds      map[string]*Build
	installs    map[string]*Install
	ctx         context.Context // el de Start: corta la compilación en curso al apagar
}

type host struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Hostname string           `json:"hostname"`
	OS       string           `json:"os"`
	Arch     string           `json:"arch"`
	Version  string           `json:"version"`
	Kind     string           `json:"kind"` // server | agent | device
	LastSeen int64            `json:"last_seen"`
	Interval int              `json:"interval"`
	Metrics  core.HostMetrics `json:"metrics"`
	// Addr es la IP desde la que llegó el último push de un agente remoto (la usa el módulo
	// net para reconocer el equipo en la red). Vacía para el server.
	Addr string `json:"addr,omitempty"`
	// SelfUpdate: el agente se puede actualizar desde la UI (lo informa en cada push). nil si
	// todavía no mandó nada desde que arrancó el server o si es un agente viejo.
	SelfUpdate *bool `json:"self_update"`
	// Device: lo propio de una placa (nil en los demás, y hasta que manda algo).
	Device *core.DeviceInfo `json:"device,omitempty"`

	detail   *core.HostDetail
	detailTS int64
	acc      acc
	online   bool
	boot     int64 // hora de arranque estabilizada, para HA (ver bootOf)
}

func New(env core.Env) core.Module {
	m := &Module{env: env, hosts: map[string]*host{}, tokens: map[string]string{}, names: map[string]string{},
		powerW: map[string]float64{}, haUntil: map[string]time.Time{}, now: time.Now,
		updates: map[string]*AgentUpdate{}, releaseURL: releaseURL,
		kinds: map[string]string{}, builds: map[string]*Build{}, installs: map[string]*Install{}, deviceMoved: make(chan struct{}, 1), ctx: context.Background()}
	if env.Settings != nil && env.Settings.OnChange != nil {
		env.Settings.OnChange("hosts.device_listen", func(string) {
			select {
			case m.deviceMoved <- struct{}{}:
			default:
			}
		})
	}
	if m.err = m.init(); m.err != nil {
		env.Log.Log("error", "hosts", "no se pudo preparar la base", "err", m.err)
	}
	return m
}

func (m *Module) Name() string { return "hosts" }

var migrations = []string{
	`CREATE TABLE hosts_agents (id TEXT PRIMARY KEY, name TEXT NOT NULL, token_hash TEXT NOT NULL UNIQUE, created INTEGER NOT NULL);
	CREATE TABLE hosts_known (id TEXT PRIMARY KEY, hostname TEXT, os TEXT, arch TEXT, version TEXT, last_seen INTEGER);
	CREATE TABLE hosts_minute (host TEXT NOT NULL, ts INTEGER NOT NULL, n INTEGER NOT NULL` + colDefs() + `, PRIMARY KEY(host, ts)) WITHOUT ROWID;
	CREATE TABLE hosts_hour (host TEXT NOT NULL, ts INTEGER NOT NULL, n INTEGER NOT NULL` + colDefs() + `, PRIMARY KEY(host, ts)) WITHOUT ROWID;
	CREATE INDEX hosts_minute_ts ON hosts_minute(ts);`,
	// Un renglón por agente: el último pedido de actualización (update.go).
	`CREATE TABLE hosts_updates (id TEXT PRIMARY KEY, version TEXT NOT NULL, state TEXT NOT NULL,
		error TEXT NOT NULL DEFAULT '', requested INTEGER NOT NULL, finished INTEGER NOT NULL DEFAULT 0);`,
	// Placas: su firmware (firmware.go) y el repo del que se compila (builder.go).
	`ALTER TABLE hosts_agents ADD COLUMN kind TEXT NOT NULL DEFAULT 'agent';
	ALTER TABLE hosts_updates ADD COLUMN firmware TEXT NOT NULL DEFAULT '';
	CREATE TABLE hosts_firmware (host TEXT NOT NULL, id TEXT NOT NULL, version TEXT NOT NULL, source TEXT NOT NULL,
		size INTEGER NOT NULL, md5 TEXT NOT NULL, created INTEGER NOT NULL, PRIMARY KEY(host, id));
	CREATE TABLE hosts_repos (host TEXT PRIMARY KEY, url TEXT NOT NULL, branch TEXT NOT NULL, dir TEXT NOT NULL, env TEXT NOT NULL);`,
}

func ptr(f float64) *float64 { return &f }

func (m *Module) Settings() []core.Section {
	return []core.Section{{
		ID: "hosts", Title: "Hosts",
		Help: "El server se mide a sí mismo; los demás hosts mandan sus datos con `sentinel agent`.",
		Fields: []core.Field{
			{
				Key: "hosts.interval", Label: "Intervalo de los agentes", Type: "duration", Unit: "s",
				Help: "Cada cuánto manda sus datos cada host (el server también). Se lo dice el server " +
					"al agente en cada respuesta, así que el cambio vale desde el próximo envío. Más corto " +
					"es más al día pero más trabajo para los hosts; un host pasa a offline " +
					"después de 3 intervalos sin noticias. Mientras alguien mira el detalle de un host, " +
					"ese host manda cada 3 s (o menos, si este valor es menor).",
				Default: 10, Min: ptr(2), Max: ptr(300),
			},
			{
				Key: "hosts.temp_warn", Label: "Temp alta", Type: "number", Unit: "°C",
				Help: "Desde cuántos grados una temperatura se marca como alta en el detalle de un host: " +
					"la línea de referencia del gráfico de temperatura y la marca \"Alta\" en Sensores. " +
					"Vale para CPU, GPU y los demás sensores de temperatura que informa cada host. " +
					"También es el umbral de la alerta de temperatura (Alertas). En el detalle se ve al " +
					"abrir de nuevo el host; la alerta lo toma en la próxima evaluación.",
				Default: 80, Min: ptr(40), Max: ptr(120),
			},
			{
				Key: "hosts.minute_days", Label: "Días de detalle por minuto", Type: "number", Unit: "días",
				Help: "Cuántos días se guardan las métricas por minuto de cada host; después quedan solo " +
					"los promedios por hora, que se guardan siempre. Bajarlo borra minutos viejos en la " +
					"próxima limpieza (una vez por hora).",
				Default: 7, Min: ptr(1), Max: ptr(90),
			},
			{
				Key: "hosts.logs", Label: "Pedir logs a los agentes", Type: "bool",
				Help: "Si está activo, cada host (el server también) lee sus logs de journald y de los " +
					"containers de Docker y los manda junto con las métricas para la sección Logs. " +
					"Apagado, los agentes dejan de leerlos desde el próximo envío y no se guarda nada " +
					"nuevo. Qué se guarda y por cuánto tiempo se elige en Settings → Logs. En Windows " +
					"todavía no se leen.",
				Default: true,
			},
			{
				Key: "hosts.ha_hold", Label: "Detalle para Home Assistant", Type: "duration", Unit: "s",
				Help: "Cuánto tiempo después de que Home Assistant lee un host (GET /api/hosts/<id>/ha, " +
					"los sensores del package de Settings → Hosts) se le sigue pidiendo el detalle: " +
					"discos por montaje, interfaces y sensores. Mientras tanto el host lo manda cada 25 s, " +
					"no en cada envío. Conviene el doble del scan_interval de HA: si es más corto que el " +
					"tiempo entre lecturas, HA recibe esos datos vacíos. El cambio vale desde la próxima lectura.",
				Default: 120, Min: ptr(30), Max: ptr(3600),
			},
			{
				Key: "hosts.agent_latest_github", Label: "Última versión desde GitHub", Type: "bool",
				Help: "Qué versión instala el botón Update de un agente atrasado. Un agente está " +
					"atrasado si es más viejo que la última versión que cambió algo del agente (la que " +
					"pide este server); las versiones que solo tocan la web no cuentan. Apagado, el " +
					"Update instala la versión de este server (se publican juntos). Prendido, se " +
					"consulta además el último release de GitHub, como mucho cada 6 h, y vale el más " +
					"nuevo de los dos; si no hay red o GitHub no responde, queda la del server. El " +
					"cambio vale desde la próxima consulta (en menos de un minuto).",
				Default: false,
			},
			{
				Key: "hosts.device_listen", Label: "Dirección para las placas", Type: "text",
				Help: "Dónde escucha Sentinel a las placas (ESP32 con sentinel-esp), que no pueden " +
					"entrar a Tailscale: la IP del server en la red de tu casa y un puerto libre, por " +
					"ejemplo 192.0.2.10:8790. Ahí solo se reciben sus datos y se les manda el firmware, " +
					"siempre con token; la interfaz no se ve. Los datos viajan sin cifrar por tu red. " +
					"Vacío, no se escucha. Si la cambiás, las placas que ya tenés siguen usando la " +
					"anterior hasta que las flashees con la nueva.",
				Default: "",
			},
			{
				Key: "hosts.device_interval", Label: "Intervalo de las placas", Type: "duration", Unit: "s",
				Help: "Cada cuánto manda sus datos y sus logs cada placa, y pregunta si hay firmware " +
					"nuevo. Una placa pasa a offline después de 3 intervalos sin noticias. Mientras " +
					"alguien mira su detalle o hay un firmware para instalar, manda cada 5 s. El cambio " +
					"vale desde el próximo envío.",
				Default: 30, Min: ptr(5), Max: ptr(3600),
			},
		},
	}}
}

func (m *Module) Start(ctx context.Context) error {
	if m.err != nil {
		return m.err
	}
	m.env.Prune.Register("hosts", 0.05, func() int64 { return store.PrefixSize(ctx, m.env.DB, "hosts_") }, m.prune)
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
	go m.serveDevices(ctx)
	ch, unsub := m.env.Bus.Subscribe("power.live")
	defer unsub()
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	clean := time.NewTicker(time.Hour)
	defer clean.Stop()
	m.cleanup(ctx)
	m.refreshLatest(ctx)
	m.publishKnown()
	for {
		select {
		case <-ctx.Done():
			m.flushAll(true)
			return nil
		case e := <-ch:
			m.takePower(e)
		case <-tick.C:
			m.flushAll(false)
			m.checkOnline()
			m.expireUpdates()
			m.refreshLatest(ctx)
		case <-clean.C:
			m.cleanup(ctx)
		}
	}
}

// init migra y carga agentes y equipos conocidos.
func (m *Module) init() error {
	if err := store.Migrate(m.env.DB, "hosts", migrations); err != nil {
		return err
	}
	rows, err := m.env.DB.Query(`SELECT id, name, token_hash, kind FROM hosts_agents`)
	if err != nil {
		return err
	}
	defer rows.Close()
	m.mu.Lock()
	defer m.mu.Unlock()
	for rows.Next() {
		var id, name, hash, kind string
		if err := rows.Scan(&id, &name, &hash, &kind); err != nil {
			return err
		}
		m.tokens[hash], m.names[id], m.kinds[id] = id, name, kind
	}
	known, err := m.env.DB.Query(`SELECT id, hostname, os, arch, version, last_seen FROM hosts_known`)
	if err != nil {
		return err
	}
	defer known.Close()
	for known.Next() {
		h := &host{}
		var hn, os, arch, ver *string
		if err := known.Scan(&h.ID, &hn, &os, &arch, &ver, &h.LastSeen); err != nil {
			return err
		}
		h.Hostname, h.OS, h.Arch, h.Version = deref(hn), deref(os), deref(arch), deref(ver)
		if _, ok := m.hosts[h.ID]; !ok {
			m.hosts[h.ID] = h
		}
	}
	if err := known.Err(); err != nil {
		return err
	}
	return m.loadUpdates()
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (m *Module) interval() int {
	return max(store.Int(m.env.Settings, "hosts.interval", 10), 1)
}

// TopicLive y TopicDetail son los topics de un equipo.
func TopicLive(id string) string   { return "hosts.live." + id }
func TopicDetail(id string) string { return "hosts.detail." + id }

// wantDetail: alguien mira este equipo en particular (ver el comentario del paquete).
// watchInterval: intervalo de un equipo mientras alguien mira su detalle.
const watchInterval = 3

func (m *Module) wantDetail(id string) bool {
	return m.env.Bus.Subscribers(TopicDetail(id)) > 0
}

// Accept recibe un push, venga del agente local (en proceso, id "server") o de un agente
// remoto ya autenticado.
func (m *Module) Accept(p core.AgentPayload) core.AgentResponse { return m.acceptFrom(p, "") }

// acceptFrom es Accept con la IP de origen del push (vacía si no se sabe).
func (m *Module) acceptFrom(p core.AgentPayload, addr string) core.AgentResponse {
	return m.accept(p, addr, nil)
}

// accept es el camino común de los agentes y las placas; dev es el envío original si es una
// placa. Para una placa, Update es el id del firmware a instalar.
func (m *Module) accept(p core.AgentPayload, addr string, dev *core.DevicePush) core.AgentResponse {
	if p.ID == "" {
		p.ID = LocalID
	}
	now := m.now()
	iv := m.interval()
	if dev != nil {
		iv = m.deviceInterval()
	}
	m.mu.Lock()
	h := m.hosts[p.ID]
	isNew := h == nil
	if isNew {
		h = &host{ID: p.ID}
		m.hosts[p.ID] = h
	}
	changed := isNew || h.Hostname != p.Hostname || h.Version != p.Version
	h.Hostname, h.OS, h.Arch, h.Version = p.Hostname, p.OS, p.Arch, p.Version
	h.LastSeen, h.Interval, h.Metrics, h.online = now.Unix(), iv, p.Metrics, true
	if addr != "" {
		h.Addr = addr
	}
	if p.Detail != nil {
		h.detail, h.detailTS = p.Detail, now.Unix()
	}
	h.SelfUpdate = nil
	if p.SelfUpdate != nil {
		v := *p.SelfUpdate
		h.SelfUpdate = &v
	}
	var updateTo string
	var updCh *updChange
	if dev != nil {
		h.Device = deviceInfo(dev)
		updateTo, updCh = m.stepDeviceLocked(p.ID, dev, now)
	} else {
		updateTo, updCh = m.stepUpdateLocked(p.ID, &p, now)
	}
	done, ok := h.acc.add(now.Unix(), p.Metrics, dev != nil)
	sum := m.summaryLocked(h, now)
	m.mu.Unlock()

	if updCh != nil {
		m.announce(*updCh, "")
	}

	if ok {
		m.flush(p.ID, done)
	}
	if changed || ok {
		m.saveKnown(sum)
	}
	m.env.Bus.Publish(TopicLive(p.ID), sum)
	if p.Detail != nil {
		m.env.Bus.Publish(TopicDetail(p.ID), p.Detail)
	}
	if len(p.Logs) > 0 && m.env.Ingest != nil {
		for i := range p.Logs {
			if p.Logs[i].Host == "" {
				p.Logs[i].Host = p.ID
			}
		}
		m.env.Ingest(p.Logs)
	}
	detail := m.wantDetail(p.ID)
	if detail {
		// Alguien mira el equipo: se actualiza más seguido mientras dure.
		iv = min(iv, watchInterval)
	} else {
		// Home Assistant lo leyó hace poco: el detalle cada tanto, sin apurar al agente.
		detail = m.haWants(p.ID)
	}
	resp := core.AgentResponse{
		Interval: iv,
		Detail:   detail,
		Logs:     store.Bool(m.env.Settings, "hosts.logs", true),
		Update:   updateTo,
	}
	// Seguridad: el módulo security decide cuándo pedir los hechos y los recibe (el server
	// mismo los junta en proceso, sin pasar por acá).
	if sec := core.Hooks.AgentSecurity; sec != nil && p.ID != LocalID && dev == nil {
		resp.Security = sec(p.ID, p.Security)
	}
	return resp
}

// Summary es lo que va en GET /api/hosts y en el topic hosts.live.<id>.
type Summary struct {
	host
	Online bool     `json:"online"`
	CPU    float64  `json:"cpu"`
	RAM    float64  `json:"ram"` // % usado
	Temp   *float64 `json:"temp"`
	PowerW *float64 `json:"power_w"` // lo que mide su enchufe, si tiene uno asociado
	// Latest: la versión que instala el botón Update (solo en los agentes; ver update.go).
	Latest string `json:"latest,omitempty"`
	// Required: la versión de agente que pide este server (core.AgentVersion): desde esa, el
	// agente está al día aunque Latest sea más nueva.
	Required string `json:"required,omitempty"`
	// Update: el último pedido de actualización del agente, si hubo.
	Update *AgentUpdate `json:"update,omitempty"`
}

func (m *Module) summaryLocked(h *host, now time.Time) Summary {
	s := Summary{host: *h, CPU: h.Metrics.CPU, Temp: h.Metrics.TempC}
	s.host.detail = nil
	s.Name = h.Hostname
	if n := m.names[h.ID]; n != "" {
		s.Name = n
	}
	if s.Name == "" {
		s.Name = h.ID
	}
	s.Kind = kindAgent
	if h.ID == LocalID {
		s.Kind = "server"
	} else if m.kinds[h.ID] == kindDevice {
		s.Kind = kindDevice
	}
	iv := h.Interval
	if iv == 0 {
		iv = m.interval()
		if s.Kind == kindDevice {
			iv = m.deviceInterval()
		}
	}
	s.Interval = iv
	s.Online = h.LastSeen > 0 && now.Unix()-h.LastSeen <= int64(3*iv)
	if h.Metrics.RAMTotal > 0 {
		s.RAM = float64(h.Metrics.RAMUsed) / float64(h.Metrics.RAMTotal) * 100
	}
	if w, ok := m.powerW[h.ID]; ok {
		s.PowerW = &w
	}
	if s.Kind == kindAgent {
		s.Latest = m.latestLocked()
		s.Required = core.TrimV(core.AgentVersion)
	}
	if s.Kind != "server" {
		if u := m.updates[h.ID]; u != nil {
			c := *u
			s.Update = &c
		}
	}
	return s
}

func (m *Module) saveKnown(s Summary) {
	_, err := m.env.DB.Exec(`INSERT INTO hosts_known(id, hostname, os, arch, version, last_seen) VALUES(?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET hostname=excluded.hostname, os=excluded.os, arch=excluded.arch,
		version=excluded.version, last_seen=excluded.last_seen`, s.ID, s.Hostname, s.OS, s.Arch, s.Version, s.LastSeen)
	if err != nil {
		m.env.Log.Log("warn", "hosts", "no se pudo guardar el equipo", "id", s.ID, "err", err)
	}
}

// publishKnown publica una vez, al arrancar, el resumen de los equipos conocidos que todavía no
// mandaron nada: así quien escucha hosts.live. (por ejemplo las alertas) se entera de los que
// están apagados desde antes de que arrancara Sentinel.
func (m *Module) publishKnown() {
	now := m.now()
	var out []Summary
	m.mu.Lock()
	for _, h := range m.hosts {
		if !h.online {
			out = append(out, m.summaryLocked(h, now))
		}
	}
	m.mu.Unlock()
	for _, s := range out {
		m.env.Bus.Publish(TopicLive(s.ID), s)
	}
}

// checkOnline publica el cambio cuando un equipo deja de mandar datos.
func (m *Module) checkOnline() {
	now := m.now()
	var gone []Summary
	m.mu.Lock()
	for _, h := range m.hosts {
		s := m.summaryLocked(h, now)
		if h.online && !s.Online {
			h.online = false
			gone = append(gone, s)
		}
	}
	m.mu.Unlock()
	for _, s := range gone {
		m.env.Log.Log("warn", "hosts", "equipo sin noticias", "id", s.ID)
		m.env.Bus.Publish(TopicLive(s.ID), s)
	}
}

func (m *Module) takePower(e core.Event) {
	raw, err := json.Marshal(e.Data)
	if err != nil {
		return
	}
	var v struct {
		Devices []struct {
			HostID string  `json:"host_id"`
			W      float64 `json:"w"`
			State  string  `json:"state"`
		} `json:"devices"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.powerW)
	for _, d := range v.Devices {
		if d.HostID != "" && (d.State == "ok" || d.State == "off") {
			m.powerW[d.HostID] += d.W
		}
	}
}

func (m *Module) list() []Summary {
	now := m.now()
	m.mu.Lock()
	out := make([]Summary, 0, len(m.hosts))
	for _, h := range m.hosts {
		out = append(out, m.summaryLocked(h, now))
	}
	m.mu.Unlock()
	slices.SortFunc(out, func(a, b Summary) int {
		if (a.ID == LocalID) != (b.ID == LocalID) {
			if a.ID == LocalID {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// ---------- agentes ----------

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

type agentInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"` // agent | device
	Created  int64  `json:"created"`
	LastSeen int64  `json:"last_seen"`
	Token    string `json:"token,omitempty"` // solo en la respuesta de alta
	// DeviceURL: a dónde manda sus datos la placa; solo en la respuesta de alta.
	DeviceURL string `json:"device_url,omitempty"`
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func (m *Module) createAgent(id, name, kind string) (agentInfo, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	name = strings.TrimSpace(name)
	if !idRe.MatchString(id) {
		return agentInfo{}, errors.New("id inválido: minúsculas, números, - y _, hasta 32")
	}
	if id == LocalID {
		return agentInfo{}, errors.New(`"server" es el id del server mismo`)
	}
	if name == "" {
		name = id
	}
	var url string
	switch kind {
	case "", kindAgent:
		kind = kindAgent
	case kindDevice:
		var err error
		if url, err = m.deviceURL(); err != nil {
			return agentInfo{}, err
		}
	default:
		return agentInfo{}, errors.New("tipo de host inválido")
	}
	b := make([]byte, 32)
	rand.Read(b)
	token := "snt_" + hex.EncodeToString(b)
	now := m.now().Unix()
	_, err := m.env.DB.Exec(`INSERT INTO hosts_agents(id, name, token_hash, created, kind) VALUES(?,?,?,?,?)`, id, name, hashToken(token), now, kind)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return agentInfo{}, fmt.Errorf("ya existe un host con id %q", id)
		}
		return agentInfo{}, err
	}
	m.mu.Lock()
	m.tokens[hashToken(token)], m.names[id], m.kinds[id] = id, name, kind
	m.mu.Unlock()
	m.env.Log.Log("info", "hosts", "agente dado de alta", "id", id, "kind", kind)
	return agentInfo{ID: id, Name: name, Kind: kind, Created: now, Token: token, DeviceURL: url}, nil
}

func (m *Module) deleteAgent(id string) (bool, error) {
	res, err := m.env.DB.Exec(`DELETE FROM hosts_agents WHERE id=?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	m.env.DB.Exec(`DELETE FROM hosts_known WHERE id=?`, id)
	m.env.DB.Exec(`DELETE FROM hosts_updates WHERE id=?`, id)
	m.env.DB.Exec(`DELETE FROM hosts_firmware WHERE host=?`, id)
	m.env.DB.Exec(`DELETE FROM hosts_repos WHERE host=?`, id)
	if n > 0 && idRe.MatchString(id) {
		os.RemoveAll(filepath.Join(m.env.DataDir, "firmware", id))
	}
	m.mu.Lock()
	for h, a := range m.tokens {
		if a == id {
			delete(m.tokens, h)
		}
	}
	delete(m.names, id)
	delete(m.kinds, id)
	delete(m.builds, id)
	delete(m.installs, id)
	delete(m.hosts, id)
	delete(m.haUntil, id)
	delete(m.updates, id)
	m.mu.Unlock()
	if n > 0 {
		m.env.Log.Log("info", "hosts", "agente dado de baja", "id", id)
	}
	// Quien guarda el último resumen (las alertas) se entera de que el equipo ya no existe.
	m.env.Bus.Forget(TopicLive(id))
	m.env.Bus.Publish("hosts.removed", map[string]string{"id": id})
	return n > 0, nil
}

func (m *Module) agents() ([]agentInfo, error) {
	rows, err := m.env.DB.Query(`SELECT id, name, kind, created FROM hosts_agents ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []agentInfo{}
	m.mu.Lock()
	defer m.mu.Unlock()
	for rows.Next() {
		var a agentInfo
		if err := rows.Scan(&a.ID, &a.Name, &a.Kind, &a.Created); err != nil {
			return nil, err
		}
		if h := m.hosts[a.ID]; h != nil {
			a.LastSeen = h.LastSeen
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// tokenFor es el equipo del token, si es de ese tipo: el de una placa no sirve como agente ni
// al revés.
func (m *Module) tokenFor(token, kind string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.tokens[hashToken(token)]
	return id, ok && m.kinds[id] == kind
}

func (m *Module) isDevice(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.kinds[id] == kindDevice
}
