package apps

import "strings"

// known describe una app pública conocida: nombre lindo, descripción corta (≤ 5 palabras)
// y el slug de su logo en dashboard-icons (https://github.com/homarr-labs/dashboard-icons).
type known struct {
	Name string
	Desc string
	Icon string
}

// knownImages se busca por el último tramo del nombre de la imagen, sin registro ni tag
// ("ghcr.io/home-assistant/home-assistant:stable" → "home-assistant"), y si no aparece,
// por "dueño/nombre". Solo imágenes públicas populares de self-hosting.
var knownImages = map[string]known{
	// Hogar y automatización
	"home-assistant":       {"Home Assistant", "Automatización del hogar", "home-assistant"},
	"homeassistant":        {"Home Assistant", "Automatización del hogar", "home-assistant"},
	"esphome":              {"ESPHome", "Firmware para placas ESP", "esphome"},
	"eclipse-mosquitto":    {"Mosquitto", "Broker MQTT", "mosquitto"},
	"mosquitto":            {"Mosquitto", "Broker MQTT", "mosquitto"},
	"zigbee2mqtt":          {"Zigbee2MQTT", "Puente Zigbee a MQTT", "zigbee2mqtt"},
	"node-red":             {"Node-RED", "Flujos de automatización", "node-red"},
	"homebridge":           {"Homebridge", "Puente a HomeKit", "homebridge"},
	"scrypted":             {"Scrypted", "Cámaras para HomeKit", "scrypted"},
	"frigate":              {"Frigate", "NVR con detección", "frigate"},
	"piper":                {"Piper", "Texto a voz local", "rhasspy"},
	"wyoming-piper":        {"Piper", "Texto a voz local", "rhasspy"},
	"faster-whisper":       {"Whisper", "Voz a texto local", "rhasspy"},
	"wyoming-whisper":      {"Whisper", "Voz a texto local", "rhasspy"},
	"whisper":              {"Whisper", "Voz a texto local", "rhasspy"},
	"openwakeword":         {"openWakeWord", "Detección de palabra clave", "rhasspy"},
	"wyoming-openwakeword": {"openWakeWord", "Detección de palabra clave", "rhasspy"},
	"motioneye":            {"motionEye", "Cámaras de vigilancia", "motioneye"},
	"octoprint":            {"OctoPrint", "Control de impresora 3D", "octoprint"},
	"mainsail":             {"Mainsail", "Control de impresora 3D", "mainsail"},
	"fluidd":               {"Fluidd", "Control de impresora 3D", "fluidd"},

	// Red y DNS
	"adguardhome":               {"AdGuard Home", "Bloqueo de anuncios por DNS", "adguard-home"},
	"adguard-home":              {"AdGuard Home", "Bloqueo de anuncios por DNS", "adguard-home"},
	"pihole":                    {"Pi-hole", "Bloqueo de anuncios por DNS", "pi-hole"},
	"pi-hole":                   {"Pi-hole", "Bloqueo de anuncios por DNS", "pi-hole"},
	"nginx-proxy-manager":       {"Nginx Proxy Manager", "Proxy inverso con certificados", "nginx-proxy-manager"},
	"traefik":                   {"Traefik", "Proxy inverso", "traefik"},
	"caddy":                     {"Caddy", "Servidor web y proxy", "caddy"},
	"nginx":                     {"nginx", "Servidor web", "nginx"},
	"httpd":                     {"Apache", "Servidor web", "apache"},
	"wg-easy":                   {"WireGuard Easy", "VPN WireGuard", "wireguard"},
	"wireguard":                 {"WireGuard", "VPN", "wireguard"},
	"headscale":                 {"Headscale", "Servidor de control Tailscale", "headscale"},
	"cloudflared":               {"Cloudflare Tunnel", "Túnel a Cloudflare", "cloudflare"},
	"unifi-network-application": {"UniFi", "Controlador de red UniFi", "unifi"},
	"speedtest-tracker":         {"Speedtest Tracker", "Historial de velocidad", "speedtest-tracker"},
	"openspeedtest":             {"OpenSpeedTest", "Prueba de velocidad", "openspeedtest"},
	"librespeed":                {"LibreSpeed", "Prueba de velocidad", "librespeed"},

	// Monitoreo y logs
	"dozzle":             {"Dozzle", "Logs de contenedores", "dozzle"},
	"beszel":             {"Beszel", "Monitor de equipos", "beszel"},
	"beszel-agent":       {"Beszel Agent", "Agente de Beszel", "beszel"},
	"glances":            {"Glances", "Monitor del sistema", "glances"},
	"netdata":            {"Netdata", "Monitor del sistema", "netdata"},
	"uptime-kuma":        {"Uptime Kuma", "Monitor de disponibilidad", "uptime-kuma"},
	"gatus":              {"Gatus", "Monitor de disponibilidad", "gatus"},
	"healthchecks":       {"Healthchecks", "Monitor de tareas programadas", "healthchecks"},
	"grafana":            {"Grafana", "Paneles de métricas", "grafana"},
	"prometheus":         {"Prometheus", "Base de métricas", "prometheus"},
	"influxdb":           {"InfluxDB", "Base de series temporales", "influxdb"},
	"loki":               {"Loki", "Base de logs", "loki"},
	"alertmanager":       {"Alertmanager", "Alertas de Prometheus", "alertmanager"},
	"cadvisor":           {"cAdvisor", "Métricas de contenedores", "cadvisor"},
	"scrutiny":           {"Scrutiny", "Salud de discos", "scrutiny"},
	"portainer-ce":       {"Portainer", "Gestión de contenedores", "portainer"},
	"portainer":          {"Portainer", "Gestión de contenedores", "portainer"},
	"watchtower":         {"Watchtower", "Actualiza contenedores", "watchtower"},
	"ntfy":               {"ntfy", "Notificaciones push", "ntfy"},
	"gotify":             {"Gotify", "Notificaciones push", "gotify"},
	"changedetection.io": {"changedetection.io", "Avisa cambios en páginas", "changedetection"},

	// Paneles
	"dashy":    {"Dashy", "Panel de inicio", "dashy"},
	"homepage": {"Homepage", "Panel de inicio", "homepage"},
	"homarr":   {"Homarr", "Panel de inicio", "homarr"},
	"heimdall": {"Heimdall", "Panel de inicio", "heimdall"},

	// Backups, archivos y sincronización
	"kopia":         {"Kopia", "Backups cifrados", "kopia"},
	"duplicati":     {"Duplicati", "Backups", "duplicati"},
	"syncthing":     {"Syncthing", "Sincronización de archivos", "syncthing"},
	"nextcloud":     {"Nextcloud", "Nube personal", "nextcloud"},
	"filebrowser":   {"File Browser", "Explorador de archivos web", "filebrowser"},
	"seafile-mc":    {"Seafile", "Nube de archivos", "seafile"},
	"minio":         {"MinIO", "Almacenamiento S3", "minio"},
	"sftpgo":        {"SFTPGo", "Servidor SFTP", "sftpgo"},
	"immich-server": {"Immich", "Fotos y videos", "immich"},
	"photoprism":    {"PhotoPrism", "Fotos", "photoprism"},

	// Multimedia
	"jellyfin":        {"Jellyfin", "Servidor multimedia", "jellyfin"},
	"plex":            {"Plex", "Servidor multimedia", "plex"},
	"pms-docker":      {"Plex", "Servidor multimedia", "plex"},
	"emby":            {"Emby", "Servidor multimedia", "emby"},
	"embyserver":      {"Emby", "Servidor multimedia", "emby"},
	"sonarr":          {"Sonarr", "Gestor de series", "sonarr"},
	"radarr":          {"Radarr", "Gestor de películas", "radarr"},
	"lidarr":          {"Lidarr", "Gestor de música", "lidarr"},
	"readarr":         {"Readarr", "Gestor de libros", "readarr"},
	"prowlarr":        {"Prowlarr", "Gestor de indexadores", "prowlarr"},
	"bazarr":          {"Bazarr", "Gestor de subtítulos", "bazarr"},
	"overseerr":       {"Overseerr", "Pedidos de películas y series", "overseerr"},
	"jellyseerr":      {"Jellyseerr", "Pedidos de películas y series", "jellyseerr"},
	"tautulli":        {"Tautulli", "Estadísticas de Plex", "tautulli"},
	"qbittorrent":     {"qBittorrent", "Cliente de torrents", "qbittorrent"},
	"qbittorrent-nox": {"qBittorrent", "Cliente de torrents", "qbittorrent"},
	"transmission":    {"Transmission", "Cliente de torrents", "transmission"},
	"deluge":          {"Deluge", "Cliente de torrents", "deluge"},
	"sabnzbd":         {"SABnzbd", "Descargas Usenet", "sabnzbd"},
	"nzbget":          {"NZBGet", "Descargas Usenet", "nzbget"},
	"flaresolverr":    {"FlareSolverr", "Saltea protección de Cloudflare", "flaresolverr"},
	"audiobookshelf":  {"Audiobookshelf", "Audiolibros y podcasts", "audiobookshelf"},
	"navidrome":       {"Navidrome", "Servidor de música", "navidrome"},
	"calibre-web":     {"Calibre-Web", "Biblioteca de libros", "calibre-web"},
	"calibre":         {"Calibre", "Biblioteca de libros", "calibre"},
	"kavita":          {"Kavita", "Lector de libros y cómics", "kavita"},
	"komga":           {"Komga", "Servidor de cómics", "komga"},
	"suwayomi-server": {"Suwayomi", "Lector de manga", "suwayomi"},
	"tachidesk":       {"Suwayomi", "Lector de manga", "suwayomi"},
	"metube":          {"MeTube", "Descarga videos de YouTube", "metube"},
	"tubearchivist":   {"Tube Archivist", "Archivo de YouTube", "tube-archivist"},
	"pinchflat":       {"Pinchflat", "Descarga canales de YouTube", "pinchflat"},
	"jdownloader-2":   {"JDownloader", "Gestor de descargas", "jdownloader"},
	"pyload-ng":       {"pyLoad", "Gestor de descargas", "pyload"},

	// IA
	"ollama":     {"Ollama", "Modelos de lenguaje locales", "ollama"},
	"open-webui": {"Open WebUI", "Chat con modelos locales", "open-webui"},

	// Productividad y documentos
	"paperless-ngx":           {"Paperless-ngx", "Archivo de documentos", "paperless-ngx"},
	"stirling-pdf":            {"Stirling PDF", "Herramientas para PDF", "stirling-pdf"},
	"it-tools":                {"IT Tools", "Herramientas para desarrolladores", "it-tools"},
	"vaultwarden":             {"Vaultwarden", "Gestor de contraseñas", "vaultwarden"},
	"mealie":                  {"Mealie", "Recetas", "mealie"},
	"tandoor":                 {"Tandoor", "Recetas", "tandoor-recipes"},
	"recipes":                 {"Tandoor", "Recetas", "tandoor-recipes"},
	"actual-server":           {"Actual Budget", "Presupuesto personal", "actual-budget"},
	"firefly-iii":             {"Firefly III", "Finanzas personales", "firefly-iii"},
	"grocy":                   {"Grocy", "Inventario de la casa", "grocy"},
	"homebox":                 {"Homebox", "Inventario de la casa", "homebox"},
	"wger":                    {"wger", "Entrenamiento y nutrición", "wger"},
	"memos":                   {"Memos", "Notas rápidas", "memos"},
	"trilium":                 {"Trilium", "Notas jerárquicas", "trilium"},
	"bookstack":               {"BookStack", "Wiki y documentación", "bookstack"},
	"wikijs":                  {"Wiki.js", "Wiki", "wikijs"},
	"outline":                 {"Outline", "Wiki del equipo", "outline"},
	"vikunja":                 {"Vikunja", "Lista de tareas", "vikunja"},
	"linkding":                {"linkding", "Marcadores", "linkding"},
	"linkwarden":              {"Linkwarden", "Marcadores", "linkwarden"},
	"karakeep":                {"Karakeep", "Marcadores y notas", "karakeep"},
	"hoarder":                 {"Hoarder", "Marcadores y notas", "hoarder"},
	"freshrss":                {"FreshRSS", "Lector RSS", "freshrss"},
	"miniflux":                {"Miniflux", "Lector RSS", "miniflux"},
	"wallabag":                {"wallabag", "Leer después", "wallabag"},
	"searxng":                 {"SearXNG", "Metabuscador privado", "searxng"},
	"excalidraw":              {"Excalidraw", "Pizarra de dibujo", "excalidraw"},
	"drawio":                  {"draw.io", "Diagramas", "draw-io"},
	"n8n":                     {"n8n", "Automatización de flujos", "n8n"},
	"code-server":             {"code-server", "VS Code en el navegador", "code-server"},
	"gitea":                   {"Gitea", "Repositorios Git", "gitea"},
	"forgejo":                 {"Forgejo", "Repositorios Git", "forgejo"},
	"umami":                   {"Umami", "Analítica web", "umami"},
	"authentik":               {"authentik", "Inicio de sesión único", "authentik"},
	"authelia":                {"Authelia", "Inicio de sesión único", "authelia"},
	"guacamole":               {"Guacamole", "Escritorio remoto web", "guacamole"},
	"rustdesk-server":         {"RustDesk", "Escritorio remoto", "rustdesk"},
	"mattermost-team-edition": {"Mattermost", "Chat del equipo", "mattermost"},
	"synapse":                 {"Synapse", "Servidor Matrix", "synapse"},
	"waha":                    {"WAHA", "API HTTP de WhatsApp", "whatsapp"},
	"google-maps-scraper":     {"Google Maps Scraper", "Extrae negocios de Maps", "google-maps"},
	"docker-socket-proxy":     {"Docker Socket Proxy", "Acceso limitado a Docker", "docker"},
	"socket-proxy":            {"Docker Socket Proxy", "Acceso limitado a Docker", "docker"},

	// Bases de datos y colas (casi siempre son partes de otra app)
	"postgres": {"PostgreSQL", "Base de datos", "postgres"},
	"postgis":  {"PostGIS", "Base de datos geográfica", "postgres"},
	"mariadb":  {"MariaDB", "Base de datos", "mariadb"},
	"mysql":    {"MySQL", "Base de datos", "mysql"},
	"mongo":    {"MongoDB", "Base de datos", "mongodb"},
	"redis":    {"Redis", "Base en memoria", "redis"},
	"valkey":   {"Valkey", "Base en memoria", "redis"},
}

// knownByOwner desambigua imágenes cuyo último tramo es genérico.
var knownByOwner = map[string]known{
	"firefly-iii/core":              {"Firefly III", "Finanzas personales", "firefly-iii"},
	"tecnativa/docker-socket-proxy": {"Docker Socket Proxy", "Acceso limitado a Docker", "docker"},
	"devlikeapro/waha":              {"WAHA", "API HTTP de WhatsApp", "whatsapp"},
	"lissy93/dashy":                 {"Dashy", "Panel de inicio", "dashy"},
	"amir20/dozzle":                 {"Dozzle", "Logs de contenedores", "dozzle"},
	"henrygd/beszel":                {"Beszel", "Monitor de equipos", "beszel"},
	"henrygd/beszel-agent":          {"Beszel Agent", "Agente de Beszel", "beszel"},
	"jellyfin/jellyfin":             {"Jellyfin", "Servidor multimedia", "jellyfin"},
	"plexinc/pms-docker":            {"Plex", "Servidor multimedia", "plex"},
	"blakeblackshear/frigate":       {"Frigate", "NVR con detección", "frigate"},
	"gosom/google-maps-scraper":     {"Google Maps Scraper", "Extrae negocios de Maps", "google-maps"},
}

// knownProcs son programas nativos conocidos (por nombre del proceso o de la unidad de systemd).
var knownProcs = map[string]known{
	"glances":                  {"Glances", "Monitor del sistema", "glances"},
	"coolercontrold":           {"CoolerControl", "Control de ventiladores", "cooler-control"},
	"coolercontrol":            {"CoolerControl", "Control de ventiladores", "cooler-control"},
	"iperf3":                   {"iPerf3", "Prueba de velocidad de red", ""},
	"iperf":                    {"iPerf", "Prueba de velocidad de red", ""},
	"adb":                      {"ADB", "Puente de depuración Android", "android"},
	"ollama":                   {"Ollama", "Modelos de lenguaje locales", "ollama"},
	"jellyfin":                 {"Jellyfin", "Servidor multimedia", "jellyfin"},
	"plexmediaserver":          {"Plex", "Servidor multimedia", "plex"},
	"plex media server":        {"Plex", "Servidor multimedia", "plex"},
	"smbd":                     {"Samba", "Carpetas compartidas", "samba-server"},
	"cockpit":                  {"Cockpit", "Administración del servidor", "cockpit"},
	"cockpit-ws":               {"Cockpit", "Administración del servidor", "cockpit"},
	"miniserv.pl":              {"Webmin", "Administración del servidor", "webmin"},
	"webmin":                   {"Webmin", "Administración del servidor", "webmin"},
	"node-red":                 {"Node-RED", "Flujos de automatización", "node-red"},
	"grafana":                  {"Grafana", "Paneles de métricas", "grafana"},
	"grafana-server":           {"Grafana", "Paneles de métricas", "grafana"},
	"prometheus":               {"Prometheus", "Base de métricas", "prometheus"},
	"node_exporter":            {"Node Exporter", "Métricas del sistema", "prometheus"},
	"prometheus-node-exporter": {"Node Exporter", "Métricas del sistema", "prometheus"},
	"influxd":                  {"InfluxDB", "Base de series temporales", "influxdb"},
	"mosquitto":                {"Mosquitto", "Broker MQTT", "mosquitto"},
	"hass":                     {"Home Assistant", "Automatización del hogar", "home-assistant"},
	"home-assistant":           {"Home Assistant", "Automatización del hogar", "home-assistant"},
	"pihole-ftl":               {"Pi-hole", "Bloqueo de anuncios por DNS", "pi-hole"},
	"adguardhome":              {"AdGuard Home", "Bloqueo de anuncios por DNS", "adguard-home"},
	"syncthing":                {"Syncthing", "Sincronización de archivos", "syncthing"},
	"nginx":                    {"nginx", "Servidor web", "nginx"},
	"caddy":                    {"Caddy", "Servidor web y proxy", "caddy"},
	"apache2":                  {"Apache", "Servidor web", "apache"},
	"httpd":                    {"Apache", "Servidor web", "apache"},
	"mysqld":                   {"MySQL", "Base de datos", "mysql"},
	"mariadbd":                 {"MariaDB", "Base de datos", "mariadb"},
	"postgres":                 {"PostgreSQL", "Base de datos", "postgres"},
	"postgresql":               {"PostgreSQL", "Base de datos", "postgres"},
	"redis-server":             {"Redis", "Base en memoria", "redis"},
	"transmission-daemon":      {"Transmission", "Cliente de torrents", "transmission"},
	"netdata":                  {"Netdata", "Monitor del sistema", "netdata"},
	"minidlnad":                {"MiniDLNA", "Servidor multimedia DLNA", ""},
	"kopia":                    {"Kopia", "Backups cifrados", "kopia"},
	"code-server":              {"code-server", "VS Code en el navegador", "code-server"},
	"cupsd":                    {"CUPS", "Servidor de impresión", ""},
	"rustdesk":                 {"RustDesk", "Escritorio remoto", "rustdesk"},
	"x11vnc":                   {"x11vnc", "Escritorio remoto VNC", ""},
	"vncserver":                {"VNC", "Escritorio remoto VNC", ""},
	"sunshine":                 {"Sunshine", "Streaming de juegos", ""},
}

// imageKey separa una referencia de imagen en "dueño/nombre" y el último tramo, sin
// registro, tag ni digest: "ghcr.io/home-assistant/home-assistant:stable" →
// ("home-assistant/home-assistant", "home-assistant").
func imageKey(ref string) (path, last string) {
	ref = strings.ToLower(strings.TrimSpace(ref))
	if i := strings.Index(ref, "@"); i >= 0 {
		ref = ref[:i]
	}
	// el tag va después del último ":" que esté después de la última "/"
	if i := strings.LastIndex(ref, ":"); i >= 0 && i > strings.LastIndex(ref, "/") {
		ref = ref[:i]
	}
	parts := strings.Split(ref, "/")
	// el primer tramo es un registro si tiene punto, dos puntos o es localhost
	if len(parts) > 1 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		parts = parts[1:]
	}
	if len(parts) > 1 && parts[0] == "library" {
		parts = parts[1:]
	}
	path = strings.Join(parts, "/")
	last = parts[len(parts)-1]
	if len(parts) >= 2 {
		path = parts[len(parts)-2] + "/" + last
	}
	return path, last
}

// lookupImage busca una imagen en el mapa de conocidas.
func lookupImage(ref string) (known, bool) {
	if ref == "" || strings.HasPrefix(ref, "sha256:") {
		return known{}, false
	}
	path, last := imageKey(ref)
	if k, ok := knownByOwner[path]; ok {
		return k, true
	}
	if k, ok := knownImages[last]; ok && k.Name != "" {
		return k, true
	}
	return known{}, false
}

// lookupProc busca un programa nativo por nombre de proceso o de unidad.
func lookupProc(names ...string) (known, bool) {
	for _, n := range names {
		n = strings.ToLower(strings.TrimSuffix(n, ".service"))
		if n == "" {
			continue
		}
		if k, ok := knownProcs[n]; ok {
			return k, true
		}
	}
	return known{}, false
}
