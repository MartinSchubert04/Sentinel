package core

// Protocolo entre un agente y el server (POST /api/hosts/push). El server también se mide
// a sí mismo con el mismo código del agente, en proceso, y entra por el mismo camino.

// AgentPayload es lo que manda un agente en cada push.
type AgentPayload struct {
	ID       string      `json:"id"` // id del equipo: "server", "hub", "main"...
	Hostname string      `json:"hostname"`
	OS       string      `json:"os"`   // linux, windows
	Arch     string      `json:"arch"` // amd64, arm64
	Version  string      `json:"version"`
	TS       int64       `json:"ts"` // epoch en segundos
	Metrics  HostMetrics `json:"metrics"`
	Detail   *HostDetail `json:"detail,omitempty"` // solo si el server lo pidió
	Logs     []LogLine   `json:"logs,omitempty"`
	// Security: hechos de seguridad (security.go), solo si el server los pidió. Un agente
	// viejo no lo manda.
	Security *SecurityFacts `json:"security,omitempty"`
	// SelfUpdate: el agente se puede actualizar solo cuando el server se lo pide
	// (AgentResponse.Update). nil en un agente viejo; false si le falta el camino (en Linux,
	// las units sentinel-agent-update.path y .service, que instala `sentinel agent update`).
	SelfUpdate *bool `json:"self_update,omitempty"`
	// UpdateError: por qué falló el último AgentResponse.Update (vacío si no falló o no hubo).
	UpdateError string `json:"update_error,omitempty"`
}

// AgentResponse le dice al agente cómo seguir.
type AgentResponse struct {
	Interval int  `json:"interval"` // segundos hasta el próximo push
	Detail   bool `json:"detail"`   // mandar HostDetail (alguien mira el equipo en la UI)
	Logs     bool `json:"logs"`     // mandar logs
	// Security: juntar y mandar los hechos de seguridad en el próximo push (cada
	// security.every o con un escaneo a pedido). Un server viejo no lo manda.
	Security bool `json:"security,omitempty"`
	// Update: versión (X.Y.Z) a la que se tiene que actualizar el agente, bajándola de la
	// release de GitHub de esa versión. Se repite en cada respuesta hasta que el agente vuelve
	// con esa versión o el pedido vence. Un agente viejo lo ignora.
	Update string `json:"update,omitempty"`
}

// HostMetrics es el resumen barato que va en cada push. Punteros nil = no se puede medir.
type HostMetrics struct {
	CPU        float64     `json:"cpu"` // % de uso total
	Load1      float64     `json:"load1"`
	RAMUsed    uint64      `json:"ram_used"`
	RAMTotal   uint64      `json:"ram_total"`
	SwapUsed   uint64      `json:"swap_used"`
	SwapTotal  uint64      `json:"swap_total"`
	TempC      *float64    `json:"temp_c,omitempty"` // CPU / SoC
	NetRX      float64     `json:"net_rx"`           // bytes/s
	NetTX      float64     `json:"net_tx"`
	DiskUsed   uint64      `json:"disk_used"` // sistema de archivos raíz
	DiskTotal  uint64      `json:"disk_total"`
	Uptime     int64       `json:"uptime"` // segundos
	CPUW       *float64    `json:"cpu_w,omitempty"`
	GPU        *GPUMetrics `json:"gpu,omitempty"`
	Containers int         `json:"containers"` // corriendo
	FanRPM     *float64    `json:"fan_rpm,omitempty"`
}

type GPUMetrics struct {
	Name     string   `json:"name"`
	Util     float64  `json:"util"`
	TempC    float64  `json:"temp_c"`
	MemUsed  uint64   `json:"mem_used"`
	MemTotal uint64   `json:"mem_total"`
	PowerW   float64  `json:"power_w"`
	FanPct   *float64 `json:"fan_pct,omitempty"`
}

// HostDetail es lo caro: solo cuando alguien mira el equipo.
type HostDetail struct {
	CPUName    string            `json:"cpu_name"`
	Cores      []float64         `json:"cores"`         // % por núcleo
	RAM        map[string]uint64 `json:"ram,omitempty"` // desglose: so, otros, contenedores, cache...
	Disks      []Disk            `json:"disks"`
	Sensors    []Sensor          `json:"sensors"`
	Procs      []Proc            `json:"procs"` // los que más usan, ordenados por CPU
	Containers []Container       `json:"containers"`
	Ifaces     []Iface           `json:"ifaces"`
}

type Disk struct {
	Mount string `json:"mount"`
	Dev   string `json:"dev"`
	FS    string `json:"fs"`
	Used  uint64 `json:"used"`
	Total uint64 `json:"total"`
	// Lectura y escritura en bytes/s.
	Read  float64 `json:"read"`
	Write float64 `json:"write"`
}

type Sensor struct {
	Name  string  `json:"name"`
	Kind  string  `json:"kind"` // temp, fan, power, voltage
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
}

type Proc struct {
	PID  int     `json:"pid"`
	Name string  `json:"name"`
	CPU  float64 `json:"cpu"` // % de una CPU entera = 100
	RSS  uint64  `json:"rss"`
	// Container: si el proceso es de un contenedor, su nombre.
	Container string `json:"container,omitempty"`
}

type Container struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Image  string  `json:"image"`
	State  string  `json:"state"`  // running, exited, restarting...
	Health string  `json:"health"` // healthy, unhealthy, starting, ""
	CPU    float64 `json:"cpu"`
	Mem    uint64  `json:"mem"`
	NetRX  float64 `json:"net_rx"`
	NetTX  float64 `json:"net_tx"`
	Uptime int64   `json:"uptime"`
}

type Iface struct {
	Name string   `json:"name"`
	Up   bool     `json:"up"`
	RX   float64  `json:"rx"` // bytes/s
	TX   float64  `json:"tx"`
	IPs  []string `json:"ips,omitempty"`
}
