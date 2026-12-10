package security

import (
	"fmt"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/secfacts"
)

// hostSnap es lo que se usa de hosts.live.<id> (los módulos no se importan: se copia la forma
// del JSON).
type hostSnap struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	OS       string `json:"os"`
	Version  string `json:"version"`
	Kind     string `json:"kind"` // server | agent
	Online   bool   `json:"online"`
	LastSeen int64  `json:"last_seen"` // s
	Metrics  struct {
		DiskUsed  uint64 `json:"disk_used"`
		DiskTotal uint64 `json:"disk_total"`
	} `json:"metrics"`
}

// riskyPort es un servicio que no conviene que se vea desde la red.
type riskyPort struct {
	Name  string
	Sev   string
	Why   string
	Proto string // "" = tcp
}

// riskyPorts: los puertos que se marcan cuando escuchan en todas las interfaces (o en la LAN)
// o cuando un escaneo de la red los encuentra abiertos.
var riskyPorts = map[int]riskyPort{
	21:    {"FTP", sevWarn, "manda usuario y contraseña sin cifrar", ""},
	23:    {"Telnet", sevCrit, "manda todo sin cifrar, contraseña incluida, y suele tener usuarios de fábrica", ""},
	111:   {"rpcbind", sevInfo, "da información de los servicios RPC del host (NFS)", ""},
	139:   {"SMB (NetBIOS)", sevWarn, "comparte archivos; las versiones viejas tienen fallas graves conocidas", ""},
	445:   {"SMB", sevWarn, "comparte archivos; las versiones viejas tienen fallas graves conocidas", ""},
	161:   {"SNMP", sevInfo, "con la comunidad de fábrica (public) cualquiera lee la configuración", "udp"},
	1433:  {"SQL Server", sevWarn, "una base de datos abierta a la red", ""},
	1521:  {"Oracle", sevWarn, "una base de datos abierta a la red", ""},
	1883:  {"MQTT", sevInfo, "sin TLS; Sentinel no se conecta a probar si pide usuario", ""},
	1900:  {"UPnP (SSDP)", sevInfo, "anuncia el device y, en un router, deja que cualquier device abra puertos hacia internet", "udp"},
	2049:  {"NFS", sevInfo, "comparte carpetas; muchas veces sin usuario, solo por IP", ""},
	2375:  {"API de Docker sin TLS", sevCrit, "quien llegue al puerto maneja Docker y es root en el host", ""},
	2376:  {"API de Docker", sevWarn, "quien tenga el certificado maneja Docker y es root en el host", ""},
	3306:  {"MySQL/MariaDB", sevWarn, "una base de datos abierta a la red", ""},
	3389:  {"RDP (escritorio remoto)", sevWarn, "es de lo más atacado; mejor entrar por Tailscale", ""},
	5432:  {"PostgreSQL", sevWarn, "una base de datos abierta a la red", ""},
	5900:  {"VNC", sevWarn, "muchas veces sin cifrar y con contraseñas cortas", ""},
	5901:  {"VNC", sevWarn, "muchas veces sin cifrar y con contraseñas cortas", ""},
	5984:  {"CouchDB", sevWarn, "una base de datos abierta a la red", ""},
	6379:  {"Redis", sevWarn, "una base de datos que por defecto no pide contraseña", ""},
	8086:  {"InfluxDB", sevWarn, "una base de datos abierta a la red", ""},
	9200:  {"Elasticsearch", sevWarn, "una base de datos que por defecto no pide contraseña", ""},
	11211: {"Memcached", sevWarn, "no pide contraseña y se usa para ataques de amplificación", ""},
	27017: {"MongoDB", sevWarn, "una base de datos abierta a la red", ""},
}

// windowsDefaults son los servicios de fábrica de Windows que escuchan en todas las interfaces:
// no se listan en "otros puertos" (son de todas las PCs).
var windowsDefaults = []string{"svchost", "lsass", "wininit", "services", "spoolsv", "System", "system", ""}

// addrKind clasifica una dirección donde escucha algo: all (todas las interfaces), loopback,
// tailscale, docker (redes de Docker, solo el equipo y sus containers) o lan (una IP del equipo).
func addrKind(a string) string {
	switch a {
	case "0.0.0.0", "::", "*", "":
		return "all"
	}
	ip := net.ParseIP(a)
	if ip == nil {
		return "lan"
	}
	switch {
	case ip.IsLoopback():
		return "loopback"
	case cgnat.Contains(ip) || tsULA.Contains(ip):
		return "tailscale"
	case dockerNet.Contains(ip):
		return "docker"
	}
	return "lan"
}

var (
	cgnat     = mustCIDR("100.64.0.0/10")
	tsULA     = mustCIDR("fd7a:115c:a1e0::/48")
	dockerNet = mustCIDR("172.16.0.0/12")
)

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

// hostCtx es lo que necesita el análisis de un host además de sus hechos.
type hostCtx struct {
	host     string // id ("server", "hub")
	category string // server | agents
	link     string // #/hosts/<id>
	snap     *hostSnap
	now      time.Time
	// selfPorts: puertos de Sentinel (para no repetirlos en "otros puertos").
	selfPorts []int
	// imageMaxAge: security.image_max_age_days.
	imageMaxAge int
}

// hostRuns analiza los hechos de un host (el server o un agente).
func hostRuns(c hostCtx, f *core.SecurityFacts) []*run {
	nr := func(check string) *run { return newRun(check, c.category, c.host) }
	var out []*run
	errOf := func(k string) string { return f.Errors[k] }
	win := f.OS == "windows"

	// Puertos que escuchan.
	out = append(out, listenRun(nr("listen"), c, f))

	// SSH.
	r := nr("ssh")
	if f.SSH == nil {
		if e := errOf("ssh"); e != "" {
			r.Result, r.Note = resErr, e
		} else {
			r.skip("no hay servidor SSH")
		}
	} else {
		sshFindings(r, c, f)
	}
	out = append(out, r)

	// Firewall.
	r = nr("firewall")
	switch fw := f.Firewall; {
	case fw == nil && errOf("firewall") != "":
		r.skip(errOf("firewall"))
	case fw == nil:
		r.skip("no se pudo mirar")
	case fw.Tool == "windows":
		// Un solo hallazgo: el arreglo es el mismo comando para todos los perfiles.
		var off, allow []string
		for _, p := range fw.Profiles {
			if !p.Enabled {
				off = append(off, p.Name)
			} else if strings.EqualFold(p.DefaultInbound, "Allow") {
				allow = append(allow, p.Name)
			}
		}
		if len(off)+len(allow) > 0 {
			var why, cmds []string
			if len(off) > 0 {
				why = append(why, "está apagado en "+profileList(off)+": cualquier programa que escuche en un puerto queda a la vista de la red")
				cmds = append(cmds, "Set-NetFirewallProfile -Profile "+strings.Join(off, ",")+" -Enabled True")
			}
			if len(allow) > 0 {
				why = append(why, "deja entrar todo en "+profileList(allow)+" (la acción por defecto es Allow)")
				cmds = append(cmds, "Set-NetFirewallProfile -Profile "+strings.Join(allow, ",")+" -DefaultInboundAction Block")
			}
			r.add(sevWarn, "profiles", "El firewall de Windows no filtra en "+strings.Join(append(off, allow...), ", "),
				"El firewall de Windows "+strings.Join(why, "; y ")+".",
				"Prendelo y dejá Block como acción por defecto, en Seguridad de Windows → Firewall y protección de red o desde PowerShell como administrador.",
				strings.Join(cmds, "\n"), c.link)
		}
		r.Note = "perfiles: " + profilesText(fw.Profiles)
	case !fw.Active || fw.InputPolicy == "accept" && fw.InputRules == 0:
		r.add(sevWarn, "", "Sin firewall",
			"No hay reglas de firewall para lo que entra ("+fwText(fw)+"): todo lo que escucha en todas las interfaces se ve desde la red.",
			"Prendé ufw dejando pasar SSH antes (si no, te quedás afuera). Ojo: Docker se saltea ufw para los puertos publicados.",
			"sudo ufw allow OpenSSH && sudo ufw default deny incoming && sudo ufw enable", c.link)
	default:
		r.Note = fwText(fw)
	}
	out = append(out, r)

	// fail2ban / CrowdSec (Linux).
	if !win {
		r = nr("intrusion")
		switch {
		case f.Intrusion == nil:
			r.skip("no se pudo mirar")
		case f.Intrusion.Fail2ban || f.Intrusion.CrowdSec:
			r.Note = strings.Join(nonEmpty(ifStr(f.Intrusion.Fail2ban, "fail2ban"), ifStr(f.Intrusion.CrowdSec, "CrowdSec")), " y ") + " corriendo"
		case f.SSH != nil && sshExposed(f):
			sev := sevInfo
			if yes(f.SSH.PasswordAuth) || yes(f.SSH.KbdInteractive) {
				sev = sevWarn
			}
			r.add(sev, "", "Sin fail2ban ni CrowdSec",
				"SSH escucha en la red y no hay nada que bloquee a quien prueba contraseñas una y otra vez.",
				"Instalá fail2ban (trae una regla para sshd activa de fábrica).",
				"sudo apt install fail2ban && sudo systemctl enable --now fail2ban", c.link)
		default:
			r.Note = "no hay fail2ban ni CrowdSec, pero tampoco SSH a la vista"
		}
		out = append(out, r)
	}

	// Actualizaciones.
	r = nr("updates")
	if u := f.Updates; u == nil {
		if e := errOf("updates"); e != "" {
			r.Result, r.Note = resErr, e
		} else {
			r.skip("no es Debian/Ubuntu ni Windows: no se miran las actualizaciones")
		}
	} else {
		updateFindings(r, c, u, f.Kernel)
	}
	out = append(out, r)

	// Kernel.
	r = nr("kernel")
	if k := f.Kernel; k == nil {
		r.skip("no se pudo leer")
	} else {
		r.Note = k.Running
		if kernelBehind(k) {
			if f.Updates != nil {
				// El aviso es "Falta reiniciar" (Actualizaciones), con el kernel como motivo.
				r.Note = fmt.Sprintf("corre el %s y está instalado el %s: falta reiniciar (se avisa en Actualizaciones)", k.Running, k.Newest)
			} else {
				r.add(sevWarn, "reboot", "Falta reiniciar", kernelReason(k)+".", "Reiniciá el host cuando puedas.", "sudo systemctl reboot", c.link)
			}
		}
	}
	out = append(out, r)

	// Usuarios (Linux).
	if !win {
		r = nr("users")
		if u := f.Users; u == nil {
			r.Result, r.Note = resErr, errOf("users")
		} else {
			for _, name := range u.ExtraUID0 {
				r.add(sevCrit, name, "Usuario con UID 0: "+name,
					"El usuario "+name+" tiene UID 0: es root con otro nombre. Casi nunca es a propósito.",
					"Si no lo creaste vos, revisá cómo apareció (puede ser una intrusión). Para sacarlo, cambiale el UID o borralo.",
					"sudo grep ':0:' /etc/passwd", c.link)
			}
			for _, name := range u.NoPassword {
				r.add(sevCrit, name, "Usuario sin contraseña: "+name,
					"El usuario "+name+" tiene shell de login y la contraseña vacía en /etc/shadow: puede entrar sin contraseña.",
					"Ponele una contraseña o bloquealo.", "sudo passwd -l "+name, c.link)
			}
			if !u.Shadow {
				r.Note = nz(errOf("users"), "no se pudo leer /etc/shadow")
			}
		}
		out = append(out, r)
	}

	// Archivos sensibles.
	r = nr("files")
	files := 0
	var envs, envPaths []string
	for _, fp := range f.Files {
		files++
		switch {
		case fp.Kind == "secrets" && (fp.Other || fp.Group):
			r.add(sevWarn, fp.Path, "secrets.json de Sentinel legible por otros",
				fmt.Sprintf("%s tiene permisos %s: otros usuarios del host pueden leer los tokens y claves que guarda Sentinel.", fp.Path, fp.Mode),
				"Dejalo solo para el dueño.", "sudo chmod 600 "+shellQuote(fp.Path), c.link)
		case fp.Kind == "env" && fp.Other:
			envs = append(envs, fp.Path+" ("+fp.Mode+")")
			envPaths = append(envPaths, shellQuote(fp.Path))
		}
	}
	if len(envs) > 0 {
		// Un solo hallazgo para todos los .env: el arreglo es un solo chmod.
		title := ".env legible por cualquier usuario"
		if len(envs) > 1 {
			title = fmt.Sprintf("%d archivos .env legibles por cualquier usuario", len(envs))
		}
		r.add(sevWarn, "env", title,
			"Cualquier usuario del host puede leer las contraseñas y tokens que suelen tener: "+strings.Join(envs, ", ")+".",
			"Sacale la lectura a los demás usuarios (Docker los sigue leyendo como root).", "sudo chmod o-rwx "+strings.Join(envPaths, " "), c.link)
	}
	r.Note = plural(files, "archivo revisado", "archivos revisados")
	if files == 0 {
		r.skip("no hay archivos sensibles conocidos en este host")
	}
	out = append(out, r)

	// Discos (del resumen del host).
	out = append(out, diskRun(nr("disk"), c))

	// Hora.
	if !win {
		r = nr("time")
		switch t := f.Time; {
		case t == nil:
			r.Result, r.Note = resErr, nz(errOf("time"), "no se pudo saber")
		case !t.Synced:
			r.add(sevWarn, "", "La hora no está sincronizada",
				"Según "+t.Source+", la hora del host no está sincronizada con NTP: los certificados, los códigos de 2FA y los logs dependen de que la hora esté bien.",
				"Prendé la sincronización (systemd-timesyncd o chrony).", "sudo timedatectl set-ntp true", c.link)
		default:
			r.Note = "sincronizada (" + t.Source + ")"
		}
		out = append(out, r)
	}

	// Defender (Windows).
	if win {
		r = nr("defender")
		switch d := f.Defender; {
		case d == nil:
			r.skip(nz(errOf("windows"), "Get-MpComputerStatus no respondió (¿hay otro antivirus?)"))
		case !d.Enabled:
			r.add(sevWarn, "", "Microsoft Defender apagado",
				"El antivirus de Windows está apagado. Si hay otro antivirus instalado es normal; si no, la PC queda sin protección.",
				"Prendelo en Seguridad de Windows → Protección antivirus y contra amenazas, o aceptá el hallazgo si usás otro antivirus.", "", c.link)
		case !d.RealTime:
			r.add(sevWarn, "", "Defender sin protección en tiempo real",
				"Microsoft Defender está instalado pero la protección en tiempo real está apagada.",
				"Prendela (PowerShell como administrador).", "Set-MpPreference -DisableRealtimeMonitoring $false", c.link)
		case d.SignatureAge > 7:
			r.add(sevWarn, "", "Firmas de Defender viejas",
				fmt.Sprintf("Las firmas del antivirus tienen %d días.", d.SignatureAge),
				"Actualizalas (PowerShell como administrador).", "Update-MpSignature", c.link)
		default:
			r.Note = fmt.Sprintf("activo, firmas de hace %d días", d.SignatureAge)
		}
		out = append(out, r)
	}

	// Docker del host.
	if f.Docker != nil {
		out = append(out, dockerRuns(c, f.Docker, f)...)
	} else if e := errOf("docker"); e != "" {
		dr := newRun("docker_privileged", catDocker, c.host)
		dr.Result, dr.Note = resErr, e
		out = append(out, dr)
	}
	return out
}

// listenRun: los puertos riesgosos van uno por uno; el resto que escucha en todas las
// interfaces (o en una IP de la LAN), juntos en un hallazgo info.
func listenRun(r *run, c hostCtx, f *core.SecurityFacts) *run {
	if len(f.Listen) == 0 {
		if f.ListenSrc == "" {
			return r.skip("no se pudo leer")
		}
		r.Note = "nada escucha en la red"
		return r
	}
	win := f.OS == "windows"
	var sshPorts []int
	if f.SSH != nil {
		sshPorts = f.SSH.Ports
	}
	dockerPorts := map[int]bool{}
	if f.Docker != nil {
		for _, ct := range f.Docker.Containers {
			for _, p := range ct.Ports {
				dockerPorts[p.Port] = true
			}
		}
	}
	var others []string
	exposed, local := 0, 0
	seen := map[string]bool{}
	socks := slices.Clone(f.Listen)
	sort.Slice(socks, func(i, j int) bool { return socks[i].Port < socks[j].Port })
	for _, s := range socks {
		kind := addrKind(s.Addr)
		if kind != "all" && kind != "lan" {
			local++
			continue
		}
		key := s.Proto + "/" + strconv.Itoa(s.Port)
		if seen[key] {
			continue
		}
		seen[key] = true
		exposed++
		where := "todas las interfaces"
		if kind == "lan" {
			where = s.Addr
		}
		who := s.Process
		if who == "" {
			who = "proceso desconocido"
		}
		if s.Process == "docker-proxy" || dockerPorts[s.Port] && s.Process == "" {
			continue // lo ve el chequeo de Docker (puertos publicados)
		}
		if rp, ok := riskyPorts[s.Port]; ok && (rp.Proto == "" && s.Proto == "tcp" || rp.Proto == s.Proto) {
			sev := rp.Sev
			if win && (s.Port == 139 || s.Port == 445) {
				sev = sevInfo // compartir archivos es de fábrica en Windows
			}
			r.add(sev, key, fmt.Sprintf("%s escucha en %s (%s)", rp.Name, where, key),
				fmt.Sprintf("%s (%s) escucha en %s: %s.", rp.Name, who, where, rp.Why),
				"Si no lo usás desde otros hosts, hacé que escuche solo en 127.0.0.1 o en la IP de Tailscale, o bloquealo en el firewall.",
				listenCmd(win, s), c.link)
			continue
		}
		if slices.Contains(sshPorts, s.Port) && s.Proto == "tcp" || slices.Contains(c.selfPorts, s.Port) && s.Proto == "tcp" {
			continue // los ven los chequeos de SSH y de Sentinel
		}
		if win && (slices.Contains(windowsDefaults, s.Process) || s.Port >= 49152) {
			continue
		}
		others = append(others, fmt.Sprintf("%s (%s, %s)", key, who, where))
	}
	if len(others) > 0 {
		list := others
		if len(list) > 25 {
			list = append(slices.Clone(list[:25]), fmt.Sprintf("y %d más", len(others)-25))
		}
		r.add(sevInfo, "", plural(len(others), "puerto escucha en la red", "puertos escuchan en la red"),
			"Escuchan en todas las interfaces o en una IP de la LAN (no solo en localhost o Tailscale): "+strings.Join(list, ", ")+".",
			"Revisá que cada uno tenga que verse desde la red. Lo que es solo para este host o para el tailnet conviene que escuche en 127.0.0.1 o en la IP de Tailscale.",
			listenCmd(win, core.ListenSock{}), c.link)
	}
	r.Note = fmt.Sprintf("%d a la vista de la red, %d solo locales o de Tailscale (%s)", exposed, local, f.ListenSrc)
	return r
}

func listenCmd(win bool, s core.ListenSock) string {
	if win {
		if s.Port > 0 {
			return fmt.Sprintf("Get-NetTCPConnection -State Listen -LocalPort %d | Select LocalAddress,LocalPort,OwningProcess", s.Port)
		}
		return "Get-NetTCPConnection -State Listen | Sort LocalPort | Select LocalAddress,LocalPort,OwningProcess"
	}
	if s.Port > 0 {
		return fmt.Sprintf("sudo ss -tulpn 'sport = :%d'", s.Port)
	}
	return "sudo ss -tulpn"
}

func sshExposed(f *core.SecurityFacts) bool {
	if f.SSH == nil {
		return false
	}
	if f.ListenSrc == "" {
		return true // no se sabe: se supone que sí
	}
	for _, s := range f.Listen {
		if s.Proto == "tcp" && slices.Contains(f.SSH.Ports, s.Port) {
			if k := addrKind(s.Addr); k == "all" || k == "lan" {
				return true
			}
		}
	}
	return false
}

func sshFindings(r *run, c hostCtx, f *core.SecurityFacts) {
	s := f.SSH
	win := f.OS == "windows"
	dropin := "/etc/ssh/sshd_config.d/00-sentinel.conf"
	cmd := func(lines ...string) string {
		if win {
			return "# En C:\\ProgramData\\ssh\\sshd_config (al principio, antes de cualquier Match):\n" + strings.Join(lines, "\n") + "\n# y después, en PowerShell como administrador:\nRestart-Service sshd"
		}
		return fmt.Sprintf("printf '%%s\\n' '%s' | sudo tee -a %s && sudo sshd -t && sudo systemctl reload ssh", strings.Join(lines, "' '"), dropin)
	}
	fixPre := "Antes, probá que entrás con tu llave (ssh -o PasswordAuthentication=no ...), así no te quedás afuera. "
	if !win {
		fixPre += "Va en un archivo de sshd_config.d que empieza con 00 para que gane sobre los demás (sshd se queda con el primer valor que lee). "
	}
	exposed := sshExposed(f)
	where := "solo localmente o por Tailscale"
	if exposed {
		where = "en la red"
	}
	ports := make([]string, len(s.Ports))
	for i, p := range s.Ports {
		ports[i] = strconv.Itoa(p)
	}
	r.Note = fmt.Sprintf("puerto %s, escucha %s (%s)", strings.Join(ports, ", "), where, s.Source)
	// PasswordAuthentication y KbdInteractiveAuthentication son lo mismo (entrar con contraseña)
	// y se arreglan juntos: un solo hallazgo, con el id del primero.
	var pw, pwLines []string
	if yes(s.PasswordAuth) {
		pw = append(pw, "PasswordAuthentication está en yes: se puede entrar adivinando una contraseña")
		pwLines = append(pwLines, "PasswordAuthentication no")
	}
	if yes(s.KbdInteractive) {
		pw = append(pw, "KbdInteractiveAuthentication está en yes: con PAM es otra forma de entrar con contraseña")
		pwLines = append(pwLines, "KbdInteractiveAuthentication no")
	}
	if len(pw) > 0 {
		r.add(sevWarn, "PasswordAuthentication", "SSH acepta contraseñas",
			strings.Join(pw, ". ")+". Con llaves no hay nada que adivinar.",
			fixPre+"Apagá el login con contraseña.", cmd(pwLines...), c.link)
	}
	switch s.PermitRootLogin {
	case "yes":
		sev := sevWarn
		if yes(s.PasswordAuth) {
			sev = sevCrit
		}
		r.add(sev, "PermitRootLogin", "SSH deja entrar como root",
			"PermitRootLogin está en yes: se puede entrar directo como root"+ifStr(yes(s.PasswordAuth), ", y con contraseña")+".",
			fixPre+"Entrá con tu usuario y usá sudo.", cmd("PermitRootLogin no"), c.link)
	}
	if yes(s.PermitEmptyPw) {
		r.add(sevCrit, "PermitEmptyPasswords", "SSH acepta contraseñas vacías",
			"PermitEmptyPasswords está en yes: un usuario sin contraseña entra sin nada.",
			"Apagalo ya.", cmd("PermitEmptyPasswords no"), c.link)
	}
}

func updateFindings(r *run, c hostCtx, u *core.UpdateFacts, k *core.KernelFacts) {
	win := u.Source == "windows"
	var notes []string
	if u.Known {
		// Un solo hallazgo para lo pendiente: el arreglo es el mismo apt upgrade.
		if u.Pending > 0 {
			sev, title := sevInfo, plural(u.Pending, "actualización pendiente", "actualizaciones pendientes")
			detail := "Hay paquetes con versión nueva sin instalar."
			if u.Security > 0 {
				sev = sevWarn
				title = fmt.Sprintf("%s (%d de seguridad)", title, u.Security)
				pkgs := ""
				if len(u.SecurityPkgs) > 0 {
					pkgs = " (" + strings.Join(u.SecurityPkgs, ", ") + ifStr(u.Security > len(u.SecurityPkgs), "…") + ")"
				}
				detail = fmt.Sprintf("Hay %d paquetes con versión nueva sin instalar; %d traen arreglos de seguridad%s.", u.Pending, u.Security, pkgs)
			}
			r.add(sev, "packages", title, detail, "Instalalas.", "sudo apt update && sudo apt upgrade", c.link)
		}
		notes = append(notes, fmt.Sprintf("%d pendientes, %d de seguridad (%s)", u.Pending, u.Security, u.Source))
		if u.CacheAge > 7*86400 {
			notes = append(notes, fmt.Sprintf("la lista de paquetes tiene %d días: puede haber más", u.CacheAge/86400))
		}
	} else if win {
		notes = append(notes, "en Windows no se cuentan las actualizaciones pendientes (preguntarle a Windows Update tarda minutos)")
	}
	if u.Auto != nil && !*u.Auto {
		r.add(sevInfo, "unattended-upgrades", "Sin actualizaciones automáticas de seguridad",
			"unattended-upgrades no está instalado o está apagado: los arreglos de seguridad se instalan solo cuando alguien se acuerda.",
			"Instalalo y prendelo.", "sudo apt install unattended-upgrades && sudo dpkg-reconfigure -plow unattended-upgrades", c.link)
	}
	// "Falta reiniciar" junta los motivos: actualizaciones que lo piden y un kernel más nuevo.
	var why []string
	if u.RebootRequired {
		w := "hay actualizaciones instaladas que recién valen al reiniciar"
		if len(u.RebootPkgs) > 0 {
			w += " (" + strings.Join(u.RebootPkgs, ", ") + ")"
		}
		why = append(why, w)
	}
	if kernelBehind(k) {
		why = append(why, kernelReason(k))
	}
	if len(why) > 0 {
		cmd := "sudo systemctl reboot"
		if win {
			cmd = "Restart-Computer"
		}
		d := strings.Join(why, "; y ")
		r.add(sevWarn, "reboot", "Falta reiniciar", strings.ToUpper(d[:1])+d[1:]+".", "Reiniciá el host cuando puedas.", cmd, c.link)
	}
	r.Note = strings.Join(notes, "; ")
}

func diskRun(r *run, c hostCtx) *run {
	s := c.snap
	if s == nil || s.Metrics.DiskTotal == 0 {
		return r.skip("el host no mandó el disco raíz")
	}
	pct := float64(s.Metrics.DiskUsed) / float64(s.Metrics.DiskTotal) * 100
	r.Note = fmt.Sprintf("disco raíz al %.0f %%", pct)
	if pct >= 90 {
		sev := sevWarn
		if pct >= 97 {
			sev = sevCrit
		}
		r.add(sev, "/", fmt.Sprintf("Disco raíz al %.0f %%", pct),
			"Con el disco lleno fallan las actualizaciones, los logs y las bases de datos (y a veces el login).",
			"Liberá espacio: logs viejos, imágenes de Docker sin usar, caché de apt.",
			"sudo journalctl --vacuum-size=200M && docker system prune && sudo apt clean", c.link)
	}
	return r
}

func fwText(fw *core.FirewallFacts) string {
	t := fw.Tool
	if fw.InputPolicy != "" {
		t += ", policy " + fw.InputPolicy
	}
	if fw.InputRules >= 0 {
		t += ", " + plural(fw.InputRules, "regla", "reglas") + " de entrada"
	}
	return t
}

func profilesText(ps []core.FirewallProfile) string {
	var out []string
	for _, p := range ps {
		s := p.Name + " " + ifStr(p.Enabled, "on")
		if !p.Enabled {
			s = p.Name + " off"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

func yes(v string) bool { return v == "yes" }

func ifStr(c bool, s string) string {
	if c {
		return s
	}
	return ""
}

func nz(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func nonEmpty(ss ...string) []string {
	var out []string
	for _, s := range ss {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// shellQuote pone comillas simples si hace falta.
func shellQuote(s string) string {
	if strings.ContainsAny(s, " '\"$`\\") {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}

func kernelBehind(k *core.KernelFacts) bool {
	return k != nil && k.Newest != "" && secfacts.CompareVersions(k.Newest, k.Running) > 0
}

func kernelReason(k *core.KernelFacts) string {
	return fmt.Sprintf("corre el kernel %s pero está instalado el %s: sus arreglos recién valen al reiniciar", k.Running, k.Newest)
}

// profileList: "el perfil Public" o "los perfiles Domain y Public".
func profileList(ps []string) string {
	if len(ps) == 1 {
		return "el perfil " + ps[0]
	}
	return "los perfiles " + strings.Join(ps[:len(ps)-1], ", ") + " y " + ps[len(ps)-1]
}
