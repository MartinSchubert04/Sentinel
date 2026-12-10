package apps

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"net"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// fsys es lo mínimo que se lee de /proc y /sys. En los tests se usa uno en memoria.
type fsys interface {
	ReadFile(name string) ([]byte, error)
	ReadDir(name string) ([]string, error)
	Readlink(name string) (string, error)
}

type osFS struct{}

func (osFS) ReadFile(n string) ([]byte, error) { return os.ReadFile(n) }
func (osFS) Readlink(n string) (string, error) { return os.Readlink(n) }
func (osFS) ReadDir(n string) ([]string, error) {
	es, err := os.ReadDir(n)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Name()
	}
	return out, nil
}

// sock es un socket TCP en LISTEN leído de /proc/net/tcp{,6}.
type sock struct {
	IP    string
	Port  int
	Inode uint64
}

// parseProcNetTCP lee el formato de /proc/net/tcp y tcp6 y devuelve los sockets en LISTEN.
func parseProcNetTCP(data []byte) []sock {
	var out []sock
	sc := bufio.NewScanner(bytes.NewReader(data))
	first := true
	for sc.Scan() {
		if first { // encabezado
			first = false
			continue
		}
		f := strings.Fields(sc.Text())
		if len(f) < 10 || f[3] != "0A" { // 0A = LISTEN
			continue
		}
		hostHex, portHex, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseUint(portHex, 16, 16)
		if err != nil {
			continue
		}
		ip := parseHexIP(hostHex)
		if ip == nil {
			continue
		}
		inode, _ := strconv.ParseUint(f[9], 10, 64)
		out = append(out, sock{IP: ip.String(), Port: int(port), Inode: inode})
	}
	return out
}

// parseHexIP: el kernel escribe la dirección en palabras de 32 bits en orden del host
// (little-endian en x86 y arm).
func parseHexIP(h string) net.IP {
	b, err := hex.DecodeString(h)
	if err != nil || (len(b) != 4 && len(b) != 16) {
		return nil
	}
	ip := make(net.IP, len(b))
	for i := 0; i < len(b); i += 4 {
		ip[i], ip[i+1], ip[i+2], ip[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	if v4 := ip.To4(); v4 != nil && len(b) == 16 && !ip.Equal(net.IPv6zero) {
		return v4 // ::ffff:a.b.c.d
	}
	return ip
}

// proc es lo que se sabe de un proceso que escucha.
type proc struct {
	Pid     int
	Comm    string
	Cmdline []string
	Cgroup  string // ruta del cgroup v2 ("/system.slice/x.service")
	Start   time.Time
}

// listener es un puerto TCP en LISTEN con el proceso dueño.
type listener struct {
	sock
	proc
}

var reContainerID = regexp.MustCompile(`[0-9a-f]{64}`)

// containerID devuelve el id del contenedor si el cgroup es de Docker.
func (p *proc) containerID() string {
	if !strings.Contains(p.Cgroup, "docker") && !strings.Contains(p.Cgroup, "containerd") {
		return ""
	}
	return reContainerID.FindString(p.Cgroup)
}

// unit devuelve la unidad de systemd del proceso, si es un servicio propio (no cron, ni
// una sesión de usuario, ni un contenedor).
func (p *proc) unit() string {
	leaf := path.Base(p.Cgroup)
	if !strings.HasSuffix(leaf, ".service") || strings.HasPrefix(leaf, "user@") || strings.HasPrefix(leaf, "docker") {
		return ""
	}
	switch strings.TrimSuffix(leaf, ".service") {
	case "cron", "crond", "anacron", "atd", "supervisor", "supervisord", "screen", "tmux", "init", "systemd-logind":
		return ""
	}
	return leaf
}

// scanner lee los sockets en LISTEN y sus procesos.
type scanner struct {
	fs       fsys
	procRoot string // "/proc"
	cgRoot   string // "/sys/fs/cgroup"
	clkTck   float64
	boot     time.Time // cache de btime
}

func newScanner() *scanner {
	return &scanner{fs: osFS{}, procRoot: "/proc", cgRoot: "/sys/fs/cgroup", clkTck: 100}
}

// listeners devuelve los sockets TCP en LISTEN del espacio de red del host con su proceso.
// Los que no tienen dueño visible (de otro namespace) se descartan.
func (s *scanner) listeners() ([]listener, error) {
	var socks []sock
	var firstErr error
	for _, f := range []string{"net/tcp", "net/tcp6"} {
		b, err := s.fs.ReadFile(path.Join(s.procRoot, f))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		socks = append(socks, parseProcNetTCP(b)...)
	}
	if len(socks) == 0 {
		return nil, firstErr
	}
	want := map[uint64]bool{}
	for _, sk := range socks {
		if sk.Inode != 0 {
			want[sk.Inode] = true
		}
	}
	owner := s.socketOwners(want)
	procs := map[int]*proc{}
	var out []listener
	for _, sk := range socks {
		pid, ok := owner[sk.Inode]
		if !ok {
			continue
		}
		p, ok := procs[pid]
		if !ok {
			p = s.readProc(pid)
			procs[pid] = p
		}
		if p == nil {
			continue
		}
		out = append(out, listener{sock: sk, proc: *p})
	}
	return out, nil
}

// socketOwners recorre /proc/<pid>/fd buscando los inodos pedidos.
func (s *scanner) socketOwners(want map[uint64]bool) map[uint64]int {
	owner := map[uint64]int{}
	pids, err := s.fs.ReadDir(s.procRoot)
	if err != nil {
		return owner
	}
	for _, d := range pids {
		pid, err := strconv.Atoi(d)
		if err != nil {
			continue
		}
		fdDir := path.Join(s.procRoot, d, "fd")
		fds, err := s.fs.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			l, err := s.fs.Readlink(path.Join(fdDir, fd))
			if err != nil || !strings.HasPrefix(l, "socket:[") {
				continue
			}
			ino, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(l, "socket:["), "]"), 10, 64)
			if err != nil || !want[ino] {
				continue
			}
			// el socket puede estar heredado por varios procesos: gana el pid más chico (el padre)
			if old, ok := owner[ino]; !ok || pid < old {
				owner[ino] = pid
			}
		}
	}
	return owner
}

func (s *scanner) readProc(pid int) *proc {
	dir := path.Join(s.procRoot, strconv.Itoa(pid))
	comm, err := s.fs.ReadFile(path.Join(dir, "comm"))
	if err != nil {
		return nil
	}
	p := &proc{Pid: pid, Comm: strings.TrimSpace(string(comm))}
	if b, err := s.fs.ReadFile(path.Join(dir, "cmdline")); err == nil {
		for _, a := range strings.Split(strings.TrimRight(string(b), "\x00"), "\x00") {
			if a != "" {
				p.Cmdline = append(p.Cmdline, a)
			}
		}
	}
	if b, err := s.fs.ReadFile(path.Join(dir, "cgroup")); err == nil {
		p.Cgroup = parseCgroup(b)
	}
	if b, err := s.fs.ReadFile(path.Join(dir, "stat")); err == nil {
		p.Start = s.startTime(b)
	}
	return p
}

// parseCgroup devuelve la ruta del cgroup v2 ("0::/ruta"); en sistemas híbridos, la de
// name=systemd.
func parseCgroup(b []byte) string {
	var v1 string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		if parts[0] == "0" && parts[1] == "" {
			return parts[2]
		}
		if parts[1] == "name=systemd" {
			v1 = parts[2]
		}
	}
	return v1
}

// startTime lee el campo 22 de /proc/<pid>/stat (arranque en ticks desde el boot).
func (s *scanner) startTime(stat []byte) time.Time {
	str := string(stat)
	i := strings.LastIndex(str, ")")
	if i < 0 {
		return time.Time{}
	}
	f := strings.Fields(str[i+1:])
	// después del ")" el primer campo es el 3 (state): el 22 queda en el índice 19
	if len(f) < 20 {
		return time.Time{}
	}
	ticks, err := strconv.ParseFloat(f[19], 64)
	if err != nil {
		return time.Time{}
	}
	boot := s.bootTime()
	if boot.IsZero() {
		return time.Time{}
	}
	return boot.Add(time.Duration(ticks / s.clkTck * float64(time.Second)))
}

func (s *scanner) bootTime() time.Time {
	if !s.boot.IsZero() {
		return s.boot
	}
	b, err := s.fs.ReadFile(path.Join(s.procRoot, "stat"))
	if err != nil {
		return time.Time{}
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				s.boot = time.Unix(n, 0)
			}
		}
	}
	return s.boot
}

// cgroupOf devuelve el cgroup de un pid (para los contenedores, con el pid del inspect).
func (s *scanner) cgroupOf(pid int) string {
	if pid <= 0 {
		return ""
	}
	b, err := s.fs.ReadFile(path.Join(s.procRoot, strconv.Itoa(pid), "cgroup"))
	if err != nil {
		return ""
	}
	return parseCgroup(b)
}

// cgroupUsage lee el uso acumulado de CPU (µs) y la memoria actual (bytes) de un cgroup v2.
func (s *scanner) cgroupUsage(cg string) (cpuUsec uint64, mem uint64, ok bool) {
	if cg == "" || cg == "/" {
		return 0, 0, false
	}
	dir := path.Join(s.cgRoot, cg)
	b, err := s.fs.ReadFile(path.Join(dir, "cpu.stat"))
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "usage_usec "); ok {
			cpuUsec, _ = strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		}
	}
	if b, err := s.fs.ReadFile(path.Join(dir, "memory.current")); err == nil {
		mem, _ = strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	}
	return cpuUsec, mem, true
}

// procDisplayName arma un nombre para un proceso nativo. Para intérpretes (python, node,
// java...) usa el módulo o el script en vez del nombre del intérprete.
func procDisplayName(comm string, cmdline []string) string {
	base := comm
	if len(cmdline) > 0 {
		base = path.Base(cmdline[0])
	}
	if !isInterpreter(base) && !isInterpreter(comm) {
		return comm
	}
	args := cmdline
	if len(args) > 0 {
		args = args[1:]
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case (a == "-m" || a == "-jar") && i+1 < len(args):
			n := args[i+1]
			if a == "-m" {
				n, _, _ = strings.Cut(n, ".")
			} else {
				n = strings.TrimSuffix(path.Base(n), ".jar")
			}
			return n
		case strings.HasPrefix(a, "-"):
			continue
		default:
			n := path.Base(a)
			n = strings.TrimSuffix(n, path.Ext(n))
			if genericScript[n] {
				if dir := path.Base(path.Dir(a)); dir != "." && dir != "/" && dir != "" {
					return dir
				}
			}
			return n
		}
	}
	return comm
}

var genericScript = map[string]bool{
	"main": true, "server": true, "app": true, "index": true, "run": true, "start": true,
	"__main__": true, "manage": true, "serve": true, "cli": true, "bot": true, "worker": true,
}

func isInterpreter(n string) bool {
	n = strings.ToLower(n)
	for _, p := range []string{"python", "node", "nodejs", "java", "ruby", "perl", "php", "bun", "deno", "dotnet", "uv"} {
		if n == p || (strings.HasPrefix(n, p) && strings.Trim(n[len(p):], "0123456789.") == "") {
			return true
		}
	}
	return false
}
