package home

import (
	"path"
	"strconv"
	"strings"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

func f64(v float64) *float64 { return &v }

// DefaultURL es donde responde Home Assistant si corre en el mismo equipo que Sentinel.
const DefaultURL = "http://127.0.0.1:8123"

// defaultHide son dominios que no dicen nada del estado de la casa: botones, escenas,
// eventos sueltos y piezas internas de Assist. Casi siempre están en "unknown".
var defaultHide = []string{
	"button", "event", "scene", "script", "zone", "tts", "stt", "conversation", "wake_word",
	"notify", "tag", "todo", "image", "ai_task", "assist_satellite",
}

// defaultTrackClasses: de estos sensores se guarda historia propia sin que nadie los marque.
var defaultTrackClasses = []string{"temperature", "humidity", "power", "battery"}

var defaultRanges = []string{"temperature=0..40", "humidity=15..85"}

// maxTracked es el tope de entidades con historia propia, para que la base no crezca de más
// si alguien sigue "sensor.*".
const maxTracked = 300

var settingsSection = core.Section{
	ID:    "home",
	Title: "Hogar",
	Help: "Home Assistant leído por WebSocket, en vivo y solo para mirar: Sentinel no prende ni apaga nada. " +
		"Alcanza con un usuario de HA sin permisos de administrador; si a ese usuario le falta permiso para algo, " +
		"la sección Hogar lo avisa y sigue con el resto.",
	Fields: []core.Field{
		{
			Key: "home.url", Label: "URL de Home Assistant", Type: "url", Default: DefaultURL,
			Help: "Dirección de Home Assistant vista desde el equipo donde corre Sentinel. Si HA corre en Docker en el " +
				"mismo server con la red del host, es " + DefaultURL + ". Sentinel abre ahí un WebSocket en /api/websocket. " +
				"Al cambiarla se reconecta enseguida.",
		},
		{
			Key: "home.token", Label: "Token de acceso", Type: "secret",
			Help: "Token de larga duración de un usuario de Home Assistant. Se crea en HA, en el perfil del usuario → " +
				"Seguridad → Tokens de acceso de larga duración. Conviene un usuario propio para Sentinel y sin " +
				"administrador: alcanza para leer estados, áreas, dispositivos e historia. Se guarda en secrets.json y " +
				"no se vuelve a mostrar. Al cambiarlo se reconecta enseguida; borrarlo corta la conexión.",
		},
		{
			Key: "home.hide", Label: "Ocultar", Type: "list", Default: defaultHide,
			Help: "Dominios (button, update...) o entidades (sensor.algo, con * como comodín: sensor.*_rssi) que no se " +
				"muestran en Hogar ni cuentan en el resumen ni en \"Necesita atención\". Las entidades que HA ya tiene " +
				"ocultas o deshabilitadas tampoco se muestran. Vale al instante.",
		},
		{
			Key: "home.track_classes", Label: "Seguir por tipo", Type: "list", Default: defaultTrackClasses,
			Help: "Tipos de sensor (device_class de HA: temperature, humidity, power, battery, energy, illuminance...) " +
				"cuyos valores Sentinel guarda por minuto y por hora en su propia base, sin pedírselos a HA. Solo cuentan " +
				"los sensores con valor numérico. La historia de las demás entidades se le pide a HA cuando alguien " +
				"la mira. Vale desde el próximo minuto.",
		},
		{
			Key: "home.track", Label: "Seguir además", Type: "list", Default: []string{},
			Help: "Entidades numéricas que también se siguen aunque su tipo no esté en \"Seguir por tipo\", por ejemplo " +
				"sensor.heladera_temp o sensor.*_consumo (con * como comodín). Entre las dos listas se siguen " +
				"300 entidades como mucho. Vale desde el próximo minuto.",
		},
		{
			Key: "home.minute_days", Label: "Días de detalle por minuto", Type: "number", Unit: "días", Default: 7.0,
			Min: f64(1), Max: f64(90),
			Help: "Cuántos días se guarda el valor minuto a minuto de las entidades seguidas; después quedan los " +
				"promedios por hora, que se guardan hasta que el presupuesto de la base pida lugar. Bajarlo borra " +
				"minutos viejos en la próxima limpieza (una vez por hora).",
		},
		{
			Key: "home.battery_low", Label: "Batería baja por debajo de", Type: "number", Unit: "%", Default: 20.0,
			Min: f64(1), Max: f64(99),
			Help: "Un sensor de batería (device_class battery, en %) por debajo de esto aparece en \"Necesita atención\" " +
				"y cuenta como batería baja en el resumen. Los binary_sensor de batería cuentan cuando están en on. " +
				"Vale al instante.",
		},
		{
			Key: "home.ranges", Label: "Rangos normales", Type: "list", Default: defaultRanges,
			Help: "Un sensor fuera de su rango aparece en \"Necesita atención\". Cada renglón es <qué>=<mínimo>..<máximo>; " +
				"<qué> es un device_class (temperature) o una entidad (sensor.heladera_temp, se puede usar *). Un lado " +
				"puede quedar vacío: sensor.freezer_temp=..-12. La regla de una entidad gana sobre la de su tipo. " +
				"Las reglas por tipo solo miran entidades con área (los sensores de los ambientes), no las " +
				"temperaturas de equipos (GPU, discos). " +
				"Vale al instante.",
		},
		{
			Key: "home.stale_hours", Label: "Sin actualizar después de", Type: "number", Unit: "h", Default: 24.0,
			Min: f64(1), Max: f64(720),
			Help: "Un sensor de temperatura o humedad que no cambió en este tiempo aparece como \"sin actualizar\": " +
				"suele ser un sensor sin pila o fuera de alcance que HA no marca como no disponible. Se mira solo " +
				"temperatura y humedad con área (los de los ambientes), porque otros sensores pueden quedarse " +
				"quietos días sin que nada ande mal.",
		},
	},
}

// Settings describe lo configurable del módulo.
func (m *Module) Settings() []core.Section { return []core.Section{settingsSection} }

// config es la foto de los settings que usa el módulo, recalculada cuando cambian.
type config struct {
	url          string
	hideDomains  map[string]bool
	hidePatterns []string
	trackClasses map[string]bool
	trackPats    []string
	minuteDays   int
	batteryLow   float64
	ranges       []rangeRule
	staleHours   float64
}

type rangeRule struct {
	sel      string // device_class o patrón de entidad
	entity   bool
	min, max *float64
	text     string // como lo escribió el usuario
}

func (m *Module) loadConfig() config {
	s := m.env.Settings
	c := config{
		url:          strings.TrimRight(strings.TrimSpace(store.String(s, "home.url", DefaultURL)), "/"),
		hideDomains:  map[string]bool{},
		trackClasses: map[string]bool{},
		minuteDays:   store.Int(s, "home.minute_days", 7),
		batteryLow:   store.Float(s, "home.battery_low", 20),
		staleHours:   store.Float(s, "home.stale_hours", 24),
	}
	if c.url == "" {
		c.url = DefaultURL
	}
	hide, ok := listOr(s, "home.hide", defaultHide)
	_ = ok
	for _, h := range hide {
		h = strings.ToLower(strings.TrimSpace(h))
		switch {
		case h == "":
		case strings.Contains(h, "."):
			c.hidePatterns = append(c.hidePatterns, h)
		default:
			c.hideDomains[h] = true
		}
	}
	classes, _ := listOr(s, "home.track_classes", defaultTrackClasses)
	for _, t := range classes {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			c.trackClasses[t] = true
		}
	}
	for _, t := range store.List(s, "home.track") {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			c.trackPats = append(c.trackPats, t)
		}
	}
	ranges, _ := listOr(s, "home.ranges", defaultRanges)
	for _, r := range ranges {
		if rr, ok := parseRange(r); ok {
			c.ranges = append(c.ranges, rr)
		}
	}
	if c.minuteDays < 1 {
		c.minuteDays = 7
	}
	return c
}

// listOr lee una lista; si el setting nunca se guardó (ni tiene default) usa def.
func listOr(s *core.Store, key string, def []string) ([]string, bool) {
	if s != nil && s.Get != nil {
		if _, ok := s.Get(key); ok {
			return store.List(s, key), true
		}
	}
	return def, false
}

// parseRange entiende "temperature=0..40", "sensor.x=..8" o "sensor.y=-20..".
func parseRange(s string) (rangeRule, bool) {
	sel, val, ok := strings.Cut(strings.TrimSpace(s), "=")
	sel = strings.ToLower(strings.TrimSpace(sel))
	lo, hi, ok2 := strings.Cut(strings.TrimSpace(val), "..")
	if !ok || !ok2 || sel == "" {
		return rangeRule{}, false
	}
	r := rangeRule{sel: sel, entity: strings.Contains(sel, "."), text: strings.TrimSpace(s)}
	num := func(x string) (*float64, bool) {
		x = strings.ReplaceAll(strings.TrimSpace(x), ",", ".")
		if x == "" {
			return nil, true
		}
		f, err := strconv.ParseFloat(x, 64)
		if err != nil {
			return nil, false
		}
		return &f, true
	}
	var okLo, okHi bool
	r.min, okLo = num(lo)
	r.max, okHi = num(hi)
	if !okLo || !okHi || (r.min == nil && r.max == nil) {
		return rangeRule{}, false
	}
	return r, true
}

// matchEntity compara un entity_id con un patrón con comodines (sensor.*_rssi).
func matchEntity(pattern, id string) bool {
	if pattern == id {
		return true
	}
	ok, _ := path.Match(pattern, id)
	return ok
}

func (c *config) hidden(id, domain string) bool {
	if c.hideDomains[domain] {
		return true
	}
	for _, p := range c.hidePatterns {
		if matchEntity(p, id) {
			return true
		}
	}
	return false
}

// tracks dice si una entidad numérica se sigue con historia propia.
func (c *config) tracks(id, deviceClass string) bool {
	if deviceClass != "" && c.trackClasses[deviceClass] {
		return true
	}
	for _, p := range c.trackPats {
		if matchEntity(p, id) {
			return true
		}
	}
	return false
}

// rangeFor devuelve la regla que aplica: la de la entidad gana sobre la de su tipo. Las reglas
// por tipo valen solo para entidades con área (los sensores de un ambiente): las temperaturas
// de una GPU o de un disco (Glances, Sentinel) no tienen área y no son "la casa".
func (c *config) rangeFor(id, deviceClass string, inArea bool) *rangeRule {
	var byClass *rangeRule
	for i := range c.ranges {
		r := &c.ranges[i]
		if r.entity && matchEntity(r.sel, id) {
			return r
		}
		if !r.entity && inArea && byClass == nil && deviceClass != "" && r.sel == deviceClass {
			byClass = r
		}
	}
	return byClass
}
