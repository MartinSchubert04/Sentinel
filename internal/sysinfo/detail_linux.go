package sysinfo

import (
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// detail guarda lo que hace falta entre dos HostDetail para sacar ritmos (CPU por núcleo y
// por proceso, disco, red, contenedores) y lo que se cachea (nombre de la CPU, sensores, IPs).
// Solo existe si alguna vez se pidió el detalle.
type detail struct {
	at time.Time

	cores    []cpuTimes
	coresCur []cpuTimes
	btime    uint64

	cpuName string

	mounts, diskstats *pfile
	diskDev           map[string]string // punto de montaje -> nombre en /proc/diskstats
	disks             map[string][2]uint64

	sensors   []sensorFile
	sensorsAt time.Time

	procs, procsCur map[int32]uint64
	procBuf         []procSample
	memcg           bool            // hay controlador de memoria en cgroups v2
	cg, cgCur       map[int32]pidCg // pid -> cgroup (sin memcg)
	procMem         *memAcc         // memoria por cgroup sumada por proceso (sin memcg)

	docker   dockerCache
	ctrs     map[string]ctrPrev
	ctrsCur  map[string]ctrPrev
	ifs      map[string][2]uint64
	ifInfo   map[string]ifCache
	ifInfoAt time.Time
}

type ifCache struct {
	up  bool
	ips []string
}

type sensorFile struct {
	f                *pfile
	name, kind, unit string
	div              float64
}

type procSample struct {
	pid   int32
	ticks uint64 // usados desde la lectura anterior
	rss   uint64
	comm  [32]byte
	clen  uint8
}

type ctrPrev struct{ usec, rx, tx uint64 }

func (d *detail) close() {
	d.mounts.close()
	d.diskstats.close()
	for _, s := range d.sensors {
		s.f.close()
	}
}

// Detail devuelve lo caro: núcleos, RAM desglosada, discos, sensores, procesos,
// contenedores e interfaces. Si es la primera vez (o pasó mucho desde la anterior) toma una
// muestra, espera medio segundo y mide, para no mandar ritmos en cero.
func (r *Reader) Detail() *core.HostDetail {
	if r.det == nil {
		r.det = &detail{
			mounts:    newPfile("/proc/self/mounts"),
			diskstats: newPfile("/proc/diskstats"),
			diskDev:   map[string]string{},
			disks:     map[string][2]uint64{},
			procs:     map[int32]uint64{},
			procsCur:  map[int32]uint64{},
			cg:        map[int32]pidCg{},
			cgCur:     map[int32]pidCg{},
			ctrs:      map[string]ctrPrev{},
			ctrsCur:   map[string]ctrPrev{},
			ifs:       map[string][2]uint64{},
			cpuName:   cpuName(),
		}
		r.det.memcg = r.memcg()
	}
	d := r.det
	if d.at.IsZero() || time.Since(d.at) > 2*time.Minute {
		r.collect(d, nil)
		time.Sleep(500 * time.Millisecond)
	}
	out := &core.HostDetail{CPUName: d.cpuName, Cores: []float64{}, Disks: []core.Disk{}, Sensors: []core.Sensor{},
		Procs: []core.Proc{}, Containers: []core.Container{}, Ifaces: []core.Iface{}} // [] y no null en el JSON
	r.collect(d, out)
	return out
}

// collect toma una muestra de todo; si out no es nil, llena out con los ritmos desde la anterior.
func (r *Reader) collect(d *detail, out *core.HostDetail) {
	now := time.Now()
	dt := now.Sub(d.at).Seconds()
	if out == nil || d.at.IsZero() {
		dt = 0
	}

	// Núcleos
	if b, ok := r.stat.read(&r.buf); ok {
		if d.coresCur == nil {
			d.coresCur = make([]cpuTimes, 0, 16) // no nil: parseStat entiende nil como "sin núcleos"
		}
		_, d.coresCur, d.btime = parseStat(b, d.coresCur)
		if out != nil && dt > 0 && len(d.cores) == len(d.coresCur) {
			out.Cores = make([]float64, len(d.coresCur))
			for i, c := range d.coresCur {
				out.Cores[i] = round1(c.usage(d.cores[i]))
			}
		}
		d.cores, d.coresCur = d.coresCur, d.cores
	}

	r.collectProcs(d, out, dt)
	if out != nil {
		if b, ok := r.mem.read(&r.buf); ok {
			out.RAM = r.ramBreakdown(d, parseMeminfo(b))
		}
	}
	r.collectDisks(d, out, dt)
	if out != nil {
		out.Sensors = r.readSensors(d)
	}
	r.collectContainers(d, out, dt, now)
	r.collectIfaces(d, out, dt, now)
	d.at = now
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }

// cpuName: "model name" en x86; en ARM no está, se usa el modelo de la placa.
func cpuName() string {
	b, _ := os.ReadFile("/proc/cpuinfo")
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "model name" {
			return strings.TrimSpace(v)
		}
	}
	if m := strings.TrimRight(readStr("/proc/device-tree/model"), "\x00"); m != "" {
		return m
	}
	return ""
}

// ---------- RAM ----------

// memAcc junta la memoria en uso por categoría (contenedores, docker, servicios, sesiones)
// y por unidad de systemd.
type memAcc struct {
	cat   map[string]uint64
	units map[string]uint64
}

func (a *memAcc) add(path string, bytes uint64) {
	cat, unit := classifyCgroup(path)
	a.cat[cat] += bytes
	if unit != "" {
		a.units[unit] += bytes
	}
}

// ramBreakdown reparte la RAM en uso (ver el comentario del paquete). Con el controlador de
// memoria de cgroups v2 se lee el memory.stat de cada servicio; si no está (la Raspberry Pi
// arranca con cgroup_disable=memory) se suma la memoria propia de cada proceso según su
// cgroup, que junta collectProcs en d.procMem.
func (r *Reader) ramBreakdown(d *detail, mi memInfo) map[string]uint64 {
	used := mi.Total - min(mi.Avail, mi.Total)
	out := map[string]uint64{"cache": mi.Buffers + mi.Cached + mi.SReclaimable}
	acc := d.procMem
	if d.memcg {
		acc = r.cgroupMem()
	}
	if acc == nil {
		out["kernel"] = used
		return out
	}
	// Las lecturas de los cgroups o procesos y la de /proc/meminfo no son simultáneas: se acota.
	rest := used
	for _, k := range []string{"contenedores", "docker", "sesiones", "servicios"} {
		v := min(acc.cat[k], rest)
		out[k] = v
		rest -= v
	}
	out["kernel"] = rest

	type unit struct {
		name  string
		bytes uint64
	}
	units := make([]unit, 0, len(acc.units))
	for n, b := range acc.units {
		units = append(units, unit{n, b})
	}
	sort.Slice(units, func(i, j int) bool { return units[i].bytes > units[j].bytes })
	for i, u := range units {
		if i == 6 || u.bytes < 8<<20 {
			break
		}
		out["unit:"+u.name] = u.bytes
	}
	return out
}

// memcg dice si está el controlador de memoria de cgroups v2.
func (r *Reader) memcg() bool {
	b, ok := readOnce(cgRoot+"cgroup.controllers", &r.buf)
	if !ok {
		return false
	}
	for i := 0; ; {
		var f []byte
		if f, i = field(b, i); len(f) == 0 {
			return false
		}
		if string(f) == "memory" {
			return true
		}
	}
}

// cgroupMem lee la memoria propia (anon + kernel + shmem) de cada hoja de system.slice,
// user.slice, init.scope y docker.
func (r *Reader) cgroupMem() *memAcc {
	acc := &memAcc{cat: map[string]uint64{}, units: map[string]uint64{}}
	own := func(dir string) uint64 {
		b, ok := readOnce(dir+"/memory.stat", &r.buf)
		if !ok {
			return 0
		}
		return parseMemStat(b).Own()
	}
	var walk func(rel string, depth int)
	walk = func(rel string, depth int) {
		var subs [][]byte
		scanDir(cgRoot+rel, r.dirBuf, func(name []byte, isDir bool) {
			if isDir {
				subs = append(subs, append([]byte(nil), name...))
			}
		})
		for _, n := range subs {
			s := string(n)
			p := rel + "/" + s
			if (strings.HasSuffix(s, ".slice") || strings.HasPrefix(s, "user@")) && depth < 5 {
				walk(p, depth+1)
			} else {
				acc.add("/"+p, own(cgRoot+p))
			}
		}
	}
	walk("system.slice", 0)
	walk("user.slice", 0)
	walk("docker", 4) // cgroupfs: /sys/fs/cgroup/docker/<id>
	acc.add("/init.scope", own(cgRoot+"init.scope"))
	return acc
}

// ---------- Discos ----------

func (r *Reader) collectDisks(d *detail, out *core.HostDetail, dt float64) {
	b, ok := d.mounts.read(&r.buf)
	if !ok {
		return
	}
	mounts := parseMounts(b)
	io := map[string][2]uint64{}
	if b, ok := d.diskstats.read(&r.buf); ok {
		parseDiskstats(b, func(name []byte, rd, wr uint64) { io[string(name)] = [2]uint64{rd * 512, wr * 512} })
	}
	for _, m := range mounts {
		dev, ok := d.diskDev[m.Mount]
		if !ok {
			dev = blockDevName(m.Mount, m.Dev)
			d.diskDev[m.Mount] = dev
		}
		cur, hasIO := io[dev]
		if out != nil {
			var st syscall.Statfs_t
			if syscall.Statfs(m.Mount, &st) != nil || st.Blocks == 0 {
				continue
			}
			bs := uint64(st.Bsize)
			dk := core.Disk{Mount: m.Mount, Dev: m.Dev, FS: m.FS, Total: st.Blocks * bs, Used: (st.Blocks - st.Bfree) * bs}
			if prev, ok := d.disks[dev]; ok && hasIO && dt > 0 {
				dk.Read, dk.Write = rate(cur[0], prev[0], dt), rate(cur[1], prev[1], dt)
			}
			out.Disks = append(out.Disks, dk)
		}
		if hasIO {
			d.disks[dev] = cur
		}
	}
}

// blockDevName busca el nombre del dispositivo de un montaje en /proc/diskstats por su
// major:minor (sirve aunque /proc/mounts diga /dev/root o un /dev/mapper/...).
func blockDevName(mount, dev string) string {
	var st syscall.Stat_t
	if syscall.Stat(mount, &st) == nil {
		major, minor := (st.Dev>>8)&0xfff|(st.Dev>>32)&^0xfff, st.Dev&0xff|(st.Dev>>12)&^0xff
		if l, err := os.Readlink("/sys/dev/block/" + strconv.FormatUint(major, 10) + ":" + strconv.FormatUint(minor, 10)); err == nil {
			return filepath.Base(l)
		}
	}
	return strings.TrimPrefix(dev, "/dev/")
}

// ---------- Sensores ----------

// readSensors lee todos los sensores de hwmon. La lista de archivos se arma cada 10 minutos.
func (r *Reader) readSensors(d *detail) []core.Sensor {
	if d.sensors == nil || time.Since(d.sensorsAt) > 10*time.Minute {
		for _, s := range d.sensors {
			s.f.close()
		}
		d.sensors, d.sensorsAt = scanSensors(), time.Now()
	}
	out := make([]core.Sensor, 0, len(d.sensors))
	for _, s := range d.sensors {
		if b, ok := s.f.read(&r.buf); ok {
			out = append(out, core.Sensor{Name: s.name, Kind: s.kind, Unit: s.unit, Value: round1(float64(atoi(b)) / s.div)})
		}
	}
	return out
}

func scanSensors() []sensorFile {
	kinds := []struct {
		prefix, kind, unit string
		div                float64
	}{
		{"temp", "temp", "°C", 1000},
		{"fan", "fan", "rpm", 1},
		{"in", "voltage", "V", 1000},
		{"power", "power", "W", 1e6},
		{"curr", "current", "A", 1000},
	}
	var out []sensorFile
	hw, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, h := range hw {
		chip := readStr(h + "/name")
		files, _ := filepath.Glob(h + "/*_input")
		avg, _ := filepath.Glob(h + "/power*_average")
		for _, f := range append(files, avg...) {
			base := filepath.Base(f)
			id := base[:strings.LastIndexByte(base, '_')]
			for _, k := range kinds {
				if !strings.HasPrefix(id, k.prefix) || len(id) == len(k.prefix) || id[len(k.prefix)] < '0' || id[len(k.prefix)] > '9' {
					continue
				}
				label := readStr(h + "/" + id + "_label")
				if label == "" {
					label = id
				}
				out = append(out, sensorFile{f: newPfile(f), name: chip + " " + label, kind: k.kind, unit: k.unit, div: k.div})
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].kind != out[j].kind {
			return out[i].kind > out[j].kind // temp, power, fan, voltage, current
		}
		return out[i].name < out[j].name
	})
	return out
}

// ---------- Procesos ----------

// collectProcs lee /proc/<pid>/stat de todos los procesos y se queda con los que más CPU
// usaron desde la muestra anterior. Sin controlador de memoria en cgroups, además suma la
// memoria propia de cada proceso (statm: residente - compartida) por cgroup, para el
// desglose de RAM. El cgroup de cada proceso se lee una vez (se guarda por pid y arranque).
func (r *Reader) collectProcs(d *detail, out *core.HostDetail, dt float64) {
	clear(d.procsCur)
	clear(d.cgCur)
	d.procBuf = d.procBuf[:0]
	withMem := out != nil && !d.memcg
	if withMem {
		d.procMem = &memAcc{cat: map[string]uint64{}, units: map[string]uint64{}}
	}
	var path []byte
	scanDir("/proc", r.dirBuf, func(name []byte, isDir bool) {
		if !isDir || name[0] < '0' || name[0] > '9' {
			return
		}
		pid := int32(atou(name))
		path = append(append(append(path[:0], "/proc/"...), name...), "/stat"...)
		b, ok := readOnce(string(path), &r.buf)
		if !ok {
			return
		}
		s, ok := parsePidStat(b)
		if !ok || s.RSSPages == 0 { // sin memoria: hilo del kernel
			return
		}
		t := s.UTime + s.STime
		d.procsCur[pid] = t
		if out == nil {
			return
		}
		p := procSample{pid: pid, rss: s.RSSPages * r.pageSize}
		if old, ok := d.procs[pid]; ok && t >= old {
			p.ticks = t - old
		}
		p.clen = uint8(copy(p.comm[:], s.Comm))
		d.procBuf = append(d.procBuf, p)
		if withMem {
			cg := d.cgroupOf(r, pid, s.Start)
			path = append(path[:len(path)-4], "statm"...)
			if b, ok := readOnce(string(path), &r.buf); ok {
				_, i := field(b, 0)
				res, i := field(b, i)
				shared, _ := field(b, i)
				if rp, sp := atou(res), atou(shared); rp > sp {
					d.procMem.add(cg, (rp-sp)*r.pageSize)
				}
			}
		}
	})
	d.procs, d.procsCur = d.procsCur, d.procs
	if withMem {
		d.cg, d.cgCur = d.cgCur, d.cg
	}
	if out == nil {
		return
	}
	ps := d.procBuf
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].ticks != ps[j].ticks {
			return ps[i].ticks > ps[j].ticks
		}
		return ps[i].rss > ps[j].rss
	})
	n := min(len(ps), TopProcs)
	out.Procs = make([]core.Proc, n)
	for i, p := range ps[:n] {
		cpu := 0.0
		if dt > 0 {
			cpu = round1(float64(p.ticks) / clkTck / dt * 100)
		}
		out.Procs[i] = core.Proc{PID: int(p.pid), Name: string(p.comm[:p.clen]), CPU: cpu, RSS: p.rss}
		cg, ok := d.cg[p.pid]
		if !ok {
			if b, ok := readOnce("/proc/"+strconv.Itoa(int(p.pid))+"/cgroup", &r.buf); ok {
				cg.path = cgroupPath(b)
			}
		}
		if id := containerID(cg.path); id != "" {
			out.Procs[i].Container = d.docker.name(id)
		}
	}
}

type pidCg struct {
	start uint64
	path  string
}

// cgroupOf devuelve el cgroup de un proceso, leyendo /proc/<pid>/cgroup solo si es nuevo.
func (d *detail) cgroupOf(r *Reader, pid int32, start uint64) string {
	if c, ok := d.cg[pid]; ok && c.start == start {
		d.cgCur[pid] = c
		return c.path
	}
	c := pidCg{start: start}
	if b, ok := readOnce("/proc/"+strconv.Itoa(int(pid))+"/cgroup", &r.buf); ok {
		c.path = cgroupPath(b)
	}
	d.cgCur[pid] = c
	return c.path
}

// ---------- Interfaces ----------

func (r *Reader) collectIfaces(d *detail, out *core.HostDetail, dt float64, now time.Time) {
	b, ok := r.netdev.read(&r.buf)
	if !ok {
		return
	}
	if out != nil && (d.ifInfo == nil || now.Sub(d.ifInfoAt) > time.Minute) {
		d.ifInfo, d.ifInfoAt = ifaceInfo(), now
	}
	seen := map[string]bool{}
	parseNetDev(b, func(nb []byte, rx, tx uint64) {
		if string(nb) == "lo" || hasPrefix(nb, "veth") {
			return
		}
		name := string(nb)
		seen[name] = true
		if out != nil {
			it := core.Iface{Name: name, Up: d.ifInfo[name].up, IPs: d.ifInfo[name].ips}
			if prev, ok := d.ifs[name]; ok && dt > 0 {
				it.RX, it.TX = rate(rx, prev[0], dt), rate(tx, prev[1], dt)
			}
			out.Ifaces = append(out.Ifaces, it)
		}
		d.ifs[name] = [2]uint64{rx, tx}
	})
	for k := range d.ifs {
		if !seen[k] {
			delete(d.ifs, k)
		}
	}
}

func ifaceInfo() map[string]ifCache {
	out := map[string]ifCache{}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		c := ifCache{up: i.Flags&net.FlagUp != 0 && i.Flags&net.FlagRunning != 0}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLinkLocalUnicast() {
				c.ips = append(c.ips, n.IP.String())
			}
		}
		out[i.Name] = c
	}
	return out
}
