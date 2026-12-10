package home

import (
	"sort"
	"strings"
	"time"
	"unicode"
)

// entityLocked arma la entidad como la ve la UI (con m.mu tomado).
func (m *Module) entityLocked(cfg *config, id string, s haState, attrs bool) Entity {
	d := domainOf(id)
	e := Entity{
		ID: id, Domain: d, State: s.S,
		Unit:        attrStr(s.A, "unit_of_measurement"),
		DeviceClass: attrStr(s.A, "device_class"),
		StateClass:  attrStr(s.A, "state_class"),
		LastChanged: ms(s.LC), LastUpdated: ms(s.LU),
		Name: attrStr(s.A, "friendly_name"),
	}
	if v, ok := parseNum(s.S); ok && e.DeviceClass != "timestamp" && e.DeviceClass != "date" {
		e.Num = &v
	}
	if r, ok := m.regEntities[id]; ok {
		e.DeviceID = str(r.DeviceID)
		e.AreaID = str(r.AreaID)
		e.Category = str(r.EntityCategory)
		e.Integration = r.Platform
		if e.Name == "" {
			e.Name = str(r.Name)
		}
		if e.Name == "" {
			e.Name = str(r.OriginalName)
		}
		if r.HiddenBy != nil || r.DisabledBy != nil {
			e.Hidden = true
		}
	}
	if e.Integration == "" {
		e.Integration = m.sources[id]
	}
	if e.AreaID == "" && e.DeviceID != "" {
		e.AreaID = str(m.devices[e.DeviceID].AreaID)
	}
	if e.Name == "" {
		e.Name = id
	}
	if cfg.hidden(id, d) {
		e.Hidden = true
	}
	e.Tracked = m.tracked[id]
	if attrs {
		e.Attributes = s.A
	}
	return e
}

// Filter son los filtros de /api/home/entities.
type Filter struct {
	Area        string // id de área; "-" = sin área
	Domain      string
	DeviceClass string
	Device      string
	Q           string
	Hidden      bool // incluir las ocultas
}

func fold(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch r {
		case 'á', 'à', 'ä':
			r = 'a'
		case 'é', 'è', 'ë':
			r = 'e'
		case 'í', 'ì', 'ï':
			r = 'i'
		case 'ó', 'ò', 'ö':
			r = 'o'
		case 'ú', 'ù', 'ü':
			r = 'u'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Entities devuelve las entidades que pasan el filtro, ordenadas por nombre.
func (m *Module) Entities(f Filter) []Entity {
	cfg := m.config()
	q := fold(strings.TrimSpace(f.Q))
	m.mu.RLock()
	out := make([]Entity, 0, len(m.states))
	for id, s := range m.states {
		e := m.entityLocked(&cfg, id, s, false)
		if e.Hidden && !f.Hidden {
			continue
		}
		if f.Domain != "" && e.Domain != f.Domain || f.DeviceClass != "" && e.DeviceClass != f.DeviceClass ||
			f.Device != "" && e.DeviceID != f.Device {
			continue
		}
		if f.Area == "-" && e.AreaID != "" || f.Area != "" && f.Area != "-" && e.AreaID != f.Area {
			continue
		}
		if q != "" && !strings.Contains(fold(e.ID+" "+e.Name+" "+e.Integration+" "+m.deviceNameLocked(e.DeviceID)), q) {
			continue
		}
		out = append(out, e)
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name || out[i].Name == out[j].Name && out[i].ID < out[j].ID
	})
	return out
}

// Entity devuelve una entidad con sus atributos.
func (m *Module) Entity(id string) (Entity, bool) {
	cfg := m.config()
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.states[id]
	if !ok {
		return Entity{}, false
	}
	return m.entityLocked(&cfg, id, s, true), true
}

func (m *Module) deviceNameLocked(id string) string {
	d, ok := m.devices[id]
	if !ok {
		return ""
	}
	if n := str(d.NameByUser); n != "" {
		return n
	}
	return str(d.Name)
}

// integrationName: el nombre lindo de una integración ("ESPHome"), o el dominio.
func (m *Module) integrationNameLocked(domain string) string {
	if n := m.names[domain]; n != "" {
		return n
	}
	if domain == "" {
		return "Sin integración"
	}
	r := []rune(strings.ReplaceAll(domain, "_", " "))
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

func (m *Module) deviceIntegrationLocked(d regDevice) string {
	if e, ok := m.entries[str(d.PrimaryEntry)]; ok {
		return e.Domain
	}
	for _, id := range d.ConfigEntries {
		if e, ok := m.entries[id]; ok {
			return e.Domain
		}
	}
	return ""
}

// Devices devuelve los dispositivos con entidades visibles (filtro por área y texto).
func (m *Module) Devices(area, q string) []Device {
	cfg := m.config()
	q = fold(strings.TrimSpace(q))
	m.mu.RLock()
	defer m.mu.RUnlock()
	count := map[string]*Device{}
	for id, s := range m.states {
		e := m.entityLocked(&cfg, id, s, false)
		if e.Hidden || e.DeviceID == "" {
			continue
		}
		d := count[e.DeviceID]
		if d == nil {
			d = &Device{}
			count[e.DeviceID] = d
		}
		d.Entities++
		if s.S == "unavailable" {
			d.Unavailable++
		}
		if d.Integration == "" {
			d.Integration = e.Integration
		}
	}
	out := []Device{}
	for id, rd := range m.devices {
		c := count[id]
		if c == nil || rd.DisabledBy != nil {
			continue
		}
		d := Device{
			ID: id, Name: m.deviceNameLocked(id), Manufacturer: str(rd.Manufacturer), Model: str(rd.Model),
			AreaID: str(rd.AreaID), Integration: m.deviceIntegrationLocked(rd), Service: str(rd.EntryType) == "service",
			Entities: c.Entities, Unavailable: c.Unavailable,
		}
		if d.Integration == "" {
			d.Integration = c.Integration
		}
		if d.Name == "" {
			d.Name = id
		}
		if area == "-" && d.AreaID != "" || area != "" && area != "-" && d.AreaID != area {
			continue
		}
		if q != "" && !strings.Contains(fold(d.Name+" "+d.Manufacturer+" "+d.Model+" "+d.Integration), q) {
			continue
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return fold(out[i].Name) < fold(out[j].Name) })
	return out
}

// Areas devuelve las áreas con cuántos dispositivos y entidades visibles tienen.
func (m *Module) Areas() []Area {
	cfg := m.config()
	m.mu.RLock()
	defer m.mu.RUnlock()
	ents, devs := map[string]int{}, map[string]map[string]bool{}
	for id, s := range m.states {
		e := m.entityLocked(&cfg, id, s, false)
		if e.Hidden {
			continue
		}
		ents[e.AreaID]++
		if e.DeviceID != "" {
			if devs[e.AreaID] == nil {
				devs[e.AreaID] = map[string]bool{}
			}
			devs[e.AreaID][e.DeviceID] = true
		}
	}
	out := []Area{}
	for id, a := range m.areas {
		out = append(out, Area{ID: id, Name: a.Name, Floor: m.floors[str(a.FloorID)], Entities: ents[id], Devices: len(devs[id])})
	}
	sort.Slice(out, func(i, j int) bool { return fold(out[i].Name) < fold(out[j].Name) })
	return out
}

// ---------- resumen y "necesita atención" ----------

// Ref es una entidad nombrada en el resumen.
type Ref struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	State       string   `json:"state"`
	Num         *float64 `json:"num,omitempty"`
	Unit        string   `json:"unit,omitempty"`
	AreaID      string   `json:"area_id,omitempty"`
	Device      string   `json:"device,omitempty"`
	LastChanged int64    `json:"last_changed"`
	LastUpdated int64    `json:"last_updated"`
	Rule        string   `json:"rule,omitempty"` // el rango que no cumple
}

// IntegrationGroup son las entidades sin dato de una integración.
type IntegrationGroup struct {
	Domain      string `json:"domain"`
	Name        string `json:"name"`
	Unavailable int    `json:"unavailable"`
	Unknown     int    `json:"unknown"`
	Total       int    `json:"total"` // entidades visibles de la integración
	Entities    []Ref  `json:"entities"`
	Since       int64  `json:"since"` // la más vieja: desde cuándo (ms)
}

// BrokenEntry es una integración que no arrancó (config_entries/get).
type BrokenEntry struct {
	Domain string `json:"domain"`
	Name   string `json:"name"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// Summary es /api/home/summary: lo del Resumen y la sección "Necesita atención".
type Summary struct {
	Status      Status             `json:"status"`
	Entities    int                `json:"entities"`
	Hidden      int                `json:"hidden"`
	Devices     int                `json:"devices"`
	Areas       int                `json:"areas"`
	LightsOn    []Ref              `json:"lights_on"`
	Lights      int                `json:"lights"`
	LowBattery  []Ref              `json:"low_battery"`
	OutOfRange  []Ref              `json:"out_of_range"`
	Stale       []Ref              `json:"stale"`
	Problems    []Ref              `json:"problems"` // binary_sensor de tipo problem en on
	Unavailable []IntegrationGroup `json:"unavailable"`
	UnavailN    int                `json:"unavailable_count"`
	Broken      []BrokenEntry      `json:"integrations_failed"`
	LastEvent   *Change            `json:"last_event"`
	Recent      []Change           `json:"recent"`
	BatteryLow  float64            `json:"battery_low"`
	StaleHours  float64            `json:"stale_hours"`
	Names       map[string]string  `json:"integrations"` // dominio → nombre de la integración
}

// Summary arma el resumen.
func (m *Module) Summary() Summary {
	cfg := m.config()
	now := m.now()
	staleCut := now.Add(-time.Duration(cfg.staleHours * float64(time.Hour))).UnixMilli()
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := Summary{
		Status: m.statusCopy(), LightsOn: []Ref{}, LowBattery: []Ref{}, OutOfRange: []Ref{}, Stale: []Ref{},
		Problems: []Ref{}, Unavailable: []IntegrationGroup{}, Broken: []BrokenEntry{}, Recent: []Change{},
		BatteryLow: cfg.batteryLow, StaleHours: cfg.staleHours, Areas: len(m.areas), Names: map[string]string{},
	}
	groups := map[string]*IntegrationGroup{}
	totals := map[string]int{}
	devs := map[string]bool{}
	for id, st := range m.states {
		e := m.entityLocked(&cfg, id, st, false)
		if e.Hidden {
			s.Hidden++
			continue
		}
		s.Entities++
		totals[e.Integration]++
		if e.Integration != "" {
			s.Names[e.Integration] = m.integrationNameLocked(e.Integration)
		}
		if e.DeviceID != "" {
			devs[e.DeviceID] = true
		}
		ref := func() Ref {
			return Ref{ID: e.ID, Name: e.Name, State: e.State, Num: e.Num, Unit: e.Unit, AreaID: e.AreaID,
				Device: m.deviceNameLocked(e.DeviceID), LastChanged: e.LastChanged, LastUpdated: e.LastUpdated}
		}
		if e.State == "unavailable" || e.State == "unknown" {
			// "unknown" en entidades de configuración o diagnóstico es lo normal: no se cuentan.
			if e.State == "unknown" && e.Category != "" {
				continue
			}
			g := groups[e.Integration]
			if g == nil {
				g = &IntegrationGroup{Domain: e.Integration, Name: m.integrationNameLocked(e.Integration)}
				groups[e.Integration] = g
			}
			if e.State == "unavailable" {
				g.Unavailable++
				s.UnavailN++
			} else {
				g.Unknown++
			}
			if len(g.Entities) < 50 {
				g.Entities = append(g.Entities, ref())
			}
			if g.Since == 0 || e.LastChanged < g.Since {
				g.Since = e.LastChanged
			}
			continue
		}
		switch {
		case e.Domain == "light":
			s.Lights++
			if e.State == "on" {
				s.LightsOn = append(s.LightsOn, ref())
			}
		case e.Domain == "binary_sensor" && e.DeviceClass == "battery" && e.State == "on":
			s.LowBattery = append(s.LowBattery, ref())
		case e.Domain == "binary_sensor" && e.DeviceClass == "problem" && e.State == "on":
			s.Problems = append(s.Problems, ref())
		case e.Domain == "sensor" && e.Num != nil:
			if e.DeviceClass == "battery" && (e.Unit == "%" || e.Unit == "") && *e.Num < cfg.batteryLow {
				s.LowBattery = append(s.LowBattery, ref())
			}
			if r := cfg.rangeFor(e.ID, e.DeviceClass, e.AreaID != ""); r != nil && (r.min != nil && *e.Num < *r.min || r.max != nil && *e.Num > *r.max) {
				x := ref()
				x.Rule = r.text
				s.OutOfRange = append(s.OutOfRange, x)
			}
			if (e.DeviceClass == "temperature" || e.DeviceClass == "humidity") && e.AreaID != "" && e.LastUpdated > 0 && e.LastUpdated < staleCut {
				s.Stale = append(s.Stale, ref())
			}
		}
	}
	s.Devices = len(devs)
	for d, g := range groups {
		g.Total = totals[d]
		sort.Slice(g.Entities, func(i, j int) bool { return g.Entities[i].Name < g.Entities[j].Name })
		s.Unavailable = append(s.Unavailable, *g)
	}
	// Primero las integraciones caídas del todo, después las que tienen más sin dato.
	sort.Slice(s.Unavailable, func(i, j int) bool {
		a, b := s.Unavailable[i], s.Unavailable[j]
		fa, fb := a.Unavailable == a.Total, b.Unavailable == b.Total
		if fa != fb {
			return fa
		}
		if a.Unavailable != b.Unavailable {
			return a.Unavailable > b.Unavailable
		}
		return a.Name < b.Name
	})
	for _, e := range m.entries {
		switch e.State {
		case "setup_error", "setup_retry", "migration_error", "failed_unload":
			if e.DisabledBy == nil {
				s.Broken = append(s.Broken, BrokenEntry{Domain: e.Domain, Name: m.integrationNameLocked(e.Domain), Title: e.Title, State: e.State, Reason: str(e.Reason)})
			}
		}
	}
	sort.Slice(s.Broken, func(i, j int) bool { return s.Broken[i].Name+s.Broken[i].Title < s.Broken[j].Name+s.Broken[j].Title })
	byName := func(l []Ref) {
		sort.Slice(l, func(i, j int) bool { return l[i].Name < l[j].Name })
	}
	byName(s.LightsOn)
	byName(s.OutOfRange)
	byName(s.Problems)
	sort.Slice(s.LowBattery, func(i, j int) bool { return numOr(s.LowBattery[i].Num) < numOr(s.LowBattery[j].Num) })
	sort.Slice(s.Stale, func(i, j int) bool { return s.Stale[i].LastUpdated < s.Stale[j].LastUpdated })
	for i := len(m.recent) - 1; i >= 0 && len(s.Recent) < 10; i-- {
		c := m.recent[i]
		if st, ok := m.states[c.ID]; ok && !m.entityLocked(&cfg, c.ID, st, false).Hidden {
			s.Recent = append(s.Recent, c)
		}
	}
	if len(s.Recent) > 0 {
		s.LastEvent = &s.Recent[0]
	}
	return s
}

func numOr(p *float64) float64 {
	if p == nil {
		return -1
	}
	return *p
}
