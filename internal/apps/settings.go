package apps

import (
	"encoding/json"
	"strings"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

func f64(v float64) *float64 { return &v }

// defaultExclude son programas que escuchan en un puerto pero no son apps.
var defaultExclude = []string{
	"sshd", "sshd-session", "sshd-auth", "tailscaled", "docker-proxy", "dockerd", "containerd",
	"containerd-shim", "systemd", "systemd-resolved", "systemd-resolve", "systemd-networkd",
	"chronyd", "rpcbind", "rpc.statd", "avahi-daemon", "exim4", "master", "cups-browsed",
	"dhclient", "networkmanager", "sentinel",
}

var settingsSection = core.Section{
	ID:    "apps",
	Title: "Apps",
	Help:  "Lista de las apps que corren en el server: contenedores de Docker, programas que escuchan en un puerto y lo que publica tailscale serve, con su link para abrirlas.",
	Fields: []core.Field{
		{
			Key: "apps.refresh", Label: "Cada cuánto revisar", Type: "number", Unit: "s", Default: 30.0, Min: f64(5), Max: f64(3600),
			Help: "Cada cuántos segundos Sentinel vuelve a mirar los contenedores de Docker, los programas que escuchan en algún puerto y la config de tailscale serve. Más bajo: la lista se entera antes de que una app se cae o aparece, a cambio de un poco más de trabajo del server. El cambio vale desde la próxima vuelta.",
		},
		{
			Key: "apps.probe_every", Label: "Cada cuánto probar si es web", Type: "number", Unit: "s", Default: 300.0, Min: f64(30), Max: f64(86400),
			Help: "Para saber si un puerto es una página web, Sentinel le pide \"/\" (espera hasta 1,5 s) y de ahí saca el título y el ícono. Ese resultado se guarda este tiempo antes de volver a probar. Un puerto nuevo o una app que se reinicia con otro puerto se prueba enseguida.",
		},
		{
			Key: "apps.show_services", Label: "Mostrar servicios sin web", Type: "bool", Default: true,
			Help: "Si está activado, la lista incluye los programas que escuchan en un puerto pero no responden como página web (MQTT, DNS, iperf, Wyoming...), sin link. Si se desactiva, no aparecen en la lista principal; se siguen viendo en \"todas las apps\".",
		},
		{
			Key: "apps.show_stopped", Label: "Mostrar apps paradas", Type: "bool", Default: true,
			Help: "Si está activado, los contenedores parados (por ejemplo los que se apagaron a mano o se cayeron) aparecen en la lista como \"parada\". Si se desactiva, solo se listan las que corren.",
		},
		{
			Key: "apps.link_mode", Label: "Host para los links", Type: "select", Default: "auto",
			Options: []core.Option{{Value: "auto", Label: "Automático (nombre corto de Tailscale)"}, {Value: "manual", Label: "Manual"}},
			Help:    "De dónde sale el nombre del server en los links del tipo http://<host>:<puerto>. Automático: el nombre corto del server en Tailscale (server, sin .example.ts.net), que se lee de `tailscale status`; para abrirlos, el equipo tiene que usar el DNS de Tailscale (MagicDNS). Manual: el que se escribe en \"Host manual\". Los links https de tailscale serve siempre usan el nombre completo, porque el certificado es para ese nombre; los puertos TCP que reenvía usan siempre el corto.",
		},
		{
			Key: "apps.link_host", Label: "Host manual", Type: "text", Default: "",
			Help: "Nombre o IP que se usa en los links cuando \"Host para los links\" está en Manual, por ejemplo server.example.ts.net o 192.0.2.10. Vacío: las apps que no publica tailscale serve quedan sin link.",
		},
		{
			Key: "apps.icons_online", Label: "Bajar logos de internet", Type: "bool", Default: true,
			Help: "Si está activado, el server baja una sola vez el logo de cada app conocida desde dashboard-icons y lo guarda en la carpeta de datos (apps/icons), así la UI lo muestra aunque el navegador no tenga internet. Si se desactiva, se usan solo los íconos que ya se bajaron y el favicon de cada app; las demás muestran la inicial.",
		},
		{
			Key: "apps.icon_base", Label: "Origen de los logos", Type: "url", Default: DefaultIconBase,
			Help: "Dirección base de dashboard-icons. A cada logo se le pide <base>/svg/<slug>.svg y, si no está, <base>/png/<slug>.png. Cambiarlo solo hace falta si se usa una copia propia; los logos ya bajados no se vuelven a pedir.",
		},
		{
			Key: "apps.exclude", Label: "Programas que no son apps", Type: "list", Default: defaultExclude,
			Help: "Nombres de procesos o de unidades de systemd que escuchan en un puerto pero no se listan (el SSH, Tailscale, el proxy de Docker...). Se compara con el nombre del proceso, el del ejecutable y el de la unidad. Al agregar o sacar uno, la lista se actualiza en la próxima vuelta.",
		},
		{
			Key: "apps.docker_socket", Label: "Socket de Docker", Type: "text", Default: "/var/run/docker.sock",
			Help: "Por dónde Sentinel le pregunta a Docker qué contenedores hay (solo lee: no arranca ni para nada). Sentinel corre como root, así que tiene acceso. Si Docker no está, la lista muestra solo los programas nativos.",
		},
	},
}

// Settings describe lo configurable del módulo.
func (m *Module) Settings() []core.Section { return []core.Section{settingsSection} }

func defaultOf(key string) any {
	for _, f := range settingsSection.Fields {
		if f.Key == key {
			return f.Default
		}
	}
	return nil
}

// raw devuelve el valor guardado de un setting, o nil.
func (m *Module) raw(key string) []byte {
	if m.env.Settings == nil || m.env.Settings.Get == nil {
		return nil
	}
	if b, ok := m.env.Settings.Get(key); ok && len(b) > 0 && string(b) != "null" {
		return b
	}
	return nil
}

func (m *Module) num(key string) float64 {
	if b := m.raw(key); b != nil {
		var v float64
		if json.Unmarshal(b, &v) == nil && v > 0 {
			return v
		}
	}
	v, _ := defaultOf(key).(float64)
	return v
}

func (m *Module) boolean(key string) bool {
	if b := m.raw(key); b != nil {
		var v bool
		if json.Unmarshal(b, &v) == nil {
			return v
		}
	}
	v, _ := defaultOf(key).(bool)
	return v
}

func (m *Module) str(key string) string {
	if b := m.raw(key); b != nil {
		var v string
		if json.Unmarshal(b, &v) == nil {
			return v
		}
	}
	v, _ := defaultOf(key).(string)
	return v
}

func (m *Module) excludeSet() map[string]bool {
	list := defaultExclude
	if b := m.raw("apps.exclude"); b != nil {
		var v []string
		if json.Unmarshal(b, &v) == nil {
			list = v
		}
	}
	out := map[string]bool{}
	for _, s := range list {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			out[strings.TrimSuffix(s, ".service")] = true
		}
	}
	return out
}
