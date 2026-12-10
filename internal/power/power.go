// Package power mide la energía: lee los enchufes Tuya con medidor por la red local, guarda
// potencia y energía por minuto y por hora para cada enchufe, publica power.live y calcula el
// costo con core.Hooks.PriceKWh (lo provee billing). Si un enchufe está asociado a un equipo
// (host_id), toma de ese equipo la potencia de CPU y GPU (topic hosts.live.<id>) para el desglose.
//
// Los enchufes se configuran desde la UI (/api/power/plugs) y se guardan en el setting
// power.plugs; la local_key de cada uno es el secreto power.plug.<id>.local_key.
package power

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

// Plug es un enchufe configurado.
type Plug struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	DeviceID string `json:"device_id"`
	IP       string `json:"ip"`
	Version  string `json:"version"` // 3.4 | 3.5
	HostID   string `json:"host_id,omitempty"`
}

func keySecret(id string) string { return "power.plug." + id + ".local_key" }

type Module struct {
	env core.Env
	err error
	now func() time.Time

	mu       sync.Mutex
	plugs    []Plug // la config con la que corren los lectores
	state    map[string]*plugState
	hostPow  map[string]hostPower
	lastKeys map[string]string
	restart  chan struct{}
}

// plugState es lo último que se sabe de un enchufe y su minuto en curso.
type plugState struct {
	state string // ok | off | no_response | unconfigured
	w     float64
	cpuW  *float64
	gpuW  *float64
	at    time.Time
	acc   acc
}

type hostPower struct {
	cpuW, gpuW *float64
	at         time.Time
}

func New(env core.Env) core.Module {
	m := &Module{env: env, now: time.Now, state: map[string]*plugState{}, hostPow: map[string]hostPower{},
		restart: make(chan struct{}, 1)}
	if m.err = store.Migrate(env.DB, "power", migrations); m.err != nil {
		env.Log.Log("error", "power", "no se pudo preparar la base", "err", m.err)
	}
	core.Hooks.EnergyKWh = m.energyKWh
	core.Hooks.HostPower = m.hostPower
	return m
}

func (m *Module) Name() string { return "power" }

func ptr(f float64) *float64 { return &f }

func (m *Module) Settings() []core.Section {
	return []core.Section{{
		ID: "power", Title: "Energía",
		Help: "Enchufes Tuya con medidor, leídos por la red local. Los enchufes se agregan más abajo, en Enchufes.",
		Fields: []core.Field{
			{
				Key: "power.interval", Label: "Intervalo de lectura", Type: "duration", Unit: "s",
				Help: "Cada cuánto se le pide la potencia a cada enchufe. Más corto mide mejor los picos " +
					"pero hace más tráfico en la red; la energía se integra igual con cualquier intervalo. " +
					"El cambio vale al instante.",
				Default: 5, Min: ptr(1), Max: ptr(60),
			},
			{
				Key: "power.minute_days", Label: "Días de detalle por minuto", Type: "number", Unit: "días",
				Help: "Cuántos días se guarda la potencia minuto a minuto; después quedan los totales por " +
					"hora, que se guardan siempre. Bajarlo borra minutos viejos en la próxima limpieza " +
					"(una vez por hora).",
				Default: 30, Min: ptr(1), Max: ptr(365),
			},
			{
				Key: "power.off_below_w", Label: "Apagado por debajo de", Type: "number", Unit: "W",
				Help: "Si el enchufe mide menos que esto, el equipo se cuenta como apagado y no se registra " +
					"consumo (un cargador o una fuente en reposo consumen algo aunque el equipo esté " +
					"apagado). Vale desde la próxima lectura.",
				Default: 1, Min: ptr(0), Max: ptr(100),
			},
			{
				Key: "power.scan", Label: "Buscar enchufes que cambiaron de IP", Type: "bool",
				Help: "Si un enchufe no responde en su IP, se lo busca en la misma red (de .1 a .254, como " +
					"mucho cada 2 minutos) y, si aparece, se guarda la IP nueva. La clave local hace de " +
					"prueba: solo el enchufe correcto responde. Reservar la IP en el router evita la búsqueda.",
				Default: true,
			},
		},
	}}
}

func (m *Module) loadPlugs() []Plug {
	raw, ok := m.env.Settings.Get("power.plugs")
	var plugs []Plug
	if ok {
		json.Unmarshal(raw, &plugs)
	}
	return plugs
}

func (m *Module) savePlugs(plugs []Plug) error {
	if plugs == nil {
		plugs = []Plug{}
	}
	return store.Put(m.env.Settings, "power.plugs", plugs)
}

func (m *Module) Start(ctx context.Context) error {
	if m.err != nil {
		return m.err
	}
	m.env.Prune.Register("power", 0.05, func() int64 { return store.PrefixSize(ctx, m.env.DB, "power_") }, m.prune)
	kick := func(string) {
		select {
		case m.restart <- struct{}{}:
		default:
		}
	}
	m.env.Settings.OnChange("power.", kick)

	hosts, unsub := m.env.Bus.Subscribe("hosts.live.")
	defer unsub()
	clean := time.NewTicker(time.Hour)
	defer clean.Stop()
	m.cleanup(ctx)

	var stop context.CancelFunc = func() {}
	started := false
	var runningIv time.Duration
	var runningScan bool
	start := func() {
		plugs, iv, scan := m.loadPlugs(), m.interval(), store.Bool(m.env.Settings, "power.scan", true)
		keys := map[string]string{}
		for _, p := range plugs {
			keys[p.ID], _ = m.env.Settings.Secret(keySecret(p.ID))
		}
		m.mu.Lock()
		// m.plugs ya tiene la IP que encontró la búsqueda: guardarla no reinicia los lectores.
		same := started && reflect.DeepEqual(plugs, m.plugs) && reflect.DeepEqual(keys, m.lastKeys) &&
			iv == runningIv && scan == runningScan
		if !same {
			m.plugs, m.lastKeys = plugs, keys
			for id := range m.state {
				if !slices.ContainsFunc(plugs, func(p Plug) bool { return p.ID == id }) {
					delete(m.state, id)
				}
			}
		}
		m.mu.Unlock()
		if same {
			return
		}
		stop()
		var c context.Context
		c, stop = context.WithCancel(ctx)
		started, runningIv, runningScan = true, iv, scan
		for _, p := range plugs {
			go m.runPlug(c, p, keys[p.ID], iv, scan)
		}
		go m.publishLoop(c, iv)
	}
	start()
	for {
		select {
		case <-ctx.Done():
			stop()
			m.flushAll()
			return nil
		case <-m.restart:
			start()
		case e := <-hosts:
			m.takeHost(e)
		case <-clean.C:
			m.cleanup(ctx)
		}
	}
}

func (m *Module) interval() time.Duration {
	return max(store.Duration(m.env.Settings, "power.interval", 5*time.Second), time.Second)
}

// runPlug lee un enchufe cada intervalo hasta que cambie la config.
func (m *Module) runPlug(ctx context.Context, p Plug, key string, iv time.Duration, scan bool) {
	if p.DeviceID == "" || len(key) != 16 || net.ParseIP(p.IP) == nil {
		m.setState(p.ID, "unconfigured", 0)
		return
	}
	tp := newTuyaPlug(p.DeviceID, key, p.IP, p.Version)
	tp.scan = scan
	tp.logf = func(msg string, kv ...any) {
		m.env.Log.Log("info", "power", msg, append([]any{"plug", p.ID}, kv...)...)
	}
	tp.onIP = func(ip string) { m.updateIP(p.ID, ip) }
	defer tp.close()
	t := time.NewTicker(iv)
	defer t.Stop()
	prev := m.now()
	for {
		w, ok := tp.watts()
		now := m.now()
		dt := now.Sub(prev).Seconds()
		prev = now
		m.record(p, w, ok, now, dt, iv)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// updateIP guarda la IP nueva de un enchufe que se encontró buscando en la red. Como el lector
// ya está conectado ahí, la config que corre se actualiza también y no se reinicia nada.
func (m *Module) updateIP(id, ip string) {
	m.mu.Lock()
	for i := range m.plugs {
		if m.plugs[i].ID == id {
			m.plugs[i].IP = ip
		}
	}
	m.mu.Unlock()
	plugs := m.loadPlugs()
	for i := range plugs {
		if plugs[i].ID == id {
			plugs[i].IP = ip
		}
	}
	if err := m.savePlugs(plugs); err != nil {
		m.env.Log.Log("warn", "power", "no se pudo guardar la IP nueva", "plug", id, "err", err)
	}
}

func (m *Module) st(id string) *plugState {
	ps := m.state[id]
	if ps == nil {
		ps = &plugState{state: "no_response"}
		m.state[id] = ps
	}
	return ps
}

func (m *Module) setState(id, state string, w float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ps := m.st(id)
	ps.state, ps.w, ps.cpuW, ps.gpuW, ps.at = state, w, nil, nil, m.now()
}

// record anota una lectura. Solo se registra consumo con lectura y por encima del umbral de
// apagado; una pausa larga (suspensión, enchufe sin responder) no se integra.
func (m *Module) record(p Plug, w float64, ok bool, now time.Time, dt float64, iv time.Duration) {
	offBelow := store.Float(m.env.Settings, "power.off_below_w", 1)
	m.mu.Lock()
	ps := m.st(p.ID)
	ps.at, ps.w, ps.cpuW, ps.gpuW = now, w, nil, nil
	switch {
	case !ok:
		ps.state, ps.w = "no_response", 0
	case w < offBelow:
		ps.state = "off"
	default:
		ps.state = "ok"
	}
	if p.HostID != "" && ps.state == "ok" {
		if hp, found := m.hostPow[p.HostID]; found && now.Sub(hp.at) < 2*time.Minute {
			ps.cpuW, ps.gpuW = hp.cpuW, hp.gpuW
		}
	}
	var done acc
	flush := false
	if ps.state == "ok" && dt > 0 && dt < 3*iv.Seconds() {
		done, flush = ps.acc.add(now.Unix(), w, ps.cpuW, ps.gpuW, dt)
	}
	m.mu.Unlock()
	if flush {
		m.flush(p.ID, done)
	}
}

// Live es el contenido de power.live.
type Live struct {
	Devices []LiveDevice `json:"devices"`
	TotalW  float64      `json:"total_w"`
}

type LiveDevice struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	HostID string   `json:"host_id,omitempty"`
	W      float64  `json:"w"`
	CPUW   *float64 `json:"cpu_w,omitempty"`
	GPUW   *float64 `json:"gpu_w,omitempty"`
	State  string   `json:"state"`
}

func (m *Module) live() Live {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := Live{Devices: []LiveDevice{}}
	for _, p := range m.plugs {
		d := LiveDevice{ID: p.ID, Name: p.Name, HostID: p.HostID, State: "no_response"}
		if ps := m.state[p.ID]; ps != nil {
			d.W, d.CPUW, d.GPUW, d.State = round1(ps.w), ps.cpuW, ps.gpuW, ps.state
		}
		l.TotalW += d.W
		l.Devices = append(l.Devices, d)
	}
	l.TotalW = round1(l.TotalW)
	return l
}

func (m *Module) publishLoop(ctx context.Context, iv time.Duration) {
	t := time.NewTicker(iv)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.env.Bus.Publish("power.live", m.live())
		}
	}
}

// takeHost guarda la potencia de CPU y GPU que informa un equipo (topic hosts.live.<id>).
func (m *Module) takeHost(e core.Event) {
	id, ok := strings.CutPrefix(e.Topic, "hosts.live.")
	if !ok || id == "" {
		return
	}
	raw, err := json.Marshal(e.Data)
	if err != nil {
		return
	}
	var v struct {
		Online  bool             `json:"online"`
		Metrics core.HostMetrics `json:"metrics"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return
	}
	hp := hostPower{cpuW: v.Metrics.CPUW, at: time.UnixMilli(e.TS)}
	if g := v.Metrics.GPU; g != nil {
		hp.gpuW = ptr(g.PowerW)
	}
	m.mu.Lock()
	if v.Online {
		m.hostPow[id] = hp
	} else {
		delete(m.hostPow, id)
	}
	m.mu.Unlock()
}

// ---------- config de enchufes ----------

var errNotFound = errors.New("no existe ese enchufe")

// PlugInput es lo que manda la UI al crear o editar un enchufe. LocalKey vacía al editar = no cambiarla.
type PlugInput struct {
	Plug
	LocalKey string `json:"local_key"`
}

func slug(s string) string {
	b := []byte(strings.ToLower(strings.TrimSpace(s)))
	for i, ch := range b {
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') {
			b[i] = '_'
		}
	}
	return strings.Trim(string(b), "_")
}

func (in *PlugInput) normalize(creating bool) error {
	in.Name = strings.TrimSpace(in.Name)
	in.DeviceID = strings.TrimSpace(in.DeviceID)
	in.IP = strings.TrimSpace(in.IP)
	in.HostID = strings.TrimSpace(in.HostID)
	in.LocalKey = strings.TrimSpace(in.LocalKey)
	if in.Name == "" {
		return errors.New("falta el nombre")
	}
	if in.Version == "" {
		in.Version = "3.5"
	}
	if in.Version != "3.4" && in.Version != "3.5" {
		return errors.New("la versión del protocolo tiene que ser 3.4 o 3.5")
	}
	if in.IP != "" && net.ParseIP(in.IP).To4() == nil {
		return errors.New("la IP tiene que ser IPv4, por ejemplo 192.0.2.10")
	}
	if in.LocalKey != "" && len(in.LocalKey) != 16 {
		return errors.New("la local_key tiene 16 caracteres")
	}
	if creating {
		if in.ID == "" {
			in.ID = slug(in.Name)
		}
		in.ID = slug(in.ID)
		if in.ID == "" {
			return errors.New("el nombre necesita letras o números")
		}
	}
	return nil
}

func (m *Module) createPlug(in PlugInput) (Plug, error) {
	if err := in.normalize(true); err != nil {
		return Plug{}, err
	}
	plugs := m.loadPlugs()
	if slices.ContainsFunc(plugs, func(p Plug) bool { return p.ID == in.ID }) {
		return Plug{}, fmt.Errorf("ya hay un enchufe con id %q", in.ID)
	}
	if in.LocalKey != "" {
		if err := m.env.Settings.SetSecret(keySecret(in.ID), in.LocalKey); err != nil {
			return Plug{}, err
		}
	}
	plugs = append(plugs, in.Plug)
	return in.Plug, m.savePlugs(plugs)
}

func (m *Module) updatePlug(id string, in PlugInput) (Plug, error) {
	if err := in.normalize(false); err != nil {
		return Plug{}, err
	}
	plugs := m.loadPlugs()
	i := slices.IndexFunc(plugs, func(p Plug) bool { return p.ID == id })
	if i < 0 {
		return Plug{}, errNotFound
	}
	in.ID = id
	if in.LocalKey != "" {
		if err := m.env.Settings.SetSecret(keySecret(id), in.LocalKey); err != nil {
			return Plug{}, err
		}
	}
	plugs[i] = in.Plug
	return in.Plug, m.savePlugs(plugs)
}

func (m *Module) deletePlug(id string) error {
	plugs := m.loadPlugs()
	i := slices.IndexFunc(plugs, func(p Plug) bool { return p.ID == id })
	if i < 0 {
		return errNotFound
	}
	m.env.Settings.SetSecret(keySecret(id), "")
	return m.savePlugs(slices.Delete(plugs, i, i+1))
}
