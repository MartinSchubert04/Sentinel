package security

// checkDef es lo que la UI muestra de cada chequeo en la pestaña Checks: el título y de dónde
// sale el dato. La lista completa (con qué marca cada uno) está en docs/PLAN.md.
type checkDef struct {
	Title  string
	Source string
}

var checkDefs = map[string]checkDef{
	// Server y agentes (Linux y Windows)
	"listen":    {"Puertos que escuchan", "ss -Htulpn (sin ss, /proc/net/tcp y udp, sin el proceso); en Windows, Get-NetTCPConnection"},
	"ssh":       {"SSH (sshd)", "sshd -T o /etc/ssh/sshd_config + sshd_config.d (en Windows, %ProgramData%\\ssh\\sshd_config)"},
	"firewall":  {"Firewall", "/etc/ufw/ufw.conf, nft list ruleset o iptables -S INPUT; en Windows, Get-NetFirewallProfile"},
	"intrusion": {"fail2ban / CrowdSec", "procesos corriendo (/proc/*/comm) y /var/run/fail2ban/fail2ban.sock"},
	"updates":   {"Actualizaciones", "apt list --upgradable (la caché, sin apt update), /var/lib/update-notifier, apt.conf.d (unattended-upgrades) y /var/run/reboot-required; en Windows, la clave RebootRequired"},
	"kernel":    {"Kernel", "/proc/sys/kernel/osrelease contra los vmlinuz de /boot; en Windows, la build"},
	"users":     {"Usuarios", "/etc/passwd (UID 0) y /etc/shadow (solo si la contraseña está vacía; el hash no se lee ni se guarda)"},
	"files":     {"Archivos sensibles", "permisos (no el contenido) de secrets.json de Sentinel y de los .env de los proyectos de compose"},
	"disk":      {"Discos", "el disco raíz que manda cada host (hosts.live)"},
	"time":      {"Hora sincronizada", "/run/systemd/timesync/synchronized, timedatectl show o chronyc tracking"},
	"defender":  {"Microsoft Defender", "Get-MpComputerStatus"},

	// Docker
	"docker_privileged": {"Containers privileged", "API de Docker: HostConfig.Privileged"},
	"docker_sock":       {"docker.sock montado", "API de Docker: Mounts (sin un socket-proxy delante)"},
	"docker_net":        {"Red host y capabilities", "API de Docker: HostConfig.NetworkMode y CapAdd"},
	"docker_root":       {"Containers como root", "API de Docker: Config.User"},
	"docker_images":     {"Imágenes :latest viejas", "API de Docker: fecha de la imagen local (/images/json)"},
	"docker_health":     {"Restart policy y healthcheck", "API de Docker: HostConfig.RestartPolicy y State.Health"},
	"docker_ports":      {"Puertos sensibles publicados", "API de Docker: puertos publicados en 0.0.0.0 de bases de datos y paneles de admin"},
	"docker_cves":       {"CVEs de las imágenes", "trivy o grype, a pedido (botón Buscar CVEs)"},
	"cve_tool":          {"Escáner de CVEs", "trivy o grype en el PATH del server"},

	// Red
	"net_ports":   {"Puertos riesgosos en la LAN", "último escaneo de puertos de cada equipo (Red, nmap -F)"},
	"net_new":     {"Equipos nuevos", "inventario de Red (primera vez visto)"},
	"net_unknown": {"Equipos desconocidos", "inventario de Red (sin nombre, fabricante ni tipo)"},
	"net_scan":    {"Cobertura del escaneo de puertos", "inventario de Red (qué equipos tienen escaneo de puertos)"},
	"net_router":  {"Admin del router desde internet", "no se puede saber desde adentro de la LAN"},

	// Tailscale
	"ts_keys":   {"Llaves de los nodos", "tailscale status --json (KeyExpiry)"},
	"ts_shared": {"Nodos compartidos", "tailscale status --json (ShareeNode)"},
	"ts_funnel": {"Funnel (público en internet)", "tailscale serve status --json (AllowFunnel)"},
	"ts_serve":  {"Lo que publica tailscale serve", "tailscale serve status --json"},

	// Home Assistant
	"ha_version":      {"Versión de Home Assistant", "módulo Hogar (get_config)"},
	"ha_updates":      {"Updates de Home Assistant", "entidades update.* (módulo Hogar)"},
	"ha_integrations": {"Integraciones con error", "módulo Hogar (config_entries/get)"},
	"ha_users":        {"Usuarios admin", "módulo Hogar (auth/current_user): sin admin no se puede listar a los demás"},

	// Sentinel
	"sentinel_listen": {"Dónde escucha Sentinel", "--listen del server (y los sockets del proceso)"},
	"sentinel_hosts":  {"Nombres permitidos", "setting core.allowed_hosts"},
	"sentinel_login":  {"Login", "Sentinel no tiene login: se mira si se puede entrar desde fuera de localhost, docker0 y Tailscale"},
	"sentinel_agents": {"Versión de los agentes", "versión que manda cada agente (hosts.live) contra la del server"},

	// Agentes
	"agent_report": {"Informe de seguridad del agente", "campo security del push del agente (cada security.every)"},
}

// catTitle es el nombre de cada categoría (para los títulos de los avisos).
var catTitle = map[string]string{
	catServer: "Server", catDocker: "Docker", catNet: "Red", catTailscale: "Tailscale",
	catHome: "Home Assistant", catSentinel: "Sentinel", catAgents: "Agentes",
}
