package apps

// App es una app viva del server, tal como la ve la UI (GET /api/apps).
type App struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Desc   string   `json:"desc"`   // ≤ 5 palabras, un renglón; "" si no se sabe
	Icon   *string  `json:"icon"`   // /api/apps/icon/<id>?v=..., o null (la UI dibuja la inicial)
	URL    string   `json:"url"`    // link para abrirla por el tailnet; "" = solo local
	Kind   string   `json:"kind"`   // docker | service (unidad de systemd) | process
	Web    bool     `json:"web"`    // false: servicio sin web (MQTT, DNS, iperf...)
	State  string   `json:"state"`  // running | stopped | unhealthy | restarting
	Since  int64    `json:"since"`  // arranque (epoch en segundos); 0 si no se sabe
	Uptime int64    `json:"uptime"` // segundos desde el arranque
	CPU    *float64 `json:"cpu"`    // % del total del equipo (todas las partes); null si no se puede medir
	RAM    *uint64  `json:"ram"`    // bytes (todas las partes)
	Ports  []Port   `json:"ports"`
	Title  string   `json:"title,omitempty"` // <title> de la página, si es web

	Container string `json:"container,omitempty"` // contenedor principal
	Image     string `json:"image,omitempty"`
	Project   string `json:"project,omitempty"` // proyecto de compose
	Unit      string `json:"unit,omitempty"`    // unidad de systemd
	Pid       int    `json:"pid,omitempty"`
	Parts     []Part `json:"parts,omitempty"` // contenedores que forman la app (el principal primero)

	Hidden   bool      `json:"hidden"`
	Override *Override `json:"override,omitempty"` // lo que cargó el usuario, si cargó algo
	Auto     AutoInfo  `json:"auto"`               // lo detectado, para mostrar al editar

	// internos
	iconCands []iconCand
	iconKey   string
	cgroups   []string
}

// AutoInfo es lo que Sentinel detectó solo, antes de aplicar el override.
type AutoInfo struct {
	Name string `json:"name"`
	Desc string `json:"desc"`
	URL  string `json:"url"`
}

// Port es un puerto donde escucha la app.
type Port struct {
	Port      int    `json:"port"`
	Proto     string `json:"proto"`            // tcp | udp
	Scope     string `json:"scope"`            // all (todas las interfaces) | local (127.0.0.1) | ip (una dirección puntual)
	Target    int    `json:"target,omitempty"` // puerto dentro del contenedor
	Web       bool   `json:"web"`
	TLS       bool   `json:"tls,omitempty"`
	URL       string `json:"url,omitempty"` // link por el tailnet a este puerto
	Container string `json:"container,omitempty"`

	addrs []string // direcciones donde escucha (para probar)
}

// Part es un contenedor de una app de compose.
type Part struct {
	Name    string   `json:"name"` // nombre del contenedor
	Service string   `json:"service,omitempty"`
	Image   string   `json:"image"`
	State   string   `json:"state"`
	Health  string   `json:"health,omitempty"`
	Main    bool     `json:"main,omitempty"`
	Since   int64    `json:"since"`
	CPU     *float64 `json:"cpu"`
	RAM     *uint64  `json:"ram"`

	pid     int
	oneShot bool
}

// Override es lo que el usuario cambia a mano desde la UI. "" = sin cambio.
type Override struct {
	Name   string `json:"name,omitempty"`
	Desc   string `json:"desc,omitempty"`
	Icon   string `json:"icon,omitempty"` // slug de dashboard-icons o URL de una imagen
	URL    string `json:"url,omitempty"`
	Hidden bool   `json:"hidden,omitempty"`
}

func (o *Override) empty() bool { return o == nil || *o == Override{} }
