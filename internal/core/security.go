package core

// Hechos de seguridad de un equipo: lo que junta internal/secfacts (en el server y en cada
// agente, solo de lectura) y lo que analiza el módulo security. Viajan en
// AgentPayload.Security solo cuando el server los pide (AgentResponse.Security), cada
// security.every: un agente viejo no manda el campo y no se rompe nada.
//
// Nunca llevan secretos: de /etc/shadow solo si el campo está vacío o bloqueado (sin el
// hash), y de los archivos sensibles solo la ruta y los permisos (sin el contenido).

// SecurityFacts es lo que se sabe de la seguridad de un equipo. Punteros nil = no se miró
// (no aplica en ese sistema); Errors dice por qué no se pudo mirar algo que sí aplica.
type SecurityFacts struct {
	TS     int64             `json:"ts"` // epoch en segundos
	OS     string            `json:"os"`
	Errors map[string]string `json:"errors,omitempty"` // check -> por qué no se pudo mirar

	Listen    []ListenSock    `json:"listen,omitempty"`
	ListenSrc string          `json:"listen_src,omitempty"` // ss | proc | powershell
	SSH       *SSHFacts       `json:"ssh,omitempty"`
	Firewall  *FirewallFacts  `json:"firewall,omitempty"`
	Intrusion *IntrusionFacts `json:"intrusion,omitempty"`
	Updates   *UpdateFacts    `json:"updates,omitempty"`
	Kernel    *KernelFacts    `json:"kernel,omitempty"`
	Users     *UserFacts      `json:"users,omitempty"`
	Files     []FilePerm      `json:"files,omitempty"`
	Time      *TimeFacts      `json:"time,omitempty"`
	Defender  *DefenderFacts  `json:"defender,omitempty"`
	Docker    *DockerFacts    `json:"docker,omitempty"`
}

// ListenSock es un socket que espera conexiones (TCP en LISTEN o UDP sin conectar).
type ListenSock struct {
	Proto   string `json:"proto"` // tcp | udp
	Addr    string `json:"addr"`  // 0.0.0.0, ::, 127.0.0.1, una IP del equipo
	Port    int    `json:"port"`
	Process string `json:"process,omitempty"`
	PID     int    `json:"pid,omitempty"`
}

// SSHFacts es la configuración efectiva del servidor SSH. Los valores van como los escribe
// sshd (yes, no, prohibit-password...); "" = no se sabe.
type SSHFacts struct {
	Source          string `json:"source"` // "sshd -T" | "sshd_config"
	Ports           []int  `json:"ports"`
	PasswordAuth    string `json:"password_auth"`
	PermitRootLogin string `json:"permit_root_login"`
	KbdInteractive  string `json:"kbd_interactive"`
	PubkeyAuth      string `json:"pubkey_auth"`
	PermitEmptyPw   string `json:"permit_empty_passwords"`
}

// FirewallFacts: qué firewall hay y si filtra lo que entra.
type FirewallFacts struct {
	Tool        string            `json:"tool"` // ufw | nftables | iptables | windows | none
	Active      bool              `json:"active"`
	InputPolicy string            `json:"input_policy,omitempty"` // drop | reject | accept
	InputRules  int               `json:"input_rules"`
	Profiles    []FirewallProfile `json:"profiles,omitempty"` // Windows: Domain, Private, Public
	Note        string            `json:"note,omitempty"`
}

type FirewallProfile struct {
	Name           string `json:"name"`
	Enabled        bool   `json:"enabled"`
	DefaultInbound string `json:"default_inbound"` // Block | Allow | NotConfigured
}

// IntrusionFacts: fail2ban o CrowdSec corriendo.
type IntrusionFacts struct {
	Fail2ban bool `json:"fail2ban"`
	CrowdSec bool `json:"crowdsec"`
}

// UpdateFacts: actualizaciones pendientes según la caché del gestor de paquetes (no se
// actualiza la caché: es de solo lectura).
type UpdateFacts struct {
	Source         string   `json:"source"`                  // apt | update-notifier | windows
	Known          bool     `json:"known"`                   // Pending y Security valen
	Pending        int      `json:"pending"`                 // paquetes con versión nueva
	Security       int      `json:"security"`                // de esos, de seguridad
	SecurityPkgs   []string `json:"security_pkgs,omitempty"` // hasta 20
	Auto           *bool    `json:"auto,omitempty"`          // unattended-upgrades activo
	RebootRequired bool     `json:"reboot_required"`
	RebootPkgs     []string `json:"reboot_pkgs,omitempty"`
	CacheAge       int64    `json:"cache_age,omitempty"` // s desde el último apt update (0 = no se sabe)
}

// KernelFacts: el kernel que corre y el más nuevo instalado (Windows: la build).
type KernelFacts struct {
	Running string `json:"running"`
	Newest  string `json:"newest,omitempty"`
}

// UserFacts: cuentas raras. Nunca el hash: solo los nombres.
type UserFacts struct {
	ExtraUID0  []string `json:"extra_uid0"`  // UID 0 además de root
	NoPassword []string `json:"no_password"` // con shell de login y la contraseña vacía en /etc/shadow
	Shadow     bool     `json:"shadow"`      // se pudo leer /etc/shadow
}

// FilePerm son los permisos de un archivo sensible (nunca su contenido).
type FilePerm struct {
	Path  string `json:"path"`
	Kind  string `json:"kind"`  // secrets | env
	Mode  string `json:"mode"`  // octal, "0644"
	Other bool   `json:"other"` // lo puede leer cualquier usuario
	Group bool   `json:"group"` // lo puede leer el grupo
}

// TimeFacts: si la hora está sincronizada.
type TimeFacts struct {
	Source string `json:"source"` // timedatectl | chronyc
	Synced bool   `json:"synced"`
	Detail string `json:"detail,omitempty"`
}

// DefenderFacts: Microsoft Defender en Windows.
type DefenderFacts struct {
	Enabled      bool `json:"enabled"`
	RealTime     bool `json:"real_time"`
	SignatureAge int  `json:"signature_age"` // días
}

// DockerFacts son los containers del equipo vistos por el socket de Docker.
type DockerFacts struct {
	Containers []DockerContainer `json:"containers"`
}

type DockerContainer struct {
	Name         string       `json:"name"`
	Image        string       `json:"image"`
	ImageCreated int64        `json:"image_created,omitempty"` // epoch s de la imagen local
	State        string       `json:"state"`
	Health       string       `json:"health,omitempty"`
	Privileged   bool         `json:"privileged,omitempty"`
	NetworkMode  string       `json:"network_mode,omitempty"`
	CapAdd       []string     `json:"cap_add,omitempty"`
	User         string       `json:"user,omitempty"`
	Restart      string       `json:"restart,omitempty"`
	DockerSock   bool         `json:"docker_sock,omitempty"` // monta /var/run/docker.sock
	SockRO       bool         `json:"sock_ro,omitempty"`
	Ports        []DockerPort `json:"ports,omitempty"`
	Project      string       `json:"project,omitempty"`
	WorkingDir   string       `json:"working_dir,omitempty"` // del proyecto de compose
}

type DockerPort struct {
	IP      string `json:"ip"` // "" o 0.0.0.0 o :: = todas
	Port    int    `json:"port"`
	Private int    `json:"private"`
	Proto   string `json:"proto"`
}

// HomeFacts es lo que el módulo home sabe de Home Assistant y le sirve a security
// (Hooks.HomeSecurity). Solo lo que puede ver un usuario sin administrador.
type HomeFacts struct {
	Configured bool              `json:"configured"`
	Connected  bool              `json:"connected"`
	Version    string            `json:"version,omitempty"`
	UserName   string            `json:"user_name,omitempty"`
	IsAdmin    bool              `json:"is_admin"`
	IsOwner    bool              `json:"is_owner"`
	Updates    []HomeUpdate      `json:"updates"`
	Failed     []HomeIntegration `json:"failed"`
}

// HomeUpdate es una entidad update.* de HA.
type HomeUpdate struct {
	EntityID  string `json:"entity_id"`
	Name      string `json:"name"`
	On        bool   `json:"on"` // hay versión nueva
	Installed string `json:"installed,omitempty"`
	Latest    string `json:"latest,omitempty"`
	Skipped   bool   `json:"skipped,omitempty"`
}

// HomeIntegration es una integración que no arrancó.
type HomeIntegration struct {
	Domain string `json:"domain"`
	Name   string `json:"name"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}
