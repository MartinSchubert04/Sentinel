package sysinfo

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

const (
	clkTck = 100 // USER_HZ: fijo en 100 en Linux (arm64 y amd64)
	cgRoot = "/sys/fs/cgroup/"
)

// Reader lee el sistema. Crear con New; no usar desde varias goroutines a la vez.
type Reader struct {
	buf    []byte // buffer de lectura reutilizado
	dirBuf []byte // buffer para getdents (separado: scanDir lo usa mientras se lee con buf)

	stat, mem, load, up, netdev *pfile
	temp, fan, rapl             *pfile
	raplMax                     uint64

	prevCPU        cpuTimes
	prevRX, prevTX uint64
	prevAt         time.Time
	raplPrev       uint64
	raplAt         time.Time

	ctrCount int
	ctrAt    time.Time

	// Valores a los que apuntan los campos opcionales del resumen: así Metrics no asigna.
	tempV, fanV, cpuWV float64
	gpuV               core.GPUMetrics
	gpu                *gpuDev

	root     int // fd de "/" para fstatfs
	pageSize uint64
	det      *detail
}

// New busca los sensores una vez y deja tomada la primera lectura de los contadores (CPU,
// red), así el primer Metrics ya trae ritmos.
func New(Options) *Reader {
	r := &Reader{
		buf:      make([]byte, 16<<10),
		dirBuf:   make([]byte, 8<<10),
		stat:     newPfile("/proc/stat"),
		mem:      newPfile("/proc/meminfo"),
		load:     newPfile("/proc/loadavg"),
		up:       newPfile("/proc/uptime"),
		netdev:   newPfile("/proc/net/dev"),
		pageSize: uint64(os.Getpagesize()),
	}
	var err error
	if r.root, err = syscall.Open("/", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0); err != nil {
		r.root = -1
	}
	r.findSensors()
	r.gpu = gpuOpen()
	var m core.HostMetrics
	r.Metrics(&m)
	return r
}

// Close libera los archivos abiertos y la librería de la GPU.
func (r *Reader) Close() {
	for _, f := range []*pfile{r.stat, r.mem, r.load, r.up, r.netdev, r.temp, r.fan, r.rapl} {
		f.close()
	}
	if r.det != nil {
		r.det.close()
	}
	if r.root >= 0 {
		syscall.Close(r.root)
	}
	r.gpu.close()
}

// findSensors elige la temperatura de la CPU, el ventilador y RAPL. Se hace una vez al
// arrancar: recorrer hwmon en cada tick costaría más que leer los valores.
func (r *Reader) findSensors() {
	var tempPath, tempPrio = "", 0
	var fanPath string
	hw, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, h := range hw {
		name := readStr(h + "/name")
		switch {
		case name == "coretemp": // Intel: "Package id 0"
			labels, _ := filepath.Glob(h + "/temp*_label")
			for _, l := range labels {
				if strings.HasPrefix(readStr(l), "Package id") && tempPrio < 3 {
					tempPath, tempPrio = strings.TrimSuffix(l, "_label")+"_input", 3
				}
			}
		case name == "k10temp" || name == "zenpower": // AMD: temp1 es Tctl
			if tempPrio < 3 {
				tempPath, tempPrio = h+"/temp1_input", 3
			}
		case name == "cpu_thermal" || name == "cpu-thermal" || name == "soc_thermal": // Raspberry Pi y otros ARM
			if tempPrio < 2 {
				tempPath, tempPrio = h+"/temp1_input", 2
			}
		case name == "pwmfan" || name == "cooling_fan" || strings.HasPrefix(name, "it8") || strings.HasPrefix(name, "nct"):
			if fanPath == "" && exists(h+"/fan1_input") {
				fanPath = h + "/fan1_input"
			}
		}
	}
	if tempPath == "" {
		// Sin hwmon conocido: la primera zona térmica de CPU, o la 0.
		zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*")
		for _, z := range zones {
			t := readStr(z + "/type")
			if t == "x86_pkg_temp" || strings.Contains(t, "cpu") || tempPath == "" {
				tempPath = z + "/temp"
				if t == "x86_pkg_temp" || strings.Contains(t, "cpu") {
					break
				}
			}
		}
	}
	if tempPath != "" {
		r.temp = newPfile(tempPath)
	}
	if fanPath != "" {
		r.fan = newPfile(fanPath)
	}
	// RAPL (Intel y AMD recientes): energy_uj solo lo lee root desde 2020.
	const rapl = "/sys/class/powercap/intel-rapl:0"
	f := newPfile(rapl + "/energy_uj")
	if _, ok := f.read(&r.buf); ok {
		r.rapl = f
		if v, ok := readUintFile(rapl + "/max_energy_range_uj"); ok {
			r.raplMax = v
		}
	} else {
		f.close()
	}
}

// Metrics llena m con el resumen. Los campos puntero de m apuntan a valores internos del
// Reader, válidos hasta la próxima llamada (se codifican antes).
func (r *Reader) Metrics(m *core.HostMetrics) {
	*m = core.HostMetrics{}
	now := time.Now()
	dt := now.Sub(r.prevAt).Seconds()
	first := r.prevAt.IsZero()

	if b, ok := r.stat.read(&r.buf); ok {
		t, _, _ := parseStat(b, nil)
		if !first {
			m.CPU = t.usage(r.prevCPU)
		}
		r.prevCPU = t
	}
	if b, ok := r.mem.read(&r.buf); ok {
		mi := parseMeminfo(b)
		m.RAMTotal, m.SwapTotal = mi.Total, mi.SwapTotal
		if mi.Avail <= mi.Total {
			m.RAMUsed = mi.Total - mi.Avail
		}
		if mi.SwapFree <= mi.SwapTotal {
			m.SwapUsed = mi.SwapTotal - mi.SwapFree
		}
	}
	if b, ok := r.load.read(&r.buf); ok {
		m.Load1 = firstFloat(b)
	}
	if b, ok := r.up.read(&r.buf); ok {
		m.Uptime = int64(firstFloat(b))
	}
	if b, ok := r.netdev.read(&r.buf); ok {
		var rx, tx uint64
		parseNetDev(b, func(name []byte, r, t uint64) {
			if !netVirtual(name) {
				rx += r
				tx += t
			}
		})
		if !first {
			m.NetRX, m.NetTX = rate(rx, r.prevRX, dt), rate(tx, r.prevTX, dt)
		}
		r.prevRX, r.prevTX = rx, tx
	}
	var st syscall.Statfs_t
	if r.root >= 0 && syscall.Fstatfs(r.root, &st) == nil { // con el fd abierto: Statfs("/") asigna el camino
		bs := uint64(st.Bsize)
		m.DiskTotal = st.Blocks * bs
		m.DiskUsed = (st.Blocks - st.Bfree) * bs
	}
	if b, ok := r.temp.read(&r.buf); ok {
		r.tempV = float64(atoi(b)) / 1000
		m.TempC = &r.tempV
	}
	if b, ok := r.fan.read(&r.buf); ok {
		r.fanV = float64(atou(b))
		m.FanRPM = &r.fanV
	}
	if b, ok := r.rapl.read(&r.buf); ok {
		e := atou(b)
		if d := now.Sub(r.raplAt).Seconds(); !r.raplAt.IsZero() && d > 0.5 {
			diff := e - r.raplPrev
			if e < r.raplPrev { // dio la vuelta
				diff = r.raplMax - r.raplPrev + e
			}
			r.cpuWV = float64(diff) / 1e6 / d
			m.CPUW = &r.cpuWV
		}
		r.raplPrev, r.raplAt = e, now
	}
	if r.gpu.read(&r.gpuV) {
		m.GPU = &r.gpuV
	}
	// Contenedores corriendo: se cuentan los cgroups de Docker (sin preguntarle a Docker),
	// cada 30 s.
	if now.Sub(r.ctrAt) > 30*time.Second {
		r.ctrCount, r.ctrAt = r.countContainers(), now
	}
	m.Containers = r.ctrCount
	r.prevAt = now
}

// countContainers cuenta los cgroups de contenedores de Docker (driver systemd o cgroupfs).
func (r *Reader) countContainers() int {
	n := 0
	count := func(name []byte, isDir bool) {
		if isDir && (len(name) == 64 || hasPrefix(name, "docker-")) && containerID(string(name)) != "" {
			n++
		}
	}
	scanDir(cgRoot+"system.slice", r.dirBuf, count)
	scanDir(cgRoot+"docker", r.dirBuf, count)
	return n
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func readStr(p string) string {
	b, _ := os.ReadFile(p)
	return strings.TrimSpace(string(b))
}

func readUintFile(p string) (uint64, bool) {
	v, err := strconv.ParseUint(readStr(p), 10, 64)
	return v, err == nil
}
