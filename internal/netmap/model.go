package netmap

// Formas del contrato HTTP y de los topics (docs/PLAN.md). Tiempos en epoch milisegundos.

// Tipos de dispositivo. "other" = no se pudo saber.
const (
	KindRouter    = "router"
	KindPC        = "pc"
	KindLaptop    = "laptop"
	KindPhone     = "phone"
	KindTV        = "tv"
	KindConsole   = "console"
	KindIoT       = "iot"
	KindCamera    = "camera"
	KindPrinter   = "printer"
	KindServer    = "server"
	KindRaspberry = "raspberry"
	KindOther     = "other"
)

// Kinds es la lista de tipos válidos, en el orden en que se muestran.
var Kinds = []string{KindRouter, KindServer, KindRaspberry, KindPC, KindLaptop, KindPhone, KindTV,
	KindConsole, KindIoT, KindCamera, KindPrinter, KindOther}

// Device es un equipo de la red: la unión de todo lo que se sabe de él.
type Device struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`      // el que se muestra: el del usuario o el automático
	AutoName  string    `json:"auto_name"` // el que sale de las fuentes
	NameFrom  string    `json:"name_from"` // user | sentinel | ha | adguard | tailscale | dns | vendor | ip
	Kind      string    `json:"kind"`      // el que se muestra
	AutoKind  string    `json:"auto_kind"`
	KindWhy   string    `json:"kind_why"` // por qué se eligió el tipo automático, en castellano
	MAC       string    `json:"mac,omitempty"`
	MACs      []string  `json:"macs"`                 // todas sus MACs: la principal primero y las de otras interfaces
	RandomMAC bool      `json:"random_mac,omitempty"` // MAC privada (bit de administración local)
	IP        string    `json:"ip,omitempty"`
	IPs       []string  `json:"ips"`
	Vendor    string    `json:"vendor,omitempty"`
	Hostname  string    `json:"hostname,omitempty"`
	Net       string    `json:"net"` // lan | tailscale
	Online    bool      `json:"online"`
	FirstSeen int64     `json:"first_seen"`
	LastSeen  int64     `json:"last_seen"` // 0 = ninguna fuente lo vio desde que Sentinel mira la red
	Sources   []string  `json:"sources"`   // neigh | nmap | ha | adguard | tailscale | sentinel | self
	Gateway   bool      `json:"gateway,omitempty"`
	Self      bool      `json:"self,omitempty"` // el server donde corre Sentinel
	HostID    string    `json:"host_id,omitempty"`
	Tailscale *TSPeer   `json:"tailscale,omitempty"`
	HA        *HAInfo   `json:"ha,omitempty"`
	Ports     []Port    `json:"ports"`
	PortsAt   int64     `json:"ports_at,omitempty"`
	Override  *Override `json:"override,omitempty"`
	DNS       *DNSCount `json:"dns,omitempty"` // últimas 24 h, si hay AdGuard

	hostOS, hostArch string // del agente de Sentinel, para el tipo
	// signal es la última señal de presencia (para Online). LastSeen también toma pistas que no
	// dicen que esté ahora, como el last_changed de un device_tracker en not_home.
	signal int64
}

// Override es lo que corrigió el usuario. Vacío = automático.
type Override struct {
	Name string `json:"name,omitempty"`
	Kind string `json:"kind,omitempty"`
}

// TSPeer es lo que dice `tailscale status --json` de un equipo del tailnet.
type TSPeer struct {
	ID             string   `json:"id"`
	HostName       string   `json:"host_name"`
	DNSName        string   `json:"dns_name,omitempty"`
	OS             string   `json:"os,omitempty"`
	IPs            []string `json:"ips"`
	Online         bool     `json:"online"`
	ExitNode       bool     `json:"exit_node,omitempty"`        // es el exit node que usa el server
	ExitNodeOption bool     `json:"exit_node_option,omitempty"` // se ofrece como exit node
	RxBytes        int64    `json:"rx_bytes"`
	TxBytes        int64    `json:"tx_bytes"`
	Relay          string   `json:"relay,omitempty"`
	Direct         bool     `json:"direct,omitempty"` // conexión directa (no por DERP)
	LastSeen       int64    `json:"last_seen,omitempty"`
	Self           bool     `json:"self,omitempty"`
}

// HAInfo es el device_tracker de Home Assistant (integración del router).
type HAInfo struct {
	EntityID   string         `json:"entity_id"`
	Name       string         `json:"name"`
	State      string         `json:"state"` // home | not_home | ...
	SourceType string         `json:"source_type,omitempty"`
	Attrs      map[string]any `json:"attrs,omitempty"` // connection, band, signal, up_speed, down_speed...
	Changed    int64          `json:"changed,omitempty"`
}

// Port es un puerto abierto según el último escaneo a pedido.
type Port struct {
	Port    int    `json:"port"`
	Proto   string `json:"proto"`
	Service string `json:"service,omitempty"`
}

// DNSCount son consultas y bloqueadas.
type DNSCount struct {
	Queries int `json:"queries"`
	Blocked int `json:"blocked"`
}

// ---------- estado ----------

// Status es GET /api/net/status: qué fuentes andan y con qué permisos.
type Status struct {
	Subnet     string       `json:"subnet"`            // la que se escanea
	SubnetAuto bool         `json:"subnet_auto"`       // sale de la interfaz principal
	Iface      string       `json:"iface,omitempty"`   // interfaz principal
	Gateway    string       `json:"gateway,omitempty"` // IP del router
	Root       bool         `json:"root"`
	Devices    int          `json:"devices"`
	Online     int          `json:"online"`
	Sources    []SourceInfo `json:"sources"`
	Scan       ScanInfo     `json:"scan"`
	OUI        OUIInfo      `json:"oui"`
	AdGuard    AdGuardInfo  `json:"adguard"`
}

// SourceInfo es una fuente del inventario o de las conexiones.
type SourceInfo struct {
	ID     string `json:"id"` // neigh | nmap | ha | adguard | tailscale | sentinel | conntrack
	Label  string `json:"label"`
	OK     bool   `json:"ok"`
	Count  int    `json:"count"`            // cuántos equipos o conexiones aportó la última vez
	Detail string `json:"detail,omitempty"` // qué falta o qué pasó, en castellano
	LastAt int64  `json:"last_at,omitempty"`
}

// ScanInfo es el escaneo periódico con nmap -sn.
type ScanInfo struct {
	Available bool   `json:"available"` // nmap instalado
	Enabled   bool   `json:"enabled"`
	Every     int    `json:"every"` // segundos
	Running   bool   `json:"running"`
	LastAt    int64  `json:"last_at,omitempty"`
	LastFound int    `json:"last_found"`
	LastTook  int64  `json:"last_took_ms,omitempty"`
	NextAt    int64  `json:"next_at,omitempty"`
	Error     string `json:"error,omitempty"`
}

// OUIInfo es la base de fabricantes.
type OUIInfo struct {
	State   string `json:"state"`  // ready | downloading | missing | error
	Source  string `json:"source"` // ieee | nmap | ""
	Entries int    `json:"entries"`
	Error   string `json:"error,omitempty"`
}

// AdGuardInfo es la conexión con AdGuard Home.
type AdGuardInfo struct {
	Configured bool   `json:"configured"`
	State      string `json:"state"` // unconfigured | ok | auth_invalid | error
	Error      string `json:"error,omitempty"`
	URL        string `json:"url"`
	Version    string `json:"version,omitempty"`
	LastAt     int64  `json:"last_at,omitempty"`
}

// ---------- detalle ----------

// DeviceDetail es GET /api/net/device/{id}.
type DeviceDetail struct {
	Device     Device         `json:"device"`
	Presence   []PresenceHour `json:"presence"`  // últimos 7 días, por hora
	DNSHours   []DNSHour      `json:"dns_hours"` // últimas 24 h, por hora
	Queries    []Query        `json:"queries"`   // las últimas de AdGuard (vacío sin AdGuard)
	TopDomains []DomainCount  `json:"top_domains"`
	TopBlocked []DomainCount  `json:"top_blocked"`
	DNSError   string         `json:"dns_error,omitempty"`
	DNSFrom    int64          `json:"dns_from,omitempty"` // desde cuándo cubren dns_hours (si es menos de 24 h)
	Conns      []Conn         `json:"conns"`              // conexiones vivas que pasan por el server
}

// PresenceHour: t es el comienzo de la hora; online es la fracción (0..1) de la hora en que
// estuvo conectado. Las horas sin registro no vienen.
type PresenceHour struct {
	T      int64   `json:"t"`
	Online float64 `json:"online"`
}

// DNSHour son las consultas de una hora (t = comienzo).
type DNSHour struct {
	T       int64 `json:"t"`
	Queries int   `json:"queries"`
	Blocked int   `json:"blocked"`
}

// Query es una consulta del querylog de AdGuard.
type Query struct {
	T        int64   `json:"t"`
	Domain   string  `json:"domain"`
	Type     string  `json:"type"`
	Client   string  `json:"client"`
	DeviceID string  `json:"device_id,omitempty"`
	Blocked  bool    `json:"blocked"`
	Reason   string  `json:"reason"`
	Answer   string  `json:"answer,omitempty"` // primera IP o nombre de la respuesta
	Ms       float64 `json:"ms"`
	Cached   bool    `json:"cached,omitempty"`
}

// DomainCount es un dominio y cuántas veces.
type DomainCount struct {
	Domain string `json:"domain"`
	N      int    `json:"n"`
}

// ClientCount es un cliente de AdGuard y cuántas consultas hizo.
type ClientCount struct {
	IP       string `json:"ip"`
	Name     string `json:"name,omitempty"`
	DeviceID string `json:"device_id,omitempty"`
	N        int    `json:"n"`
}

// DNSReport es GET /api/net/dns?device=.
type DNSReport struct {
	AdGuard    AdGuardInfo   `json:"adguard"`
	Period     string        `json:"period,omitempty"` // lo que cubren los top ("24 horas", "7 días", "últimas consultas")
	Queries    int           `json:"queries"`          // en las últimas 24 h (o desde from)
	Blocked    int           `json:"blocked"`
	From       int64         `json:"from,omitempty"`       // comienzo de lo que cubren queries, blocked y hours
	HoursFrom  string        `json:"hours_from,omitempty"` // adguard (sus estadísticas) | sentinel (lo leído del registro)
	TopDomains []DomainCount `json:"top_domains"`
	TopBlocked []DomainCount `json:"top_blocked"`
	TopClients []ClientCount `json:"top_clients"`
	Hours      []DNSHour     `json:"hours"`  // últimas 24 h, por hora
	Recent     []Query       `json:"recent"` // las últimas consultas (lo ya leído del registro)
	Error      string        `json:"error,omitempty"`
}

// ---------- conexiones ----------

// Endpoint es un lado de una conexión.
type Endpoint struct {
	IP   string `json:"ip"`
	Port int    `json:"port,omitempty"`
	// Kind: device (de la LAN o el tailnet) | server (el server mismo) | container | process |
	// internet | other
	Kind     string `json:"kind"`
	DeviceID string `json:"device_id,omitempty"`
	Name     string `json:"name,omitempty"` // dispositivo, contenedor, proceso o dominio
	// NameFrom dice de dónde salió el nombre de una IP de internet: adguard | dns.
	NameFrom string `json:"name_from,omitempty"`
}

// Conn es una conexión de nf_conntrack. Src es quien la abrió.
type Conn struct {
	Proto     string   `json:"proto"` // tcp | udp | icmp | ...
	State     string   `json:"state,omitempty"`
	Src       Endpoint `json:"src"`
	Dst       Endpoint `json:"dst"`
	BytesOut  int64    `json:"bytes_out"` // de src a dst (0 sin cuentas)
	BytesIn   int64    `json:"bytes_in"`
	PktsOut   int64    `json:"pkts_out"`
	PktsIn    int64    `json:"pkts_in"`
	Rate      *float64 `json:"rate"`          // bytes/s en los dos sentidos desde la lectura anterior; null = primera lectura o sin cuentas
	NAT       bool     `json:"nat,omitempty"` // la respuesta viene de otra IP (DNAT a un contenedor o masquerade)
	Assured   bool     `json:"assured,omitempty"`
	Unreplied bool     `json:"unreplied,omitempty"`
}

// Flow es un grupo de conexiones de un mismo origen a un mismo destino (para el diagrama).
type Flow struct {
	Src   Endpoint `json:"src"` // sin puerto
	Dst   Endpoint `json:"dst"` // sin IP si es un nombre; Port = el más usado
	Conns int      `json:"conns"`
	Bytes int64    `json:"bytes"` // total acumulado de las conexiones vivas
	Rate  *float64 `json:"rate"`  // suma de rate (null si ninguna tiene)
}

// ConnSnapshot es GET /api/net/connections y el topic net.conns.
type ConnSnapshot struct {
	TS        int64          `json:"ts"`
	Available bool           `json:"available"`
	Error     string         `json:"error,omitempty"`
	Acct      bool           `json:"acct"`  // el kernel cuenta bytes y paquetes (nf_conntrack_acct)
	Total     int            `json:"total"` // conexiones en la tabla
	Max       int            `json:"max,omitempty"`
	Conns     []Conn         `json:"conns"` // las 300 con más tráfico (o más nuevas)
	Flows     []Flow         `json:"flows"` // los 40 grupos más grandes
	ByProto   map[string]int `json:"by_proto"`
}

// ---------- mapa ----------

// MapNode es un nodo del mapa de la red.
type MapNode struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // internet | tailnet | router | server | container | <tipo de dispositivo>
	Name     string `json:"name"`
	DeviceID string `json:"device_id,omitempty"`
	Online   bool   `json:"online"`
	IP       string `json:"ip,omitempty"`
	Group    string `json:"group"` // internet | lan | server | tailnet
	// Contenedores: el proyecto de compose y el servicio (labels com.docker.compose.*).
	Project string `json:"project,omitempty"`
	Service string `json:"service,omitempty"`
}

// MapEdge une dos nodos.
type MapEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Kind  string `json:"kind"`            // uplink | lan | wifi | wired | container | tailnet
	Label string `json:"label,omitempty"` // 2.4 GHz, 5 GHz, cable...
}

// NetMap es GET /api/net/map.
type NetMap struct {
	Nodes []MapNode `json:"nodes"`
	Edges []MapEdge `json:"edges"`
}
