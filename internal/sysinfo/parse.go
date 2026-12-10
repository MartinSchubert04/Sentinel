package sysinfo

// Parsers de los formatos de /proc y /sys. Trabajan sobre []byte sin pasar a string ni
// partir en líneas con bufio.Scanner: el resumen se lee cada 10 s y en el hub cada
// asignación cuenta. No dependen del sistema operativo para poder probarlos en cualquiera.

import "strings"

// cpuTimes son los ticks acumulados de una línea "cpu" de /proc/stat.
type cpuTimes struct{ idle, total uint64 }

// usage devuelve el % de uso (0..100) entre dos lecturas.
func (a cpuTimes) usage(prev cpuTimes) float64 {
	if a.total <= prev.total || a.idle < prev.idle {
		return 0
	}
	u := 100 * (1 - float64(a.idle-prev.idle)/float64(a.total-prev.total))
	return min(max(u, 0), 100)
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// field devuelve el campo que empieza en o después de i (separado por espacios) y la
// posición siguiente. f vacío = no hay más campos en b.
func field(b []byte, i int) (f []byte, next int) {
	for i < len(b) && isSpace(b[i]) {
		i++
	}
	j := i
	for j < len(b) && !isSpace(b[j]) {
		j++
	}
	return b[i:j], j
}

// eachLine llama a fn con cada línea de b (sin el \n). Si fn devuelve false, corta.
func eachLine(b []byte, fn func(line []byte) bool) {
	for len(b) > 0 {
		i := 0
		for i < len(b) && b[i] != '\n' {
			i++
		}
		if !fn(b[:i]) {
			return
		}
		if i == len(b) {
			return
		}
		b = b[i+1:]
	}
}

// atou lee un entero sin signo decimal; se detiene en el primer carácter que no es dígito.
func atou(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			break
		}
		v = v*10 + uint64(c-'0')
	}
	return v
}

// atoi lee un entero decimal con signo opcional.
func atoi(b []byte) int64 {
	if len(b) > 0 && b[0] == '-' {
		return -int64(atou(b[1:]))
	}
	return int64(atou(b))
}

// atof lee un decimal simple como "0.15" o "12345.67" (lo que hay en loadavg y uptime).
func atof(b []byte) float64 {
	var v float64
	i := 0
	for ; i < len(b) && b[i] >= '0' && b[i] <= '9'; i++ {
		v = v*10 + float64(b[i]-'0')
	}
	if i < len(b) && b[i] == '.' {
		f := 0.1
		for i++; i < len(b) && b[i] >= '0' && b[i] <= '9'; i++ {
			v += float64(b[i]-'0') * f
			f /= 10
		}
	}
	return v
}

func hasPrefix(b []byte, p string) bool { return len(b) >= len(p) && string(b[:len(p)]) == p }

// parseStat lee /proc/stat: la línea "cpu" total, las de cada núcleo (solo si cores no es
// nil: se agregan a cores[:0]) y btime (arranque del sistema, epoch en segundos).
func parseStat(b []byte, cores []cpuTimes) (total cpuTimes, outCores []cpuTimes, btime uint64) {
	if cores != nil {
		cores = cores[:0]
	}
	eachLine(b, func(l []byte) bool {
		switch {
		case hasPrefix(l, "cpu"):
			if len(l) > 3 && l[3] != ' ' && cores == nil {
				return true // núcleo y no se pidieron
			}
			name, i := field(l, 0)
			var t cpuTimes
			// user nice system idle iowait irq softirq steal (guest ya está dentro de user)
			for k := 0; k < 8; k++ {
				var f []byte
				f, i = field(l, i)
				if len(f) == 0 {
					break
				}
				v := atou(f)
				t.total += v
				if k == 3 || k == 4 {
					t.idle += v
				}
			}
			if len(name) == 3 {
				total = t
			} else {
				cores = append(cores, t)
			}
		case hasPrefix(l, "btime "):
			f, _ := field(l, 5)
			btime = atou(f)
			return false // después de btime ya no hay nada que interese
		}
		return true
	})
	return total, cores, btime
}

// memInfo es lo que interesa de /proc/meminfo, en bytes.
type memInfo struct {
	Total, Free, Avail, Buffers, Cached, SReclaimable, Shmem, SwapTotal, SwapFree uint64
}

func parseMeminfo(b []byte) (m memInfo) {
	eachLine(b, func(l []byte) bool {
		k, i := field(l, 0)
		v, _ := field(l, i)
		n := atou(v) * 1024 // vienen en kB
		switch string(k) {  // el compilador no asigna para este switch
		case "MemTotal:":
			m.Total = n
		case "MemFree:":
			m.Free = n
		case "MemAvailable:":
			m.Avail = n
		case "Buffers:":
			m.Buffers = n
		case "Cached:":
			m.Cached = n
		case "SReclaimable:":
			m.SReclaimable = n
		case "Shmem:":
			m.Shmem = n
		case "SwapTotal:":
			m.SwapTotal = n
		case "SwapFree:":
			m.SwapFree = n
		}
		return true
	})
	return
}

// firstFloat lee el primer número de un archivo como /proc/loadavg o /proc/uptime.
func firstFloat(b []byte) float64 {
	f, _ := field(b, 0)
	return atof(f)
}

// parseNetDev recorre /proc/net/dev llamando a fn con cada interfaz y sus bytes recibidos
// y enviados.
func parseNetDev(b []byte, fn func(name []byte, rx, tx uint64)) {
	eachLine(b, func(l []byte) bool {
		c := -1
		for i, ch := range l {
			if ch == ':' {
				c = i
				break
			}
		}
		if c < 0 {
			return true // encabezados
		}
		name, _ := field(l[:c], 0)
		i := c + 1
		var rx, tx uint64
		for k := 0; k < 9; k++ {
			var f []byte
			f, i = field(l, i)
			switch k {
			case 0:
				rx = atou(f)
			case 8:
				tx = atou(f)
			}
		}
		fn(name, rx, tx)
		return true
	})
}

// netVirtual dice si una interfaz es virtual o de túnel: no se cuenta en la red total para
// no contar dos veces el mismo tráfico (el de los contenedores o el de Tailscale ya pasa
// por la placa física).
func netVirtual(name []byte) bool {
	for _, p := range virtualIfaces {
		if hasPrefix(name, p) {
			return true
		}
	}
	return string(name) == "lo"
}

var virtualIfaces = []string{"veth", "docker", "br-", "virbr", "vnet", "tailscale", "tun", "tap", "wg", "zt", "cni", "flannel", "cali", "kube", "lxc", "dummy", "bond"}

// parseDiskstats recorre /proc/diskstats: nombre del dispositivo y sectores (de 512 bytes)
// leídos y escritos.
func parseDiskstats(b []byte, fn func(name []byte, rd, wr uint64)) {
	eachLine(b, func(l []byte) bool {
		// major minor name reads merged sectors ms writes merged sectors ...
		var f, name []byte
		i := 0
		var rd, wr uint64
		for k := 0; k < 10; k++ {
			f, i = field(l, i)
			switch k {
			case 2:
				name = f
			case 5:
				rd = atou(f)
			case 9:
				wr = atou(f)
			}
		}
		if len(name) > 0 {
			fn(name, rd, wr)
		}
		return true
	})
}

// pidStat es lo que interesa de /proc/<pid>/stat.
type pidStat struct {
	Comm         []byte // apunta dentro del buffer leído
	UTime, STime uint64 // ticks
	Start        uint64 // ticks desde el arranque
	RSSPages     uint64
}

// parsePidStat lee /proc/<pid>/stat. comm puede tener espacios y paréntesis: se corta en
// el último ')'.
func parsePidStat(b []byte) (s pidStat, ok bool) {
	open, close := -1, -1
	for i, c := range b {
		if c == '(' && open < 0 {
			open = i
		}
		if c == ')' {
			close = i
		}
	}
	if open < 0 || close < open {
		return s, false
	}
	s.Comm = b[open+1 : close]
	// Después de ')': state(3) ppid(4) ... utime(14) stime(15) ... starttime(22) vsize(23) rss(24)
	i := close + 1
	for k := 3; k <= 24; k++ {
		var f []byte
		f, i = field(b, i)
		if len(f) == 0 {
			return s, false
		}
		switch k {
		case 14:
			s.UTime = atou(f)
		case 15:
			s.STime = atou(f)
		case 22:
			s.Start = atou(f)
		case 24:
			s.RSSPages = atou(f)
		}
	}
	return s, true
}

// cgMem es lo que interesa del memory.stat de un cgroup v2, en bytes.
type cgMem struct{ Anon, Kernel, Shmem, InactiveFile uint64 }

// Own es la memoria propia del cgroup: procesos, kernel a su nombre y compartida. Sin la
// caché de archivos, que tampoco cuenta como "en uso" en el total.
func (m cgMem) Own() uint64 { return m.Anon + m.Kernel + m.Shmem }

func parseMemStat(b []byte) (m cgMem) {
	eachLine(b, func(l []byte) bool {
		k, i := field(l, 0)
		v, _ := field(l, i)
		switch string(k) {
		case "anon":
			m.Anon = atou(v)
		case "kernel":
			m.Kernel = atou(v)
		case "shmem":
			m.Shmem = atou(v)
		case "inactive_file":
			m.InactiveFile = atou(v)
		}
		return true
	})
	return
}

// parseCPUStatUsage devuelve usage_usec del cpu.stat de un cgroup v2.
func parseCPUStatUsage(b []byte) uint64 {
	var u uint64
	eachLine(b, func(l []byte) bool {
		if hasPrefix(l, "usage_usec ") {
			f, _ := field(l, 11)
			u = atou(f)
			return false
		}
		return true
	})
	return u
}

// containerID saca el id de Docker de un camino de cgroup (de /proc/<pid>/cgroup o el nombre
// de una carpeta): "…/docker-<id>.scope" (driver systemd) o "…/docker/<id>" (cgroupfs).
func containerID(p string) string {
	if i := strings.LastIndex(p, "docker-"); i >= 0 {
		id := p[i+7:]
		if j := strings.IndexByte(id, '.'); j > 0 {
			id = id[:j]
		}
		if isHexID(id) {
			return id
		}
	}
	if i := strings.LastIndex(p, "/docker/"); i >= 0 {
		id := p[i+8:]
		if j := strings.IndexAny(id, "/\n"); j > 0 {
			id = id[:j]
		}
		if isHexID(id) {
			return id
		}
	}
	return ""
}

func isHexID(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// mountEntry es una línea de /proc/mounts.
type mountEntry struct{ Dev, Mount, FS string }

// realFS son los sistemas de archivos de discos (sin tmpfs, overlay, proc, etc.).
var realFS = map[string]bool{"ext4": true, "ext3": true, "ext2": true, "xfs": true, "btrfs": true, "f2fs": true,
	"ntfs3": true, "ntfs": true, "fuseblk": true, "exfat": true, "vfat": true, "zfs": true}

// parseMounts devuelve los montajes de discos reales, sin /boot ni el mismo dispositivo dos
// veces (bind mounts, subvolúmenes).
func parseMounts(b []byte) []mountEntry {
	var out []mountEntry
	seen := map[string]bool{}
	eachLine(b, func(l []byte) bool {
		dev, i := field(l, 0)
		mnt, i := field(l, i)
		fs, _ := field(l, i)
		if !realFS[string(fs)] || seen[string(dev)] || (!hasPrefix(dev, "/dev/") && string(fs) != "zfs") {
			return true
		}
		m := unescapeMount(string(mnt))
		if strings.HasPrefix(m, "/boot") || strings.HasPrefix(m, "/snap/") {
			return true
		}
		seen[string(dev)] = true
		out = append(out, mountEntry{Dev: string(dev), Mount: m, FS: string(fs)})
		return true
	})
	return out
}

// unescapeMount deshace los escapes octales de /proc/mounts (\040 = espacio).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			v := (s[i+1]-'0')*64 + (s[i+2]-'0')*8 + (s[i+3] - '0')
			b.WriteByte(v)
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// healthFromStatus saca el estado de salud del texto Status de Docker ("Up 3 hours (healthy)").
func healthFromStatus(status string) string {
	switch {
	case strings.Contains(status, "(healthy)"):
		return "healthy"
	case strings.Contains(status, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(status, "(health: starting)"):
		return "starting"
	}
	return ""
}

// cgroupPath saca el camino del cgroup v2 de /proc/<pid>/cgroup (la línea "0::/camino").
func cgroupPath(b []byte) string {
	var p string
	eachLine(b, func(l []byte) bool {
		if hasPrefix(l, "0::") {
			p = string(l[3:])
			return false
		}
		return true
	})
	return p
}

// classifyCgroup ubica un cgroup ("/system.slice/x.service", "/user.slice/…/app.slice/y.scope")
// en una categoría del desglose de RAM y devuelve el nombre de su unidad de systemd (la
// hoja), sin el número de instancia de los scopes ("app-touchkio-1234.scope" ->
// "app-touchkio.scope"). Los contenedores no tienen unidad: van todos juntos.
func classifyCgroup(path string) (cat, unit string) {
	if containerID(path) != "" {
		return "contenedores", ""
	}
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		unit = path[i+1:]
	}
	if base, ok := strings.CutSuffix(unit, ".scope"); ok {
		if j := strings.LastIndexByte(base, '-'); j > 0 && atou([]byte(base[j+1:])) > 0 {
			unit = base[:j] + ".scope"
		}
	}
	if !strings.HasSuffix(unit, ".service") && !strings.HasSuffix(unit, ".scope") {
		unit = ""
	}
	switch {
	case unit == "docker.service" || unit == "containerd.service":
		return "docker", unit
	case strings.HasPrefix(path, "/user.slice"):
		return "sesiones", unit
	}
	return "servicios", unit
}
