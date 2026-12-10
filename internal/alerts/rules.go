package alerts

import (
	"fmt"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Rule es una regla: las incorporadas (una por tipo, Kind == ID) y las de logs (varias, con
// id logs_<n>).
type Rule struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Name      string   `json:"name,omitempty"` // solo las de logs; las demás usan el título del tipo
	Enabled   bool     `json:"enabled"`
	Severity  string   `json:"severity"` // info | warn | crit
	Threshold float64  `json:"threshold"`
	For       int64    `json:"for"`              // segundos que tiene que durar antes de disparar
	Window    int64    `json:"window,omitempty"` // logs: ventana en segundos
	Query     string   `json:"query,omitempty"`  // logs: búsqueda con la sintaxis de Logs
	Exclude   []string `json:"exclude"`          // ids o nombres (con *) que la regla no mira
}

// kindDef describe un tipo de regla para la UI y para validar.
type kindDef struct {
	Kind        string  `json:"kind"`
	Title       string  `json:"title"`
	Help        string  `json:"help"`
	Source      string  `json:"source"` // hosts | power | apps | home | billing | security | logs
	Unit        string  `json:"unit,omitempty"`
	Threshold   bool    `json:"threshold"` // tiene umbral editable
	Min         float64 `json:"min,omitempty"`
	Max         float64 `json:"max,omitempty"`
	Exclude     string  `json:"exclude,omitempty"` // qué se puede excluir ("" = nada)
	Hysteresis  string  `json:"hysteresis,omitempty"`
	hyst        func(th float64) float64
	defaultRule Rule
}

var sevRank = map[string]int{"info": 0, "warn": 1, "crit": 2}

const (
	minute   = int64(60)
	logsKind = "logs"
)

func def(kind, sev string, enabled bool, th float64, forSec int64) Rule {
	return Rule{ID: kind, Kind: kind, Enabled: enabled, Severity: sev, Threshold: th, For: forSec, Exclude: []string{}}
}

func fixed(v float64) func(float64) float64 { return func(float64) float64 { return v } }

// kinds son los tipos de regla, en el orden en que aparecen en la UI.
var kinds = []kindDef{
	{Kind: "host_offline", Title: "Host offline", Source: "hosts", Exclude: "Hosts (id o nombre)",
		Help:        "Un host (el server o un agente) no manda datos hace más que \"For\". Se cuenta desde el último dato que mandó.",
		defaultRule: def("host_offline", "crit", true, 0, 5*minute)},
	{Kind: "host_cpu", Title: "CPU alta", Source: "hosts", Unit: "%", Threshold: true, Min: 10, Max: 100, Exclude: "Hosts (id o nombre)",
		Hysteresis: "Se resuelve 10 puntos debajo del umbral.", hyst: fixed(10),
		Help:        "El uso total de CPU de un host pasa el umbral durante \"For\".",
		defaultRule: def("host_cpu", "warn", true, 90, 10*minute)},
	{Kind: "host_temp", Title: "Temp alta", Source: "hosts", Unit: "°C", Exclude: "Hosts (id o nombre)",
		Hysteresis: "Se resuelve 3 °C debajo del umbral.", hyst: fixed(3),
		Help:        "La temperatura de la CPU o de la GPU de un host pasa la \"Temp alta\" de Settings → Hosts (hosts.temp_warn) durante \"For\".",
		defaultRule: def("host_temp", "warn", true, 0, 2*minute)},
	{Kind: "host_disk", Title: "Disco casi lleno", Source: "hosts", Unit: "%", Threshold: true, Min: 50, Max: 100, Exclude: "Hosts (id o nombre)",
		Hysteresis: "Se resuelve 2 puntos debajo del umbral.", hyst: fixed(2),
		Help:        "El sistema de archivos raíz de un host está más lleno que el umbral.",
		defaultRule: def("host_disk", "warn", true, 90, 5*minute)},
	{Kind: "host_ram", Title: "RAM alta", Source: "hosts", Unit: "%", Threshold: true, Min: 10, Max: 100, Exclude: "Hosts (id o nombre)",
		Hysteresis: "Se resuelve 5 puntos debajo del umbral.", hyst: fixed(5),
		Help:        "La RAM usada de un host pasa el umbral durante \"For\".",
		defaultRule: def("host_ram", "warn", true, 90, 10*minute)},
	{Kind: "app_stopped", Title: "App o container parado", Source: "apps", Exclude: "Apps o containers (id o nombre)",
		Help: "Una app o un container que Sentinel vio andando está stopped, restarting, unhealthy o ya no aparece. " +
			"Las que nunca se vieron andando no avisan; las que desaparecen dejan de avisar a las 24 h.",
		defaultRule: def("app_stopped", "warn", true, 0, 2*minute)},
	{Kind: "plug_no_response", Title: "Enchufe offline", Source: "power", Exclude: "Enchufes (id o nombre)",
		Help:        "Un enchufe configurado no contesta por la red durante \"For\".",
		defaultRule: def("plug_no_response", "warn", true, 0, 5*minute)},
	{Kind: "house_power", Title: "Consumo alto de la casa", Source: "power", Unit: "W", Threshold: true, Min: 100, Max: 20000,
		Hysteresis: "Se resuelve un 10 % debajo del umbral.", hyst: func(th float64) float64 { return th * 0.1 },
		Help:        "La potencia total que miden los enchufes pasa el umbral durante \"For\".",
		defaultRule: def("house_power", "warn", false, 3000, 10*minute)},
	{Kind: "subsidy_cap", Title: "Vas a pasar el tope del subsidio", Source: "billing",
		Help:        "Según la proyección de la factura en curso (Facturas), el consumo del período pasa el tope del subsidio. Avisa una vez por período, con la fecha estimada.",
		defaultRule: def("subsidy_cap", "info", true, 0, 0)},
	{Kind: "ha_offline", Title: "Home Assistant offline", Source: "home",
		Help:        "Sentinel no está conectado con Home Assistant (caído, token inválido o sin red) durante \"For\". Solo si Hogar está configurado.",
		defaultRule: def("ha_offline", "crit", true, 0, 5*minute)},
	{Kind: "ha_unavailable", Title: "Entidad de HA no disponible", Source: "home", Exclude: "Entidades (id con *, por ejemplo sensor.patio_*)",
		Help: "Una entidad de Home Assistant que andaba pasa a \"no disponible\" durante \"For\". Las que ya estaban " +
			"no disponibles cuando Sentinel se conectó no avisan.",
		defaultRule: def("ha_unavailable", "warn", true, 0, 10*minute)},
	{Kind: "ha_battery", Title: "Batería baja", Source: "home", Exclude: "Entidades (id o nombre)",
		Help:        "Un sensor de batería de Home Assistant está debajo de \"Batería baja\" de Settings → Hogar.",
		defaultRule: def("ha_battery", "info", true, 0, 10*minute)},
	{Kind: "ha_integrations", Title: "Integración de HA caída", Source: "home", Exclude: "Integraciones (dominio o nombre)",
		Help:        "Una integración de Home Assistant no arrancó (error al configurar, reintentando...) durante \"For\".",
		defaultRule: def("ha_integrations", "warn", true, 0, 5*minute)},
	{Kind: "security_crit", Title: "Hallazgo de seguridad critical nuevo", Source: "security", Exclude: "Hallazgos (host, título o check, con *)",
		Help: "Un chequeo de Seguridad encontró algo critical que no estaba (no avisa por los accepted). Se resuelve cuando el " +
			"hallazgo se resuelve o se acepta.",
		defaultRule: def("security_crit", "crit", true, 0, 0)},
	{Kind: logsKind, Title: "Patrón en logs", Source: "logs", Unit: "líneas", Threshold: true, Min: 0, Max: 1000000,
		Hysteresis: "Se resuelve cuando la cantidad en la ventana vuelve a estar en el umbral o debajo.", hyst: fixed(0),
		Help: "Cuenta las líneas nuevas que encuentra una búsqueda de Logs (misma sintaxis, por ejemplo " +
			"level:>=error unit:nginx) y dispara si en la ventana hay más que el umbral. No cuenta las líneas de las alertas mismas.",
		defaultRule: Rule{Kind: logsKind, Enabled: true, Severity: "warn", Threshold: 10, Window: 5 * minute, Exclude: []string{}}},
}

func kindOf(k string) *kindDef {
	for i := range kinds {
		if kinds[i].Kind == k {
			return &kinds[i]
		}
	}
	return nil
}

// defaultRules: las incorporadas con sus valores por defecto (sin reglas de logs).
func defaultRules() []Rule {
	out := []Rule{}
	for _, k := range kinds {
		if k.Kind != logsKind {
			r := k.defaultRule
			r.Exclude = []string{}
			out = append(out, r)
		}
	}
	return out
}

// title es el nombre de la regla para mostrar.
func (r Rule) title() string {
	if r.Kind == logsKind && r.Name != "" {
		return r.Name
	}
	if k := kindOf(r.Kind); k != nil {
		return k.Title
	}
	return r.ID
}

// excluded: el recurso coincide con algún patrón de la lista (id o nombre, sin distinguir
// mayúsculas, con * y ?).
func (r Rule) excluded(names ...string) bool {
	for _, p := range r.Exclude {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		for _, n := range names {
			n = strings.ToLower(n)
			if n == "" {
				continue
			}
			if ok, _ := path.Match(p, n); ok || p == n {
				return true
			}
		}
	}
	return false
}

// normalizeRules valida la lista que manda la UI y la completa: las incorporadas que falten
// quedan como estaban, las de logs nuevas reciben id. Devuelve los errores por campo
// ("<id>.<campo>").
func normalizeRules(in []Rule, prev []Rule) ([]Rule, map[string]string) {
	errs := map[string]string{}
	out := []Rule{}
	seen := map[string]bool{}
	next := 1
	for _, r := range prev {
		if n, err := strconv.Atoi(strings.TrimPrefix(r.ID, "logs_")); err == nil && strings.HasPrefix(r.ID, "logs_") && n >= next {
			next = n + 1
		}
	}
	for _, r := range in {
		if r.Kind == "" {
			r.Kind = r.ID
		}
		k := kindOf(r.Kind)
		if k == nil {
			errs[r.ID+".kind"] = "tipo de regla desconocido"
			continue
		}
		if r.Kind == logsKind {
			if r.ID == "" || !strings.HasPrefix(r.ID, "logs_") || seen[r.ID] {
				r.ID = fmt.Sprintf("logs_%d", next)
				next++
			}
		} else {
			r.ID = r.Kind
		}
		if seen[r.ID] {
			errs[r.ID+".id"] = "regla repetida"
			continue
		}
		seen[r.ID] = true
		key := func(f string) string { return r.ID + "." + f }
		if _, ok := sevRank[r.Severity]; !ok {
			errs[key("severity")] = "severidad inválida (info, warn o crit)"
		}
		if k.Threshold && (r.Threshold < k.Min || r.Threshold > k.Max) {
			errs[key("threshold")] = fmt.Sprintf("tiene que estar entre %s y %s", fmtNum(k.Min, 0), fmtNum(k.Max, 0))
		}
		if !k.Threshold {
			r.Threshold = 0
		}
		if r.For < 0 || r.For > 7*24*3600 {
			errs[key("for")] = "tiene que estar entre 0 y 7 días"
		}
		r.Name = strings.TrimSpace(r.Name)
		r.Query = strings.TrimSpace(r.Query)
		if r.Kind == logsKind {
			if r.Name == "" {
				errs[key("name")] = "falta el nombre"
			} else if len([]rune(r.Name)) > 60 {
				errs[key("name")] = "60 letras como mucho"
			}
			if r.Query == "" {
				errs[key("query")] = "falta la búsqueda"
			} else if len(r.Query) > 500 {
				errs[key("query")] = "500 caracteres como mucho"
			}
			if r.Window < 60 || r.Window > 24*3600 {
				errs[key("window")] = "la ventana tiene que estar entre 1 minuto y 24 horas"
			}
		} else {
			r.Name, r.Query, r.Window = "", "", 0
		}
		ex := []string{}
		for _, e := range r.Exclude {
			if e = strings.TrimSpace(e); e != "" && !slices.Contains(ex, e) {
				ex = append(ex, e)
			}
		}
		if len(ex) > 200 {
			errs[key("exclude")] = "200 como mucho"
		}
		if k.Exclude == "" {
			ex = []string{}
		}
		r.Exclude = ex
		out = append(out, r)
	}
	// Las incorporadas no se borran: si no vinieron, quedan como estaban.
	for _, d := range defaultRules() {
		if !seen[d.ID] {
			keep := d
			for _, p := range prev {
				if p.ID == d.ID {
					keep = p
				}
			}
			out = append(out, keep)
		}
	}
	slices.SortStableFunc(out, func(a, b Rule) int { return kindIndex(a.Kind) - kindIndex(b.Kind) })
	return out, errs
}

func kindIndex(k string) int {
	for i := range kinds {
		if kinds[i].Kind == k {
			return i
		}
	}
	return len(kinds)
}

// mergeDefaults completa las reglas guardadas con las incorporadas que no estén (una versión
// nueva puede traer tipos nuevos).
func mergeDefaults(saved []Rule) []Rule {
	have := map[string]bool{}
	for _, r := range saved {
		have[r.ID] = true
	}
	out := slices.Clone(saved)
	for _, d := range defaultRules() {
		if !have[d.ID] {
			out = append(out, d)
		}
	}
	slices.SortStableFunc(out, func(a, b Rule) int { return kindIndex(a.Kind) - kindIndex(b.Kind) })
	return out
}

// ---------- condiciones ----------

// cond es lo que una regla ve de un recurso en una evaluación.
type cond struct {
	Key, Subject string
	Title        string   // "CPU alta en hub"
	Text         string   // el valor ahora: "97 %"
	Limit        string   // el umbral: "90 %"
	Value        *float64 // para ordenar y mostrar
	Link         string   // ruta de la UI (#/hosts/hub)
	On           bool     // pasa el umbral
	Clear        bool     // está debajo del umbral menos la histéresis
	Since        int64    // ms: desde cuándo se cumple, si se sabe (0 = desde que se vio)
}

// evalEnv es lo que necesitan las reglas además del mundo.
type evalEnv struct {
	now      time.Time
	tempWarn float64
}

// over arma una condición con umbral e histéresis.
func over(v, th, hyst float64) (on, clear bool) {
	return v > th, v <= th-hyst
}

// conds arma las condiciones de una regla prendida. ready=false: su fuente todavía no mandó
// nada; las alertas abiertas de esa regla quedan como están.
func (w *world) conds(r Rule, env evalEnv) (out []cond, ready bool) {
	k := kindOf(r.Kind)
	if k == nil {
		return nil, false
	}
	hyst := 0.0
	if k.hyst != nil {
		hyst = k.hyst(r.Threshold)
	}
	key := func(subject string) string { return r.ID + "|" + subject }
	nowMs := env.now.UnixMilli()
	switch k.Source {
	case "hosts":
		if !w.hostsReady {
			return nil, false
		}
		for _, h := range w.hosts {
			if r.excluded(h.ID, h.Name) {
				continue
			}
			link := "#/hosts/" + url.PathEscape(h.ID)
			offline := !h.online(env.now)
			c := cond{Key: key(h.ID), Subject: h.ID, Link: link}
			switch r.Kind {
			case "host_offline":
				c.Title = "Host " + h.Name + " offline"
				c.On, c.Clear = offline, !offline
				c.Limit = forLimit(r)
				if h.LastSeen > 0 {
					c.Since = h.LastSeen * 1000
					c.Text = "sin datos hace " + fmtDur(env.now.Unix()-h.LastSeen)
				} else {
					c.Text = "nunca mandó datos"
				}
			case "host_cpu":
				if offline {
					continue
				}
				c.Title = "CPU alta en " + h.Name
				c.Value = ptr(h.CPU)
				c.Text, c.Limit = fmtNum(h.CPU, 0)+" %", fmtNum(r.Threshold, 0)+" %"
				c.On, c.Clear = over(h.CPU, r.Threshold, hyst)
			case "host_ram":
				if offline || h.RAM <= 0 {
					continue
				}
				c.Title = "RAM alta en " + h.Name
				c.Value = ptr(h.RAM)
				c.Text, c.Limit = fmtNum(h.RAM, 0)+" %", fmtNum(r.Threshold, 0)+" %"
				c.On, c.Clear = over(h.RAM, r.Threshold, hyst)
			case "host_disk":
				if offline || h.Metrics.DiskTotal == 0 {
					continue
				}
				pct := float64(h.Metrics.DiskUsed) / float64(h.Metrics.DiskTotal) * 100
				c.Title = "Disco casi lleno en " + h.Name
				c.Value = ptr(pct)
				c.Text, c.Limit = fmtNum(pct, 0)+" %", fmtNum(r.Threshold, 0)+" %"
				c.On, c.Clear = over(pct, r.Threshold, hyst)
			case "host_temp":
				if offline || env.tempWarn <= 0 {
					continue
				}
				which, t := "", -1000.0
				if h.Temp != nil {
					which, t = "CPU", *h.Temp
				}
				if g := h.Metrics.GPU; g != nil && g.TempC > t {
					which, t = "GPU", g.TempC
				}
				if which == "" {
					continue
				}
				c.Title = "Temp alta en " + h.Name
				c.Value = ptr(t)
				c.Text, c.Limit = which+" "+fmtNum(t, 0)+" °C", fmtNum(env.tempWarn, 0)+" °C"
				c.On, c.Clear = over(t, env.tempWarn, hyst)
			default:
				continue
			}
			out = append(out, c)
		}
		return out, true

	case "power":
		if w.power == nil || env.now.Sub(w.powerAt) > 5*time.Minute {
			return nil, false // sin datos frescos de los enchufes: no se sabe
		}
		if r.Kind == "house_power" {
			if len(w.power.Devices) == 0 {
				return nil, true
			}
			v := w.power.TotalW
			c := cond{Key: key("casa"), Subject: "casa", Title: "Consumo alto de la casa", Link: "#/energia", Value: ptr(v),
				Text: fmtNum(v, 0) + " W", Limit: fmtNum(r.Threshold, 0) + " W"}
			c.On, c.Clear = over(v, r.Threshold, hyst)
			return []cond{c}, true
		}
		for _, d := range w.power.Devices {
			if d.State == "unconfigured" || r.excluded(d.ID, d.Name) {
				continue
			}
			bad := d.State == "no_response"
			out = append(out, cond{Key: key(d.ID), Subject: d.ID, Title: "Enchufe " + d.Name + " offline",
				Link: "#/energia", Text: "no contesta", Limit: forLimit(r), On: bad, Clear: !bad})
		}
		return out, true

	case "apps":
		if !w.appsReady {
			return nil, false
		}
		for key0, s := range w.appSeen {
			if s.Running == 0 || r.excluded(s.ID, s.Name, s.Part) {
				continue
			}
			state := s.State
			if s.Gone > 0 {
				state = "gone"
			}
			bad := state != "running"
			title := s.Name + " parada"
			if s.Part != "" {
				title = "Container " + s.Part + " de " + s.Name + " parado"
			}
			out = append(out, cond{Key: key(key0), Subject: key0, Title: title, Link: "#/apps",
				Text: appStateText[state], Limit: forLimit(r), On: bad, Clear: !bad})
		}
		return out, true

	case "home":
		h := w.home
		if h == nil {
			return nil, false
		}
		if r.Kind == "ha_offline" {
			if !h.Configured {
				return nil, true
			}
			bad := h.State != "connected"
			c := cond{Key: key("ha"), Subject: "ha", Title: "Home Assistant offline", Link: "#/settings/home",
				Text: haStateText(h.State, h.Error), Limit: forLimit(r), On: bad, Clear: !bad}
			if bad && h.Since > 0 {
				c.Since = h.Since
			}
			return []cond{c}, true
		}
		if h.State != "connected" {
			return nil, false // sin conexión no se sabe nada de las entidades
		}
		switch r.Kind {
		case "ha_unavailable":
			for _, e := range h.Unavailable {
				if w.haBaseline[e.ID] || r.excluded(e.ID, e.Name) {
					continue
				}
				c := cond{Key: key(e.ID), Subject: e.ID, Title: e.Name + " no disponible", Link: "#/hogar",
					Text: "no disponible", Limit: forLimit(r), On: true}
				if e.Integration != "" {
					c.Text = "no disponible (" + e.Integration + ")"
				}
				if e.Since > 0 && e.Since <= nowMs {
					c.Since = e.Since
				}
				out = append(out, c)
			}
		case "ha_battery":
			for _, e := range h.LowBattery {
				if r.excluded(e.ID, e.Name) {
					continue
				}
				c := cond{Key: key(e.ID), Subject: e.ID, Title: "Batería baja: " + e.Name, Link: "#/hogar", Value: e.Num,
					Limit: "menos de " + fmtNum(h.BatteryLow, 0) + " %", On: true, Text: "batería baja"}
				if e.Num != nil {
					c.Text = fmtNum(*e.Num, 0) + " %"
				}
				out = append(out, c)
			}
		case "ha_integrations":
			for _, f := range h.Failed {
				if r.excluded(f.Domain, f.Name, f.Title) {
					continue
				}
				subject := f.Domain + "/" + f.Title
				nm := f.Name
				if f.Title != "" && f.Title != f.Name {
					nm += " (" + f.Title + ")"
				}
				out = append(out, cond{Key: key(subject), Subject: subject, Title: "Integración " + nm + " caída", Link: "#/hogar",
					Text: integrationStateText(f.State, f.Reason), Limit: forLimit(r), On: true})
			}
		}
		// Las que no aparecen se dan por bien: el motor las resuelve.
		return out, true

	case "billing":
		s := w.subsidy
		if s == nil {
			return nil, false
		}
		sub := s.Subsidy
		bad := sub.Passed || sub.WillPass
		c := cond{Key: key(s.From), Subject: s.From, Link: "#/energia/facturas", On: bad, Clear: !bad, Value: ptr(s.KWhProjected)}
		c.Title = "Vas a pasar el tope del subsidio"
		if sub.Passed {
			c.Title = "Pasaste el tope del subsidio"
		} else if sub.CapDate != "" {
			c.Title += " el " + dayMonth(sub.CapDate)
		}
		c.Text = "proyección " + fmtNum(s.KWhProjected, 0) + " kWh"
		if sub.CapKWh != nil {
			c.Limit = "tope " + fmtNum(*sub.CapKWh, 0) + " kWh"
		}
		return []cond{c}, true

	case "security":
		if w.security == nil {
			return nil, false
		}
		for _, f := range w.security.Open {
			if f.Severity != "crit" || r.excluded(f.Host, f.Title, f.Check) {
				continue
			}
			link := "#/seguridad?f=" + url.QueryEscape(f.ID)
			out = append(out, cond{Key: key(f.ID), Subject: f.Host, Title: f.Title, Link: link,
				Text: "critical en " + f.Host, On: true})
		}
		// Los que no aparecen se resolvieron o se aceptaron: el motor los resuelve.
		return out, true

	case "logs":
		lc := w.logs[r.ID]
		if lc == nil {
			return nil, false
		}
		n := lc.count(env.now, r.Window)
		v := float64(n)
		c := cond{Key: key("logs"), Subject: r.Query, Title: r.title(), Link: "#/logs?q=" + url.QueryEscape(r.Query), Value: ptr(v),
			Text:  fmtNum(v, 0) + " líneas en " + fmtDur(r.Window),
			Limit: "más de " + fmtNum(r.Threshold, 0)}
		c.On, c.Clear = over(v, r.Threshold, hyst)
		return []cond{c}, true
	}
	return nil, false
}

// forLimit es el umbral de las reglas que solo tienen "para": "más de 5 min" ("" si es 0).
func forLimit(r Rule) string {
	if r.For <= 0 {
		return ""
	}
	return "más de " + fmtDur(r.For)
}

var appStateText = map[string]string{
	"stopped": "stopped", "restarting": "restarting", "unhealthy": "unhealthy", "gone": "ya no aparece", "running": "running",
}

func haStateText(state, err string) string {
	switch state {
	case "connecting":
		return "conectando"
	case "auth_invalid":
		return "token rechazado"
	case "error":
		if err != "" {
			return "error: " + truncate(err, 120)
		}
		return "error de conexión"
	}
	return state
}

func integrationStateText(state, reason string) string {
	t := map[string]string{"setup_error": "error al configurar", "setup_retry": "reintentando", "migration_error": "error de migración",
		"failed_unload": "no se pudo descargar"}[state]
	if t == "" {
		t = state
	}
	if reason != "" {
		t += ": " + truncate(reason, 120)
	}
	return t
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// ---------- formato es-AR ----------

// fmtNum: coma decimal y punto de miles (3.400; 12,5).
func fmtNum(v float64, dec int) string {
	s := strconv.FormatFloat(v, 'f', dec, 64)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	ip, fp, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range ip {
		if i > 0 && (len(ip)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	out := b.String()
	if fp != "" {
		out += "," + fp
	}
	if neg {
		out = "-" + out
	}
	return out
}

// fmtDur: "45 s", "12 min", "3 h", "2 h 5 min", "3 d".
func fmtDur(sec int64) string {
	switch {
	case sec < 60:
		return fmt.Sprintf("%d s", max(sec, 0))
	case sec < 3600:
		return fmt.Sprintf("%d min", sec/60)
	case sec < 48*3600:
		h, m := sec/3600, sec%3600/60
		if m == 0 {
			return fmt.Sprintf("%d h", h)
		}
		return fmt.Sprintf("%d h %d min", h, m)
	}
	return fmt.Sprintf("%d d", sec/86400)
}

// dayMonth pasa AAAA-MM-DD a DD/MM.
func dayMonth(iso string) string {
	t, err := time.Parse("2006-01-02", iso)
	if err != nil {
		return iso
	}
	return t.Format("02/01")
}
