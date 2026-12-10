package netmap

import (
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

func f64(v float64) *float64 { return &v }

// DefaultOUIURL es la lista de fabricantes (MA-L) que publica la IEEE.
const DefaultOUIURL = "https://standards-oui.ieee.org/oui/oui.csv"

var settingsSection = core.Section{
	ID:    "net",
	Title: "Red",
	Help: "Inventario de los equipos de la LAN y del tailnet, conexiones que pasan por el server y DNS por equipo. " +
		"Sale de la tabla de vecinos del server (ip neigh), un escaneo liviano con nmap, los device_tracker del router " +
		"en Home Assistant, los clientes y el registro de consultas de AdGuard Home, Tailscale y los hosts de Sentinel.",
	Fields: []core.Field{
		{
			Key: "net.subnet", Label: "Subred a escanear", Type: "text", Default: "",
			Help: "Rango que recorre el escaneo de nmap, en formato CIDR (por ejemplo 192.0.2.0/24). Vacío: la subred de la " +
				"interfaz principal del server (la que tiene la ruta por defecto). Rangos de más de 1024 direcciones no se " +
				"escanean. Vale desde el próximo escaneo.",
		},
		{
			Key: "net.scan", Label: "Escanear la red", Type: "bool", Default: true,
			Help: "Si está activado, cada tanto el server corre `nmap -sn` sobre la subred: es un ping por ARP a cada " +
				"dirección, sin tocar puertos, y encuentra equipos que no hablaron con el server. Apagado, el inventario sale " +
				"solo de lo que el server ya ve (vecinos, Home Assistant, AdGuard, Tailscale). Hace falta nmap instalado.",
		},
		{
			Key: "net.scan_every", Label: "Cada cuánto escanear", Type: "duration", Unit: "s", Default: 900.0,
			Min: f64(60), Max: f64(86400),
			Help: "Tiempo entre escaneos de la red con nmap. El escaneo de una /24 tarda unos segundos y casi no usa red. " +
				"El escaneo de puertos de un equipo no es automático: se hace a pedido desde su detalle. Vale desde el " +
				"próximo escaneo.",
		},
		{
			Key: "net.offline_after", Label: "Offline después de", Type: "duration", Unit: "s", Default: 600.0,
			Min: f64(60), Max: f64(86400),
			Help: "Un equipo pasa a offline si en este tiempo no hubo ninguna señal de él: respuesta al ARP, el router " +
				"(por Home Assistant) diciendo que está, una consulta DNS en AdGuard o el escaneo. Los celulares duermen la " +
				"Wi-Fi: con un valor muy bajo aparecen y desaparecen todo el tiempo. Vale al instante.",
		},
		{
			Key: "net.adguard_url", Label: "URL de AdGuard Home", Type: "url", Default: "",
			Help: "Dirección del panel de AdGuard Home vista desde el server, por ejemplo http://127.0.0.1:3000. De ahí salen " +
				"los nombres de los clientes y el registro de consultas: las últimas consultas, los dominios más pedidos y " +
				"los bloqueados de cada equipo. Vacío: la sección Red funciona sin DNS. Vale al instante.",
		},
		{
			Key: "net.adguard_user", Label: "Usuario de AdGuard", Type: "text", Default: "",
			Help: "Usuario con el que se entra al panel de AdGuard Home. Sentinel solo lee (estado, clientes, estadísticas y " +
				"registro de consultas); no cambia ninguna regla. Vale al instante.",
		},
		{
			Key: "net.adguard_password", Label: "Clave de AdGuard", Type: "secret",
			Help: "Clave de ese usuario. Se guarda en secrets.json y no se vuelve a mostrar. Si es incorrecta, la sección Red " +
				"lo avisa y sigue sin DNS.",
		},
		{
			Key: "net.dns_every", Label: "Leer el registro de DNS cada", Type: "duration", Unit: "s", Default: 60.0,
			Min: f64(15), Max: f64(3600),
			Help: "Cada cuánto Sentinel le pide a AdGuard Home las consultas nuevas de su registro (solo desde la última " +
				"leída, así que casi siempre es una página chica). De ahí salen las consultas por equipo, sus últimas " +
				"consultas y si estuvo online por DNS. Más alto, menos pedidos a AdGuard y los datos de cada equipo llegan " +
				"más tarde. Los totales de toda la red salen de las estadísticas de AdGuard. Vale desde la próxima lectura.",
		},
		{
			Key: "net.history_days", Label: "Días de historia", Type: "number", Unit: "días", Default: 30.0,
			Min: f64(1), Max: f64(365),
			Help: "Cuántos días se guarda cuándo estuvo conectado cada equipo (de a 10 minutos) y cuántas consultas DNS hizo " +
				"por hora. Bajarlo borra lo más viejo en la próxima limpieza (una vez por hora). Si la base se pasa del tope, " +
				"se borra lo más viejo antes.",
		},
		{
			Key: "net.oui_url", Label: "Fuente de fabricantes", Type: "url", Default: DefaultOUIURL,
			Help: "De dónde se baja, una sola vez, la lista de fabricantes por prefijo de MAC (OUI) de la IEEE. Se guarda en la " +
				"carpeta de datos (net/oui.csv) y se vuelve a bajar cada 90 días. Sin internet se usa la lista de nmap si " +
				"está instalado; si no, el fabricante queda vacío. Vacío: no se baja nada.",
		},
		{
			Key: "net.reverse_dns", Label: "Nombres de las IPs remotas", Type: "bool", Default: true,
			Help: "Si está activado, a las IPs de internet de las conexiones vivas se les busca el nombre: primero lo que " +
				"resolvió AdGuard (el dominio que pidió el equipo) y si no, DNS inverso (guardado una hora). Solo mientras " +
				"alguien mira las conexiones.",
		},
		{
			Key: "net.log_presence", Label: "Avisar en Logs", Type: "bool", Default: true,
			Help: "Si está activado, la sección Logs recibe una línea cuando aparece un equipo que nunca se había visto y " +
				"cuando un equipo conocido se desconecta. Los equipos con MAC privada (celulares) cambian de MAC cada tanto " +
				"y aparecen como nuevos.",
		},
	},
}

// Settings describe lo configurable del módulo.
func (m *Module) Settings() []core.Section { return []core.Section{settingsSection} }

// config es la foto de los settings que usa el módulo.
type config struct {
	subnet       string
	scan         bool
	scanEvery    time.Duration
	offlineAfter time.Duration
	dnsEvery     time.Duration
	adguardURL   string
	adguardUser  string
	historyDays  int
	ouiURL       string
	reverseDNS   bool
	logPresence  bool
}

func (m *Module) loadConfig() config {
	s := m.env.Settings
	c := config{
		subnet:       strings.TrimSpace(store.String(s, "net.subnet", "")),
		scan:         store.Bool(s, "net.scan", true),
		scanEvery:    store.Duration(s, "net.scan_every", 15*time.Minute),
		offlineAfter: store.Duration(s, "net.offline_after", 10*time.Minute),
		dnsEvery:     store.Duration(s, "net.dns_every", time.Minute),
		adguardURL:   strings.TrimRight(strings.TrimSpace(store.String(s, "net.adguard_url", "")), "/"),
		adguardUser:  strings.TrimSpace(store.String(s, "net.adguard_user", "")),
		historyDays:  store.Int(s, "net.history_days", 30),
		ouiURL:       strings.TrimSpace(store.String(s, "net.oui_url", DefaultOUIURL)),
		reverseDNS:   store.Bool(s, "net.reverse_dns", true),
		logPresence:  store.Bool(s, "net.log_presence", true),
	}
	if c.scanEvery < time.Minute {
		c.scanEvery = time.Minute
	}
	if c.offlineAfter < time.Minute {
		c.offlineAfter = time.Minute
	}
	if c.dnsEvery < 15*time.Second {
		c.dnsEvery = 15 * time.Second
	}
	if c.historyDays < 1 {
		c.historyDays = 30
	}
	return c
}

func (m *Module) adguardPassword() string {
	if m.env.Settings == nil || m.env.Settings.Secret == nil {
		return ""
	}
	p, _ := m.env.Settings.Secret("net.adguard_password")
	return p
}
