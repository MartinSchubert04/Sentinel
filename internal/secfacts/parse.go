// Package secfacts junta los hechos de seguridad de un equipo (core.SecurityFacts): puertos que
// escuchan, SSH, firewall, actualizaciones, kernel, usuarios, permisos de archivos sensibles,
// hora, Defender y los containers de Docker. Lo usan el agente (cuando el server lo pide, cada
// security.every) y el módulo security para el server mismo.
//
// Todo es de solo lectura: lee archivos y corre comandos que solo miran (ss, sshd -T, apt list,
// nft list ruleset, timedatectl show, la API de Docker con GET). No escribe nada, no actualiza
// la caché de apt y no necesita más permisos que los que ya tiene el proceso: lo que no se
// puede leer queda anotado en Errors. De /etc/shadow solo se mira si el campo de la contraseña
// está vacío o bloqueado (el hash no sale de la función que lo lee), y de los archivos
// sensibles solo la ruta y los permisos.
//
// Acá están los parsers, que no dependen del sistema y se prueban con fixtures; la lectura
// está en linux.go, windows.go y docker.go.
package secfacts

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"net"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// ---------- ss ----------

var reSSUser = regexp.MustCompile(`\("([^"]*)",pid=(\d+)`)

// ParseSS lee la salida de `ss -Htulpn` (sin encabezado): TCP en LISTEN y UDP sin conectar.
func ParseSS(out []byte) []core.ListenSock {
	var res []core.ListenSock
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 {
			continue
		}
		proto := strings.ToLower(f[0])
		state := f[1]
		local := f[4]
		if proto == "netid" {
			continue // encabezado, si vino
		}
		switch {
		case proto == "tcp" && state == "LISTEN":
		case proto == "udp" && (state == "UNCONN" || state == "LISTEN"):
		default:
			continue
		}
		addr, port := splitSSAddr(local)
		if port <= 0 {
			continue
		}
		s := core.ListenSock{Proto: proto, Addr: addr, Port: port}
		if len(f) > 6 {
			if m := reSSUser.FindStringSubmatch(strings.Join(f[6:], " ")); m != nil {
				s.Process = m[1]
				s.PID, _ = strconv.Atoi(m[2])
			}
		}
		k := s.Proto + "|" + s.Addr + "|" + strconv.Itoa(s.Port) + "|" + s.Process
		if seen[k] {
			continue
		}
		seen[k] = true
		res = append(res, s)
	}
	return res
}

// splitSSAddr separa "0.0.0.0:22", "[::]:22", "*:80", "127.0.0.53%lo:53", "[fe80::1]%eth0:546".
func splitSSAddr(s string) (string, int) {
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return "", 0
	}
	port, err := strconv.Atoi(s[i+1:])
	if err != nil {
		return "", 0
	}
	host := s[:i]
	if j := strings.IndexByte(host, '%'); j >= 0 {
		host = host[:j]
	}
	host = strings.Trim(host, "[]")
	if host == "*" {
		host = "::" // todas las interfaces, v4 y v6
	}
	if strings.HasPrefix(host, "::ffff:") && net.ParseIP(host) != nil && net.ParseIP(host).To4() != nil {
		host = net.ParseIP(host).To4().String()
	}
	return host, port
}

// ParseProcNet lee /proc/net/{tcp,tcp6,udp,udp6} (cuando no hay ss): sin el proceso.
func ParseProcNet(data []byte, proto string) []core.ListenSock {
	var res []core.ListenSock
	sc := bufio.NewScanner(bytes.NewReader(data))
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		f := strings.Fields(sc.Text())
		if len(f) < 4 {
			continue
		}
		st := f[3]
		if proto == "tcp" && st != "0A" || proto == "udp" && st != "07" {
			continue
		}
		if proto == "udp" && !strings.HasSuffix(f[2], ":0000") {
			continue // UDP conectado: no espera a nadie
		}
		h, p, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseUint(p, 16, 16)
		if err != nil || port == 0 {
			continue
		}
		ip := parseHexIP(h)
		if ip == nil {
			continue
		}
		res = append(res, core.ListenSock{Proto: proto, Addr: ip.String(), Port: int(port)})
	}
	return res
}

// parseHexIP lee la IP de /proc/net/*: 4 bytes (v4) o 16 (v6) en grupos de 32 bits en el
// orden de la máquina (little endian en amd64 y arm64).
func parseHexIP(h string) net.IP {
	b, err := hex.DecodeString(h)
	if err != nil || (len(b) != 4 && len(b) != 16) {
		return nil
	}
	ip := make(net.IP, len(b))
	for i := 0; i < len(b); i += 4 {
		ip[i], ip[i+1], ip[i+2], ip[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	if len(ip) == 16 {
		if v4 := ip.To4(); v4 != nil && !ip.Equal(net.IPv6zero) {
			return v4
		}
	}
	return ip
}

// ---------- sshd ----------

// ParseSSHDT lee la salida de `sshd -T` (la configuración efectiva, en minúsculas).
func ParseSSHDT(out []byte) *core.SSHFacts {
	f := &core.SSHFacts{Source: "sshd -T"}
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		v = strings.ToLower(strings.TrimSpace(v))
		switch strings.ToLower(k) {
		case "port":
			if n, err := strconv.Atoi(v); err == nil && !slices.Contains(f.Ports, n) {
				f.Ports = append(f.Ports, n)
			}
		case "passwordauthentication":
			f.PasswordAuth = v
		case "permitrootlogin":
			f.PermitRootLogin = normRootLogin(v)
		case "kbdinteractiveauthentication", "challengeresponseauthentication":
			if f.KbdInteractive == "" || strings.ToLower(k) == "kbdinteractiveauthentication" {
				f.KbdInteractive = v
			}
		case "pubkeyauthentication":
			f.PubkeyAuth = v
		case "permitemptypasswords":
			f.PermitEmptyPw = v
		}
	}
	if len(f.Ports) == 0 && f.PasswordAuth == "" {
		return nil
	}
	return f
}

// normRootLogin: "without-password" es el nombre viejo de "prohibit-password".
func normRootLogin(v string) string {
	if v == "without-password" {
		return "prohibit-password"
	}
	return v
}

// SSHConfigReader es lo que necesita ParseSSHDConfig para leer los archivos (en los tests, en
// memoria).
type SSHConfigReader struct {
	ReadFile func(name string) ([]byte, error)
	Glob     func(pattern string) ([]string, error)
}

// ParseSSHDConfig arma la configuración efectiva leyendo sshd_config y lo que incluye (Include,
// con comodines, relativo a /etc/ssh). Como sshd, vale el primer valor que aparece; lo que está
// dentro de un bloque Match no cuenta (vale solo para algunos usuarios). Lo que no aparece toma
// el valor por defecto de OpenSSH. ok=false si no se pudo leer el archivo principal.
func ParseSSHDConfig(file string, rd SSHConfigReader) (*core.SSHFacts, bool) {
	vals := map[string]string{}
	var ports []int
	inMatch := false
	depth := 0
	var walk func(name string) bool
	walk = func(name string) bool {
		b, err := rd.ReadFile(name)
		if err != nil {
			return false
		}
		depth++
		defer func() { depth-- }()
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v := splitKV(line)
			k = strings.ToLower(k)
			if k == "match" {
				inMatch = true
				continue
			}
			if inMatch {
				continue
			}
			switch k {
			case "include":
				if depth > 8 {
					continue
				}
				for _, pat := range strings.Fields(v) {
					if !path.IsAbs(pat) {
						pat = "/etc/ssh/" + pat
					}
					names, _ := rd.Glob(pat)
					slices.Sort(names)
					for _, n := range names {
						walk(n)
					}
				}
			case "port":
				// Port se puede repetir: todos valen (salvo que haya ListenAddress con puerto).
				for _, p := range strings.Fields(v) {
					if n, err := strconv.Atoi(p); err == nil && !slices.Contains(ports, n) {
						ports = append(ports, n)
					}
				}
			default:
				if _, ok := vals[k]; !ok {
					vals[k] = strings.ToLower(strings.TrimSpace(v))
				}
			}
		}
		return true
	}
	if !walk(file) {
		return nil, false
	}
	get := func(def string, keys ...string) string {
		for _, k := range keys {
			if v, ok := vals[k]; ok && v != "" {
				return strings.Fields(v)[0]
			}
		}
		return def
	}
	if len(ports) == 0 {
		ports = []int{22}
	}
	return &core.SSHFacts{
		Source:          "sshd_config",
		Ports:           ports,
		PasswordAuth:    get("yes", "passwordauthentication"),
		PermitRootLogin: normRootLogin(get("prohibit-password", "permitrootlogin")),
		KbdInteractive:  get("yes", "kbdinteractiveauthentication", "challengeresponseauthentication"),
		PubkeyAuth:      get("yes", "pubkeyauthentication"),
		PermitEmptyPw:   get("no", "permitemptypasswords"),
	}, true
}

// splitKV separa "Clave valor" o "Clave=valor".
func splitKV(line string) (string, string) {
	i := strings.IndexAny(line, " \t=")
	if i < 0 {
		return line, ""
	}
	return line[:i], strings.TrimLeft(line[i:], " \t=")
}

// ---------- apt ----------

// ParseAptUpgradable lee `apt list --upgradable`: cuántos paquetes tienen versión nueva y
// cuáles vienen de un repositorio de seguridad (suite *-security).
func ParseAptUpgradable(out []byte) (pending, security int, secPkgs []string) {
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "[upgradable from") {
			continue
		}
		name, rest, ok := strings.Cut(line, "/")
		if !ok {
			continue
		}
		pending++
		suites, _, _ := strings.Cut(rest, " ")
		for _, s := range strings.Split(suites, ",") {
			if strings.HasSuffix(s, "-security") || s == "security" {
				security++
				if len(secPkgs) < 20 {
					secPkgs = append(secPkgs, name)
				}
				break
			}
		}
	}
	return
}

var (
	reUNAvail = regexp.MustCompile(`(?m)^(\d+) (?:update|updates|package|packages) can be (?:applied|updated)`)
	reUNSec   = regexp.MustCompile(`(?m)^(\d+) (?:of these )?updates? (?:is a |are )?(?:standard )?security updates?`)
)

// ParseUpdateNotifier lee /var/lib/update-notifier/updates-available (Ubuntu). ok=false si no
// se entiende (por ejemplo, en otro idioma).
func ParseUpdateNotifier(b []byte) (pending, security int, ok bool) {
	s := string(b)
	if strings.TrimSpace(s) == "" {
		return 0, 0, true // sin nada pendiente el archivo queda vacío
	}
	if m := reUNAvail.FindStringSubmatch(s); m != nil {
		pending, _ = strconv.Atoi(m[1])
		ok = true
	}
	if m := reUNSec.FindStringSubmatch(s); m != nil {
		security, _ = strconv.Atoi(m[1])
		ok = true
	}
	return
}

var reAptPeriodic = regexp.MustCompile(`APT::Periodic::Unattended-Upgrade\s+"([^"]*)"`)

// ParseAptPeriodic devuelve el valor de APT::Periodic::Unattended-Upgrade en un archivo de
// apt.conf.d ("" si no está). El último archivo que lo define gana.
func ParseAptPeriodic(b []byte) string {
	v := ""
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "//") || strings.HasPrefix(line, "#") {
			continue
		}
		if m := reAptPeriodic.FindStringSubmatch(line); m != nil {
			v = m[1]
		}
	}
	return v
}

// ---------- usuarios ----------

// ParsePasswd devuelve los usuarios con UID 0 que no son root y los que tienen shell de login.
func ParsePasswd(b []byte) (extraUID0 []string, loginShell map[string]bool) {
	loginShell = map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) < 7 || strings.HasPrefix(f[0], "#") {
			continue
		}
		if f[2] == "0" && f[0] != "root" {
			extraUID0 = append(extraUID0, f[0])
		}
		if isLoginShell(f[6]) {
			loginShell[f[0]] = true
		}
	}
	return
}

func isLoginShell(sh string) bool {
	base := path.Base(strings.TrimSpace(sh))
	switch base {
	case "nologin", "false", "sync", "halt", "shutdown", "true":
		return false
	}
	return true // vacío = /bin/sh
}

// ShadowEmpty devuelve los usuarios de /etc/shadow con el campo de la contraseña vacío (entran
// sin contraseña). El campo nunca sale de esta función: solo se mira si está vacío.
func ShadowEmpty(b []byte) []string {
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		name, rest, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok || name == "" {
			continue
		}
		pw, _, _ := strings.Cut(rest, ":")
		if pw == "" {
			out = append(out, name)
		}
	}
	return out
}

// ---------- firewall ----------

// ParseUFWConf: ENABLED=yes en /etc/ufw/ufw.conf.
func ParseUFWConf(b []byte) bool {
	return confValue(b, "ENABLED") == "yes"
}

// ParseUFWDefault: DEFAULT_INPUT_POLICY de /etc/default/ufw, en minúsculas.
func ParseUFWDefault(b []byte) string {
	return strings.ToLower(confValue(b, "DEFAULT_INPUT_POLICY"))
}

func confValue(b []byte, key string) string {
	v := ""
	for _, line := range strings.Split(string(b), "\n") {
		k, val, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.TrimSpace(k) == key {
			v = strings.Trim(strings.TrimSpace(val), `"'`)
		}
	}
	return v
}

// ParseNftRuleset lee `nft list ruleset`: cuántas reglas hay en las cadenas enganchadas a
// input y la policy (drop si alguna de esas cadenas descarta por defecto: en nftables un paquete
// tiene que pasar todas las cadenas base del hook).
func ParseNftRuleset(out []byte) (rules int, policy string, found bool) {
	inChain, isInput := false, false
	policy = "accept"
	reHook := regexp.MustCompile(`type\s+filter\s+hook\s+input\b`)
	rePolicy := regexp.MustCompile(`policy\s+(\w+)`)
	for _, line := range strings.Split(string(out), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "chain ") && strings.HasSuffix(t, "{"):
			inChain, isInput = true, false
		case !inChain:
		case t == "}":
			inChain, isInput = false, false
		case strings.HasPrefix(t, "type "):
			if reHook.MatchString(t) {
				isInput, found = true, true
				if m := rePolicy.FindStringSubmatch(t); m != nil && m[1] != "accept" {
					policy = m[1]
				}
			}
		case t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "comment "):
		default:
			if isInput {
				rules++
			}
		}
	}
	if !found {
		policy = ""
	}
	return
}

// ParseIptables lee `iptables -S`: la policy de INPUT y cuántas reglas tiene.
func ParseIptables(out []byte) (rules int, policy string) {
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && f[0] == "-P" && f[1] == "INPUT" {
			policy = strings.ToLower(f[2])
		}
		if len(f) >= 2 && f[0] == "-A" && f[1] == "INPUT" {
			rules++
		}
	}
	return
}

// ---------- hora ----------

// ParseChrony lee `chronyc tracking`: sincronizado si "Leap status" es Normal.
func ParseChrony(out []byte) (synced bool, ok bool) {
	for _, line := range strings.Split(string(out), "\n") {
		k, v, found := strings.Cut(line, ":")
		if found && strings.TrimSpace(k) == "Leap status" {
			return strings.TrimSpace(v) == "Normal", true
		}
	}
	return false, false
}

// ---------- kernel ----------

// CompareVersions compara versiones como "6.8.0-51-generic" por sus números: -1, 0 o 1.
func CompareVersions(a, b string) int {
	na, nb := nums(a), nums(b)
	for i := 0; i < min(len(na), len(nb)); i++ {
		if na[i] != nb[i] {
			if na[i] < nb[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(na) < len(nb):
		return -1
	case len(na) > len(nb):
		return 1
	}
	return 0
}

var reNum = regexp.MustCompile(`\d+`)

func nums(s string) []int {
	var out []int
	for _, m := range reNum.FindAllString(s, -1) {
		n, _ := strconv.Atoi(m)
		out = append(out, n)
	}
	return out
}

// NewestKernel devuelve la versión más nueva de una lista de nombres de /boot (vmlinuz-<v>).
func NewestKernel(names []string) string {
	best := ""
	for _, n := range names {
		v, ok := strings.CutPrefix(n, "vmlinuz-")
		if !ok || strings.HasSuffix(v, ".old") || v == "" {
			continue
		}
		if best == "" || CompareVersions(v, best) > 0 {
			best = v
		}
	}
	return best
}

// ---------- procesos ----------

// IntrusionFromComms dice si entre los nombres de procesos (/proc/*/comm) hay fail2ban o
// CrowdSec.
func IntrusionFromComms(comms []string) core.IntrusionFacts {
	var f core.IntrusionFacts
	for _, c := range comms {
		c = strings.TrimSpace(c)
		switch {
		case strings.HasPrefix(c, "fail2ban"):
			f.Fail2ban = true
		case c == "crowdsec":
			f.CrowdSec = true
		}
	}
	return f
}
