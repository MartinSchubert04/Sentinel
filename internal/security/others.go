package security

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/secfacts"
)

// ---------- Home Assistant ----------

// homeRuns analiza lo que sabe el módulo Hogar. h nil: el módulo no está.
func homeRuns(h *core.HomeFacts) []*run {
	host := "home-assistant"
	ver, upd, integ, users := newRun("ha_version", catHome, host), newRun("ha_updates", catHome, host),
		newRun("ha_integrations", catHome, host), newRun("ha_users", catHome, host)
	all := []*run{ver, upd, integ, users}
	switch {
	case h == nil:
		for _, r := range all {
			r.skip("el módulo Hogar no está")
		}
		return all
	case !h.Configured:
		for _, r := range all {
			r.skip("Home Assistant no está configurado (Settings → Hogar)")
		}
		return all
	case !h.Connected:
		for _, r := range all {
			r.skip("Sentinel no está conectado con Home Assistant ahora")
		}
		return all
	}
	link := "#/hogar"
	ver.Note = nz(h.Version, "versión desconocida")
	// Un solo hallazgo con la lista: se actualizan todos desde el mismo lugar. Es warn si entre
	// ellos está Core, el sistema operativo o el Supervisor; si son de HACS o de integraciones, info.
	var names, coreNames []string
	for _, u := range h.Updates {
		if !u.On || u.Skipped {
			continue
		}
		name := nz(u.Name, u.EntityID)
		if u.Installed != "" && u.Latest != "" {
			name += " " + u.Installed + " → " + u.Latest
		}
		if strings.Contains(u.EntityID, "home_assistant_core") || strings.Contains(u.EntityID, "home_assistant_operating_system") ||
			strings.Contains(u.EntityID, "home_assistant_supervisor") {
			coreNames = append(coreNames, name)
		} else {
			names = append(names, name)
		}
	}
	if n := len(coreNames) + len(names); n > 0 {
		sev, title := sevInfo, plural(n, "update disponible en Home Assistant", "updates disponibles en Home Assistant")
		if len(coreNames) > 0 {
			sev = sevWarn
			title = "Update disponible: " + strings.Join(coreNames, ", ")
			if len(names) > 0 {
				title += fmt.Sprintf(" y %d más", len(names))
			}
		} else if n == 1 {
			title = "Update disponible: " + names[0]
		}
		upd.add(sev, "updates", title,
			"Tienen versión nueva: "+strings.Join(append(coreNames, names...), "; ")+". Las versiones nuevas traen arreglos de seguridad"+
				ifStr(len(coreNames) > 0, ", y los de Core y el sistema son los que más importan")+".",
			"Actualizá desde Home Assistant (Configuración → Actualizaciones), con un backup antes.", "", link)
	}
	upd.Note = fmt.Sprintf("%d entidades update.*, %d con versión nueva", len(h.Updates), len(coreNames)+len(names))
	for _, f := range h.Failed {
		name := nz(f.Name, f.Domain)
		if f.Title != "" && f.Title != name {
			name += " (" + f.Title + ")"
		}
		detail := "La integración " + name + " no arrancó (" + f.State + ")"
		if f.Reason != "" {
			detail += ": " + f.Reason
		}
		integ.add(sevInfo, f.Domain+"/"+f.Title, "Integración con error: "+name, detail+".",
			"Revisala en Home Assistant (Configuración → Dispositivos y servicios); si ya no la usás, borrala.", "", link)
	}
	integ.Note = plural(len(h.Failed), "integración con error", "integraciones con error")
	switch {
	case h.IsOwner || h.IsAdmin:
		what := "administrador"
		if h.IsOwner {
			what = "dueño (owner)"
		}
		users.add(sevWarn, "token", "El token de Sentinel es de un "+what,
			fmt.Sprintf("El usuario %q de Home Assistant que usa Sentinel es %s. Sentinel solo lee (y manda notify): si alguien se lleva el token, con admin puede cambiar todo HA.", h.UserName, what),
			"Creá un usuario sin administrador para Sentinel, hacé un token de larga duración con ese usuario y cargalo en Settings → Hogar.", "", "#/settings/home")
	default:
		users.Note = "el usuario de Sentinel no es admin (bien); sin admin no se puede listar a los demás usuarios admin"
	}
	return all
}

// ---------- Sentinel ----------

type sentinelIn struct {
	listen  []string // --listen
	allowed []string // core.allowed_hosts
	version string
	hosts   map[string]*hostSnap
}

func sentinelRuns(in sentinelIn) []*run {
	host := "sentinel"
	lst, hosts, login, agents := newRun("sentinel_listen", catSentinel, host), newRun("sentinel_hosts", catSentinel, host),
		newRun("sentinel_login", catSentinel, host), newRun("sentinel_agents", catSentinel, host)
	settings := "#/settings/core"
	var exposed, local []string
	for _, a := range in.listen {
		h, _, err := net.SplitHostPort(a)
		if err != nil {
			h = a
		}
		switch addrKind(h) {
		case "all", "lan":
			exposed = append(exposed, a)
		default:
			local = append(local, a)
		}
	}
	if len(in.listen) == 0 {
		lst.skip("no se sabe dónde escucha")
		login.skip("no se sabe dónde escucha")
	} else {
		// Escuchar en la red y no tener login se arreglan igual (SENTINEL_LISTEN): un solo
		// hallazgo, en sentinel_login; sentinel_listen queda como nota.
		lst.Note = "escucha en " + strings.Join(in.listen, ", ")
		if len(exposed) > 0 {
			lst.Note += "; se ve desde la red (ver Login)"
			login.add(sevWarn, "", "Sentinel no tiene login y se ve desde la red",
				"Sentinel no pide usuario ni contraseña y escucha en "+strings.Join(exposed, ", ")+", además de localhost, docker0 y Tailscale: cualquiera de la LAN ve todo (hosts, logs, Hogar) y puede cambiar los settings.",
				"Sacá esas direcciones de SENTINEL_LISTEN en /etc/default/sentinel (con localhost, la IP de docker0 para HA y tailscale serve alcanza) y reiniciá el servicio.",
				"sudoedit /etc/default/sentinel && sudo systemctl restart sentinel", settings)
		} else {
			login.Note = "sin login, pero solo se llega desde este host, los containers y el tailnet"
		}
	}
	// Nombres permitidos raros: un solo hallazgo, se arreglan en el mismo setting.
	var odd, oddNames []string
	oddSev := sevInfo
	for _, h := range in.allowed {
		name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
		if name == "" || slices.Contains(oddNames, name) {
			continue
		}
		why, sev := allowedOdd(name)
		if why == "" {
			continue
		}
		if sev == sevWarn {
			oddSev = sevWarn
		}
		oddNames = append(oddNames, name)
		odd = append(odd, name+": "+why)
	}
	if len(odd) > 0 {
		title := "Nombre permitido raro: " + oddNames[0]
		if len(odd) > 1 {
			title = fmt.Sprintf("%d nombres permitidos raros: %s", len(odd), strings.Join(oddNames, ", "))
		}
		hosts.add(oddSev, "allowed", title, "core.allowed_hosts tiene "+strings.Join(odd, " ")+"",
			"Sacalos de Settings → General → Nombres permitidos si no son a propósito.", "", settings)
	}
	hosts.Note = plural(len(in.allowed), "nombre permitido", "nombres permitidos") + " además de localhost y los de Tailscale"
	// Versión de los agentes.
	behind := 0
	for _, s := range sortedHosts(in.hosts) {
		if s.Kind != "agent" || s.Version == "" || in.version == "" {
			continue
		}
		if secfacts.CompareVersions(s.Version, in.version) >= 0 {
			continue
		}
		behind++
		sev := sevInfo // atrasado en un arreglo
		if secfacts.CompareVersions(majorMinor(s.Version), majorMinor(in.version)) < 0 {
			sev = sevWarn
		}
		agents.add(sev, s.ID, fmt.Sprintf("Agente de %s desactualizado (%s; el server pide la %s)", nz(s.Name, s.ID), s.Version, in.version),
			fmt.Sprintf("El agente de %s es la %s y este server pide la %s o una más nueva (la última versión que cambió algo del agente): le pueden faltar arreglos y datos nuevos (como el informe de seguridad).", nz(s.Name, s.ID), s.Version, in.version),
			"Actualizalo con el botón Update del detalle del host o, si el agente no se puede actualizar solo, en ese host (Linux con sudo; en Windows, PowerShell como administrador).",
			agentUpdateCmd(s.OS), "#/hosts/"+url.PathEscape(s.ID))
	}
	agents.Note = fmt.Sprintf("%d agentes atrasados respecto de la %s", behind, in.version)
	return []*run{lst, hosts, login, agents}
}

// allowedOdd dice por qué un nombre permitido es raro ("" si está bien).
func allowedOdd(name string) (string, string) {
	if strings.ContainsAny(name, "*?") {
		return "los comodines no funcionan ahí (se compara el nombre exacto): probablemente se quiso permitir todo.", sevWarn
	}
	if ip := net.ParseIP(name); ip != nil {
		switch {
		case ip.IsUnspecified():
			return "0.0.0.0 no es un nombre por el que se entre: no hace nada, pero sugiere que se quiso abrir a todos.", sevInfo
		case ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || cgnat.Contains(ip):
			return "", ""
		}
		return "es una IP pública: si apunta a este host, Sentinel está expuesto a internet.", sevWarn
	}
	for _, suf := range []string{".ts.net", ".local", ".lan", ".home", ".home.arpa", ".internal", ".localdomain", ".localhost"} {
		if strings.HasSuffix(name, suf) {
			return "", ""
		}
	}
	if !strings.Contains(name, ".") {
		return "", "" // nombre corto de la LAN
	}
	return "es un dominio público: asegurate de que sea tuyo y de que no publique Sentinel en internet (si alguien lo controla, puede apuntarlo a este host).", sevInfo
}

func majorMinor(v string) string {
	parts := strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3)
	if len(parts) >= 2 {
		return parts[0] + "." + parts[1]
	}
	return v
}

func agentUpdateCmd(os string) string {
	if os == "windows" {
		return "& \"$env:ProgramFiles\\Sentinel\\sentinel.exe\" agent update"
	}
	return "sudo sentinel agent update"
}

// ---------- Agentes ----------

// agentState es lo que se sabe del informe de seguridad de un agente.
type agentState struct {
	asks     int       // pedidos sin respuesta desde el último informe
	firstAsk time.Time // primer pedido sin respuesta
	lastPush time.Time
}

// agentReportRuns dice, por agente, si manda su informe de seguridad.
func agentReportRuns(hosts map[string]*hostSnap, agents map[string]*agentState, factsAt map[string]int64, now time.Time, every time.Duration) []*run {
	var out []*run
	for _, s := range sortedHosts(hosts) {
		if s.Kind != "agent" {
			continue
		}
		r := newRun("agent_report", catAgents, s.ID)
		link := "#/hosts/" + url.PathEscape(s.ID)
		a := agents[s.ID]
		at := factsAt[s.ID]
		switch {
		case at > 0 && (a == nil || a.asks == 0 || now.Sub(a.firstAsk) < 5*time.Minute):
			r.Note = "último informe hace " + ago(now, at)
			if now.UnixMilli()-at > 3*every.Milliseconds() {
				r.Note += " (viejo: el agente no está mandando)"
			}
		case a != nil && a.asks >= 3 && now.Sub(a.firstAsk) >= 5*time.Minute:
			r.add(sevInfo, "", "El agente de "+nz(s.Name, s.ID)+" no informa seguridad: actualizalo",
				fmt.Sprintf("Se le pidió el informe de seguridad %d veces y no lo mandó: es un agente viejo (%s) que no lo sabe hacer. Sin eso no se revisan su SSH, firewall, actualizaciones ni puertos.", a.asks, nz(s.Version, "versión desconocida")),
				"Actualizá el agente en ese host (Linux con sudo; en Windows, PowerShell como administrador).", agentUpdateCmd(s.OS), link)
		case !s.Online:
			r.skip("el host está offline")
		default:
			r.skip("esperando el primer informe")
		}
		out = append(out, r)
	}
	return out
}

func sortedHosts(m map[string]*hostSnap) []*hostSnap {
	out := make([]*hostSnap, 0, len(m))
	for _, s := range m {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
