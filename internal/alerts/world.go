package alerts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
	"time"
)

// world es lo último que se supo de cada fuente. Se arma con los eventos del Bus; los tipos
// copian la forma JSON de lo que publica cada módulo (los módulos no se importan entre sí).
type world struct {
	hosts      map[string]*hostSnap
	hostsReady bool

	power   *powerSnap
	powerAt time.Time

	apps      []appSnap
	appsReady bool
	appSeen   map[string]*appSeen // clave (app o app/contenedor) -> lo visto
	appsDirty bool                // appSeen cambió y hay que guardarlo

	home       *homeHealth
	haBaseline map[string]bool // no disponibles cuando se conectó (o ya avisadas y vueltas)
	haBaseSet  bool

	subsidy *subsidySnap

	security *securitySnap

	logs map[string]*logCounter // regla de logs -> contador
}

func newWorld() world {
	return world{hosts: map[string]*hostSnap{}, appSeen: map[string]*appSeen{}, haBaseline: map[string]bool{}, logs: map[string]*logCounter{}}
}

type hostSnap struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Online   bool     `json:"online"`
	LastSeen int64    `json:"last_seen"` // s
	Interval int      `json:"interval"`
	CPU      float64  `json:"cpu"`
	RAM      float64  `json:"ram"`
	Temp     *float64 `json:"temp"`
	Metrics  struct {
		DiskUsed  uint64 `json:"disk_used"`
		DiskTotal uint64 `json:"disk_total"`
		GPU       *struct {
			TempC float64 `json:"temp_c"`
		} `json:"gpu"`
	} `json:"metrics"`
}

// online: el resumen dice que está y además no pasaron 3 intervalos desde el último dato
// (hosts publica la desconexión recién en su revisión de cada 30 s).
func (h *hostSnap) online(now time.Time) bool {
	iv := int64(max(h.Interval, 1))
	return h.Online && h.LastSeen > 0 && now.Unix()-h.LastSeen <= 3*iv+30
}

type powerSnap struct {
	Devices []struct {
		ID    string  `json:"id"`
		Name  string  `json:"name"`
		W     float64 `json:"w"`
		State string  `json:"state"`
	} `json:"devices"`
	TotalW float64 `json:"total_w"`
}

type appSnap struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	State  string `json:"state"`
	Hidden bool   `json:"hidden"` // oculta en Apps: no avisa y se olvida lo que se sabía de ella
	Parts  []struct {
		Name  string `json:"name"`
		State string `json:"state"`
	} `json:"parts"`
}

// appSeen es lo que se sabe de una app o de un contenedor de una app. Se guarda en la base
// (alerts_kv) para recordar, después de un reinicio, qué estaba andando.
type appSeen struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Part    string `json:"part,omitempty"`
	State   string `json:"state"`
	Running int64  `json:"running"` // ms: última vez que se vio andando (0 = nunca)
	Gone    int64  `json:"gone"`    // ms: desde cuándo no aparece (0 = aparece)
}

type homeHealth struct {
	Configured  bool   `json:"configured"`
	State       string `json:"state"`
	Since       int64  `json:"since"`
	Error       string `json:"error"`
	Unavailable []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Integration string `json:"integration"`
		Since       int64  `json:"since"`
	} `json:"unavailable"`
	LowBattery []struct {
		ID   string   `json:"id"`
		Name string   `json:"name"`
		Num  *float64 `json:"num"`
	} `json:"low_battery"`
	Failed []struct {
		Domain string `json:"domain"`
		Name   string `json:"name"`
		Title  string `json:"title"`
		State  string `json:"state"`
		Reason string `json:"reason"`
	} `json:"integrations_failed"`
	BatteryLow float64 `json:"battery_low"`
}

// securitySnap es el topic security.findings: los hallazgos open.
type securitySnap struct {
	ScanAt int64 `json:"scan_at"`
	Open   []struct {
		ID       string `json:"id"`
		Check    string `json:"check"`
		Host     string `json:"host"`
		Severity string `json:"severity"`
		Title    string `json:"title"`
	} `json:"open"`
}

type subsidySnap struct {
	From         string  `json:"from"`
	To           string  `json:"to"`
	KWhToDate    float64 `json:"kwh_to_date"`
	KWhProjected float64 `json:"kwh_projected"`
	Subsidy      struct {
		CapKWh   *float64 `json:"cap_kwh"`
		KWhLeft  *float64 `json:"kwh_left"`
		Passed   bool     `json:"passed"`
		WillPass bool     `json:"will_pass"`
		CapDate  string   `json:"cap_date"`
	} `json:"subsidy"`
}

// appGoneForget: una app que desaparece deja de avisar (se olvida) a las 24 h.
const appGoneForget = 24 * time.Hour

func (w *world) take(topic string, raw []byte, now time.Time) {
	switch {
	case strings.HasPrefix(topic, "hosts.live."):
		var h hostSnap
		if json.Unmarshal(raw, &h) == nil && h.ID != "" {
			if h.Name == "" {
				h.Name = h.ID
			}
			w.hosts[h.ID] = &h
			w.hostsReady = true
		}
	case topic == "hosts.removed":
		var v struct{ ID string }
		if json.Unmarshal(raw, &v) == nil {
			delete(w.hosts, v.ID)
		}
	case topic == "power.live":
		var p powerSnap
		if json.Unmarshal(raw, &p) == nil {
			w.power, w.powerAt = &p, now
		}
	case topic == "apps.states":
		var list []appSnap
		if json.Unmarshal(raw, &list) == nil {
			w.apps, w.appsReady = list, true
			w.updateApps(now)
		}
	case topic == "home.health":
		var h homeHealth
		if json.Unmarshal(raw, &h) == nil {
			w.home = &h
			w.updateBaseline()
		}
	case topic == "security.findings":
		var s securitySnap
		if json.Unmarshal(raw, &s) == nil {
			w.security = &s
		}
	case topic == "billing.subsidy":
		var s subsidySnap
		if json.Unmarshal(raw, &s) == nil {
			w.subsidy = &s
		}
	}
}

// updateApps anota qué apps y contenedores se vieron andando y cuáles desaparecieron.
func (w *world) updateApps(now time.Time) {
	ms := now.UnixMilli()
	present := map[string]bool{}
	note := func(k, id, name, part, state string) {
		present[k] = true
		s := w.appSeen[k]
		if s == nil {
			s = &appSeen{ID: id}
			w.appSeen[k] = s
			w.appsDirty = true
		}
		if s.Name != name || s.Part != part || s.State != state || s.Gone != 0 {
			w.appsDirty = true
		}
		s.Name, s.Part, s.State, s.Gone = name, part, state, 0
		if state == "running" {
			if s.Running == 0 {
				w.appsDirty = true
			}
			s.Running = ms
		}
	}
	hidden := map[string]bool{}
	for _, a := range w.apps {
		if a.Hidden {
			hidden[a.ID] = true
			continue
		}
		if len(a.Parts) > 1 {
			for _, p := range a.Parts {
				note(a.ID+"/"+p.Name, a.ID, a.Name, p.Name, p.State)
			}
			continue
		}
		note(a.ID, a.ID, a.Name, "", a.State)
	}
	for k, s := range w.appSeen {
		if present[k] {
			continue
		}
		if hidden[s.ID] {
			delete(w.appSeen, k) // oculta en Apps: no avisa
			w.appsDirty = true
			continue
		}
		if s.Running == 0 || (s.Gone > 0 && ms-s.Gone > appGoneForget.Milliseconds()) {
			delete(w.appSeen, k) // nunca anduvo o ya pasaron 24 h: se olvida
			w.appsDirty = true
			continue
		}
		if s.Gone == 0 {
			s.Gone = ms
			w.appsDirty = true
		}
	}
}

// updateBaseline: la primera vez que HA está conectado, las entidades que ya están no
// disponibles quedan como conocidas (no avisan). Una conocida que vuelve sale de la lista: si
// se cae otra vez, avisa.
func (w *world) updateBaseline() {
	h := w.home
	if h == nil || h.State != "connected" {
		return
	}
	now := map[string]bool{}
	for _, e := range h.Unavailable {
		now[e.ID] = true
	}
	if !w.haBaseSet {
		w.haBaseSet = true
		w.haBaseline = now
		return
	}
	for id := range w.haBaseline {
		if !now[id] {
			delete(w.haBaseline, id)
		}
	}
}

// ---------- reglas de logs ----------

// tailTopic es logs.tail.<búsqueda en base64url sin relleno>. (el contrato de docs/PLAN.md).
func tailTopic(q string) string {
	return "logs.tail." + base64.RawURLEncoding.EncodeToString([]byte(strings.TrimSpace(q))) + "."
}

// logCounter cuenta las líneas de una regla por segundo, para la ventana.
type logCounter struct {
	mu      sync.Mutex
	buckets []logBucket
	repeats map[int64]int // id de línea -> repeticiones ya contadas
}

type logBucket struct {
	sec int64
	n   int
}

func newLogCounter() *logCounter { return &logCounter{repeats: map[int64]int{}} }

func (c *logCounter) add(now time.Time, n int) {
	if n <= 0 {
		return
	}
	s := now.Unix()
	c.mu.Lock()
	defer c.mu.Unlock()
	if k := len(c.buckets); k > 0 && c.buckets[k-1].sec == s {
		c.buckets[k-1].n += n
		return
	}
	c.buckets = append(c.buckets, logBucket{s, n})
}

// count suma lo de los últimos window segundos y tira lo que ya no entra en ninguna ventana.
func (c *logCounter) count(now time.Time, window int64) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	cut := now.Unix() - window
	i := 0
	for i < len(c.buckets) && c.buckets[i].sec <= cut {
		i++
	}
	c.buckets = c.buckets[i:]
	n := 0
	for _, b := range c.buckets {
		n += b.n
	}
	if len(c.repeats) > 10000 {
		clear(c.repeats)
	}
	return n
}

// tailEvent es lo que publica logs en logs.tail.<filtro>.
type tailEvent struct {
	Lines []struct {
		ID     int64  `json:"id"`
		Source string `json:"source"`
		Unit   string `json:"unit"`
		Repeat int    `json:"repeat"`
	} `json:"lines"`
	Repeats []struct {
		ID     int64 `json:"id"`
		Repeat int   `json:"repeat"`
	} `json:"repeats"`
	Skipped int `json:"skipped"`
}

// takeTail suma las líneas nuevas de un evento del tail. Las de las alertas mismas no cuentan
// (una regla level:>=error se dispararía con su propio aviso). Las repeticiones de una línea
// ya guardada suman lo que creció su contador.
func (c *logCounter) takeTail(now time.Time, raw []byte) {
	var ev tailEvent
	if json.Unmarshal(raw, &ev) != nil {
		return
	}
	n := ev.Skipped
	c.mu.Lock()
	for _, l := range ev.Lines {
		if l.Source == "sentinel" && l.Unit == name {
			continue
		}
		n += max(l.Repeat, 1)
		c.repeats[l.ID] = max(l.Repeat, 1)
	}
	for _, r := range ev.Repeats {
		prev, ok := c.repeats[r.ID]
		if !ok {
			prev = r.Repeat - 1
		}
		if r.Repeat > prev {
			n += r.Repeat - prev
		}
		c.repeats[r.ID] = r.Repeat
	}
	c.mu.Unlock()
	c.add(now, n)
}

// logWatchers mantiene una suscripción al tail por cada regla de logs prendida.
func (m *Module) logWatchers(ctx context.Context) {
	type watch struct {
		topic  string
		cancel context.CancelFunc
	}
	running := map[string]watch{}
	defer func() {
		for _, w := range running {
			w.cancel()
		}
	}()
	for {
		want := map[string]string{} // regla -> topic
		m.mu.Lock()
		for _, r := range m.rules {
			if r.Kind == logsKind && r.Enabled && r.Query != "" {
				want[r.ID] = tailTopic(r.Query)
				if m.w.logs[r.ID] == nil {
					m.w.logs[r.ID] = newLogCounter()
				}
			}
		}
		for id := range m.w.logs {
			if _, ok := want[id]; !ok {
				delete(m.w.logs, id)
			}
		}
		counters := map[string]*logCounter{}
		for id := range want {
			counters[id] = m.w.logs[id]
		}
		m.mu.Unlock()
		for id, w := range running {
			if want[id] != w.topic {
				w.cancel()
				delete(running, id)
			}
		}
		for id, topic := range want {
			if _, ok := running[id]; ok {
				continue
			}
			wctx, cancel := context.WithCancel(ctx)
			running[id] = watch{topic, cancel}
			ch, unsub := m.env.Bus.Subscribe(topic)
			go func(c *logCounter) {
				defer unsub()
				for {
					select {
					case <-wctx.Done():
						return
					case e := <-ch:
						if raw, err := json.Marshal(e.Data); err == nil {
							c.takeTail(m.now(), raw)
						}
						m.poke()
					}
				}
			}(counters[id])
		}
		select {
		case <-ctx.Done():
			return
		case <-m.rulesCh:
		}
	}
}
