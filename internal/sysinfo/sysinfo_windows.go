package sysinfo

import (
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Métricas de Windows por llamadas directas a la API (sin WMI, PowerShell ni procesos):
// GetSystemTimes, GlobalMemoryStatusEx, GetIfTable2 y NtQuerySystemInformation para el
// resumen; procesos, núcleos, listas de memoria (mem_windows.go), IOCTL_DISK_PERFORMANCE por
// volumen y los contadores de zonas térmicas y RAPL (perf_windows.go) para el detalle. Nada
// de esto pide permisos de administrador; PawnIO (pawnio_windows.go) sí.

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	ntdll    = syscall.NewLazyDLL("ntdll.dll")
	iphlpapi = syscall.NewLazyDLL("iphlpapi.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	procGetSystemTimes       = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetLogicalDrives     = kernel32.NewProc("GetLogicalDrives")
	procGetDriveTypeW        = kernel32.NewProc("GetDriveTypeW")
	procGetDiskFreeSpaceExW  = kernel32.NewProc("GetDiskFreeSpaceExW")
	procGetVolumeInfoW       = kernel32.NewProc("GetVolumeInformationW")
	procGetTickCount64       = kernel32.NewProc("GetTickCount64")
	procNtQuerySystemInfo    = ntdll.NewProc("NtQuerySystemInformation")
	procGetIfTable2          = iphlpapi.NewProc("GetIfTable2")
	procGetIfEntry2          = iphlpapi.NewProc("GetIfEntry2")
	procFreeMibTable         = iphlpapi.NewProc("FreeMibTable")
)

// Reader lee el sistema. Crear con New; no usar desde varias goroutines a la vez.
type Reader struct {
	cnt counters

	sens               *sensores
	perf               *perfReader
	last               sensorSample // la última lectura de PawnIO (el detalle no vuelve a leer)
	gpu                *gpuDev
	gpuV               core.GPUMetrics
	tempV, fanV, cpuWV float64

	det *detail

	ifIdx []uint32 // interfaces físicas conectadas (de la tabla completa, cada minuto)
	ifAt  time.Time
	ifRow []byte
}

// netBytes suma los bytes recibidos y enviados de las interfaces físicas conectadas.
// GetIfTable2 tarda ~3 ms (arma todas las interfaces, también las virtuales): se usa una vez
// por minuto para saber cuáles son las físicas y, entre medio, GetIfEntry2 de cada una
// (unos µs). Si una deja de existir, se vuelve a leer la tabla.
func (r *Reader) netBytes(now time.Time) (rx, tx uint64) {
	if r.ifIdx != nil && now.Sub(r.ifAt) < time.Minute {
		if r.ifRow == nil {
			r.ifRow = make([]byte, ifRowSize)
		}
		ok := true
		for _, idx := range r.ifIdx {
			clear(r.ifRow)
			binary.LittleEndian.PutUint32(r.ifRow[ifOffIndex:], idx)
			if rc, _, _ := procGetIfEntry2.Call(uintptr(unsafe.Pointer(&r.ifRow[0]))); rc != 0 {
				ok = false
				break
			}
			row := parseIfRow(r.ifRow)
			if row.up {
				rx += row.rx
				tx += row.tx
			}
		}
		if ok {
			return rx, tx
		}
		rx, tx = 0, 0
	}
	r.ifIdx, r.ifAt = r.ifIdx[:0], now
	eachIfRow(func(row ifRow) {
		if row.physical && row.up {
			r.ifIdx = append(r.ifIdx, row.index)
			rx += row.rx
			tx += row.tx
		}
	})
	return rx, tx
}

type detail struct {
	at      time.Time
	cores   []cpuTimes
	cpuName string
	ifs     map[uint32][2]uint64
	procBuf []byte
	procs   map[uint64]uint64
	ifInfo  map[int]ifCache
	ifAt    time.Time
	disks   map[byte]*diskStat

	// De collectProcs, para el desglose de la RAM.
	private uint64
	byName  map[string]uint64
}

type ifCache struct {
	name string
	up   bool
	ips  []string
}

func New(o Options) *Reader {
	dir := o.PawnIODir
	if dir == "" {
		if exe, err := os.Executable(); err == nil {
			dir = filepath.Dir(exe)
		}
	}
	r := &Reader{sens: openSensores(dir), perf: openPerf(), gpu: gpuOpen()}
	var m core.HostMetrics
	r.Metrics(&m)
	return r
}

func (r *Reader) Close() {
	r.sens.close()
	r.perf.close()
	if r.det != nil {
		for _, d := range r.det.disks {
			d.close()
		}
	}
	r.gpu.close()
}

// ---------- Resumen ----------

func readCPUTimes() cpuTimes {
	var idle, kernel, user uint64 // FILETIME tiene el mismo layout que un uint64 little-endian
	procGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	return cpuTimes{idle: idle, total: kernel + user} // kernel ya incluye idle
}

type memStatus struct {
	Length, MemoryLoad                                               uint32
	TotalPhys, AvailPhys, TotalPage, AvailPage, TotalVirt, AvailVirt uint64
	AvailExtendedVirt                                                uint64
}

func readMem() (m memStatus) {
	m.Length = uint32(unsafe.Sizeof(m))
	procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m)))
	return
}

// Metrics llena m con el resumen. Los campos puntero apuntan a valores internos del Reader,
// válidos hasta la próxima llamada.
func (r *Reader) Metrics(m *core.HostMetrics) {
	*m = core.HostMetrics{}
	now := time.Now()
	cpu := readCPUTimes()

	ms := readMem()
	m.RAMTotal, m.RAMUsed = ms.TotalPhys, ms.TotalPhys-ms.AvailPhys
	// El "commit limit" (TotalPage) es RAM + archivo de paginación: lo que pasa de la RAM es swap.
	if ms.TotalPage > ms.TotalPhys {
		m.SwapTotal = ms.TotalPage - ms.TotalPhys
		committed := ms.TotalPage - ms.AvailPage
		if committed > m.RAMUsed {
			m.SwapUsed = min(committed-m.RAMUsed, m.SwapTotal)
		}
	}
	up, _, _ := procGetTickCount64.Call()
	m.Uptime = int64(up / 1000)

	rx, tx := r.netBytes(now)
	m.CPU, m.NetRX, m.NetTX = r.cnt.update(now, cpu, rx, tx)

	if sys := os.Getenv("SystemDrive"); sys != "" {
		if total, free, ok := diskSpace(sys + `\`); ok {
			m.DiskTotal, m.DiskUsed = total, total-free
		}
	}
	s := r.sens.read()
	r.last = s
	r.perf.read()
	// Sin PawnIO, la zona térmica más caliente y la potencia de RAPL de los contadores.
	if t := s.CPUTemp; t >= 0 || r.perf.cpuTemp() >= 0 {
		if t < 0 {
			t = r.perf.cpuTemp()
		}
		r.tempV = t
		m.TempC = &r.tempV
	}
	if w := s.CPUPkgW; w >= 0 || r.perf.pkgW() >= 0 {
		if w < 0 {
			w = r.perf.pkgW()
		}
		r.cpuWV = w
		m.CPUW = &r.cpuWV
	}
	if s.FanRPM >= 0 {
		r.fanV = s.FanRPM
		m.FanRPM = &r.fanV
	}
	if r.gpu.read(&r.gpuV) {
		m.GPU = &r.gpuV
	}
}

func diskSpace(root string) (total, free uint64, ok bool) {
	p, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return
	}
	var avail uint64
	rc, _, _ := procGetDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&avail)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&free)))
	return total, free, rc != 0 && total > 0
}

type ifRow struct {
	index        uint32
	alias        string
	physical, up bool
	rx, tx       uint64
}

// eachIfRow recorre la tabla de interfaces (MIB_IF_ROW2, 1352 bytes por fila; la tabla
// arranca tras un ULONG alineado a 8).
const (
	ifRowSize   = 1352
	ifOffIndex  = 8
	ifOffFlags  = 1152 // bit 0 = HardwareInterface
	ifOffOper   = 1156 // 1 = IfOperStatusUp
	ifOffInOct  = 1208
	ifOffOutOct = 1280
)

func parseIfRow(b []byte) ifRow {
	le := binary.LittleEndian
	return ifRow{
		index:    le.Uint32(b[ifOffIndex:]),
		physical: b[ifOffFlags]&1 != 0,
		up:       le.Uint32(b[ifOffOper:]) == 1,
		rx:       le.Uint64(b[ifOffInOct:]),
		tx:       le.Uint64(b[ifOffOutOct:]),
	}
}

func eachIfRow(fn func(ifRow)) {
	var table *byte // memoria de Windows, fuera del heap de Go
	if rc, _, _ := procGetIfTable2.Call(uintptr(unsafe.Pointer(&table))); rc != 0 || table == nil {
		return
	}
	defer procFreeMibTable.Call(uintptr(unsafe.Pointer(table)))
	n := *(*uint32)(unsafe.Pointer(table))
	rows := unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(table), 8)), int(n)*ifRowSize)
	for i := 0; i < int(n); i++ {
		fn(parseIfRow(rows[i*ifRowSize:]))
	}
}

// ---------- Detalle ----------

func (r *Reader) Detail() *core.HostDetail {
	if r.det == nil {
		r.det = &detail{cpuName: cpuName(), ifs: map[uint32][2]uint64{}, procs: map[uint64]uint64{}}
	}
	d := r.det
	if d.at.IsZero() || time.Since(d.at) > 2*time.Minute {
		r.collect(d, nil)
		time.Sleep(500 * time.Millisecond)
	}
	out := &core.HostDetail{CPUName: d.cpuName, Cores: []float64{}, Disks: []core.Disk{}, Sensors: []core.Sensor{},
		Procs: []core.Proc{}, Containers: []core.Container{}, Ifaces: []core.Iface{}} // [] y no null en el JSON
	r.collect(d, out)
	out.RAM = ramBreakdown(d.private, d.byName)
	return out
}

func (r *Reader) collect(d *detail, out *core.HostDetail) {
	now := time.Now()
	dt := now.Sub(d.at).Seconds()
	if d.at.IsZero() {
		dt = 0
	}
	cores := readCoreTimes()
	if out != nil && dt > 0 && len(cores) == len(d.cores) {
		out.Cores = make([]float64, len(cores))
		for i, c := range cores {
			out.Cores[i] = round1(c.usage(d.cores[i]))
		}
	}
	d.cores = cores

	readDisks(d, out, dt)
	if out != nil {
		out.Sensors = r.sensors()
	}
	r.collectProcs(d, out, dt)
	r.collectIfaces(d, out, dt, now)
	d.at = now
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }

func readCoreTimes() []cpuTimes {
	// SYSTEM_PROCESSOR_PERFORMANCE_INFORMATION: idle, kernel, user, dpc, interrupt (int64) + count
	const entry = 48
	buf := make([]byte, entry*runtime.NumCPU())
	var ret uint32
	st, _, _ := procNtQuerySystemInfo.Call(8, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&ret)))
	if uint32(st) != 0 {
		return nil
	}
	out := make([]cpuTimes, int(ret)/entry)
	for i := range out {
		e := buf[i*entry:]
		out[i] = cpuTimes{idle: binary.LittleEndian.Uint64(e[0:]), total: binary.LittleEndian.Uint64(e[8:]) + binary.LittleEndian.Uint64(e[16:])}
	}
	return out
}

func (r *Reader) sensors() []core.Sensor {
	out := []core.Sensor{}
	s := r.last
	if s.CPUTemp >= 0 {
		out = append(out, core.Sensor{Name: "CPU", Kind: "temp", Value: round1(s.CPUTemp), Unit: "°C"})
	}
	if s.CPUPkgW >= 0 {
		out = append(out, core.Sensor{Name: "CPU paquete", Kind: "power", Value: round1(s.CPUPkgW), Unit: "W"})
	}
	if s.FanRPM >= 0 {
		out = append(out, core.Sensor{Name: "Ventilador CPU", Kind: "fan", Value: round1(s.FanRPM), Unit: "rpm"})
	}
	if r.perf != nil {
		for _, z := range r.perf.temps {
			out = append(out, core.Sensor{Name: "acpitz " + z.name, Kind: "temp", Value: round1(z.c), Unit: "°C"})
		}
		for _, p := range r.perf.powers {
			if round1(p.w) > 0 {
				out = append(out, core.Sensor{Name: "rapl " + raplLabel(p.name), Kind: "power", Value: round1(p.w), Unit: "W"})
			}
		}
	}
	var g core.GPUMetrics
	if r.gpu.read(&g) {
		out = append(out,
			core.Sensor{Name: g.Name, Kind: "temp", Value: g.TempC, Unit: "°C"},
			core.Sensor{Name: g.Name, Kind: "power", Value: round1(g.PowerW), Unit: "W"})
	}
	return out
}

// collectProcs: NtQuerySystemInformation(SystemProcessInformation) trae todos los procesos
// en una sola llamada. SYSTEM_PROCESS_INFORMATION: +0 NextEntryOffset, +8 WorkingSetPrivateSize,
// +40 UserTime, +48 KernelTime, +56 ImageName (UNICODE_STRING), +80 UniqueProcessId.
// En el detalle van los TopProcs que más CPU usan y los TopProcs que más RAM usan (working
// set privado, la columna "Memoria" del Administrador de tareas), sin repetir.
func (r *Reader) collectProcs(d *detail, out *core.HostDetail, dt float64) {
	if d.procBuf == nil {
		d.procBuf = make([]byte, 1<<19)
	}
	for {
		var ret uint32
		st, _, _ := procNtQuerySystemInfo.Call(5, uintptr(unsafe.Pointer(&d.procBuf[0])), uintptr(len(d.procBuf)), uintptr(unsafe.Pointer(&ret)))
		if uint32(st) == 0xC0000004 { // STATUS_INFO_LENGTH_MISMATCH
			d.procBuf = make([]byte, int(ret)+1<<16)
			continue
		}
		if uint32(st) != 0 {
			return
		}
		break
	}
	type sample struct {
		pid     uint64
		cpu     uint64
		mem     uint64
		nameOff int
		nameLen int
	}
	var list []sample
	base := uintptr(unsafe.Pointer(&d.procBuf[0]))
	cur := make(map[uint64]uint64, len(d.procs)+16)
	le := binary.LittleEndian
	for off := 0; off+152 <= len(d.procBuf); {
		e := d.procBuf[off:]
		next := int(le.Uint32(e[0:]))
		if pid := le.Uint64(e[80:]); pid != 0 { // 0 = proceso Idle
			t := le.Uint64(e[40:]) + le.Uint64(e[48:])
			cur[pid] = t
			s := sample{pid: pid, mem: le.Uint64(e[8:]), nameLen: int(le.Uint16(e[56:]))}
			if old, ok := d.procs[pid]; ok && t >= old {
				s.cpu = t - old
			}
			if p := uintptr(le.Uint64(e[64:])); p > base {
				s.nameOff = int(p - base)
			}
			list = append(list, s)
		}
		if next == 0 {
			break
		}
		off += next
	}
	d.procs = cur
	if out == nil {
		return
	}
	name := func(s sample) string {
		if s.nameOff > 0 && s.nameLen > 0 && s.nameOff+s.nameLen <= len(d.procBuf) {
			u := make([]uint16, s.nameLen/2)
			for k := range u {
				u[k] = le.Uint16(d.procBuf[s.nameOff+2*k:])
			}
			return string(utf16.Decode(u))
		}
		return "System"
	}
	// RAM por programa (para el desglose): se decodifican los nombres de todos.
	d.private = 0
	d.byName = make(map[string]uint64, 64)
	names := make([]string, len(list))
	for i, s := range list {
		names[i] = name(s)
		d.private += s.mem
		d.byName[names[i]] += s.mem
	}
	idx := make([]int, len(list))
	for i := range idx {
		idx[i] = i
	}
	pick := map[int]bool{}
	sort.Slice(idx, func(a, b int) bool {
		x, y := list[idx[a]], list[idx[b]]
		if x.cpu != y.cpu {
			return x.cpu > y.cpu
		}
		return x.mem > y.mem
	})
	for _, i := range idx[:min(len(idx), TopProcs)] {
		pick[i] = true
	}
	sort.Slice(idx, func(a, b int) bool { return list[idx[a]].mem > list[idx[b]].mem })
	for _, i := range idx[:min(len(idx), TopProcs)] {
		pick[i] = true
	}
	out.Procs = make([]core.Proc, 0, len(pick))
	for i := range pick {
		s := list[i]
		cpu := 0.0
		if dt > 0 {
			cpu = round1(float64(s.cpu) / 1e7 / dt * 100) // unidades de 100 ns
		}
		out.Procs = append(out.Procs, core.Proc{PID: int(s.pid), Name: names[i], CPU: cpu, RSS: s.mem})
	}
	sort.Slice(out.Procs, func(a, b int) bool {
		if out.Procs[a].CPU != out.Procs[b].CPU {
			return out.Procs[a].CPU > out.Procs[b].CPU
		}
		return out.Procs[a].RSS > out.Procs[b].RSS
	})
}

func (r *Reader) collectIfaces(d *detail, out *core.HostDetail, dt float64, now time.Time) {
	if out != nil && (d.ifInfo == nil || now.Sub(d.ifAt) > time.Minute) {
		d.ifInfo, d.ifAt = map[int]ifCache{}, now
		ifs, _ := net.Interfaces()
		for _, i := range ifs {
			c := ifCache{name: i.Name, up: i.Flags&net.FlagUp != 0}
			addrs, _ := i.Addrs()
			for _, a := range addrs {
				if n, ok := a.(*net.IPNet); ok && !n.IP.IsLinkLocalUnicast() {
					c.ips = append(c.ips, n.IP.String())
				}
			}
			d.ifInfo[i.Index] = c
		}
	}
	eachIfRow(func(row ifRow) {
		if !row.physical {
			return
		}
		if out != nil {
			info := d.ifInfo[int(row.index)]
			name := info.name
			if name == "" {
				name = "if" + strconv.Itoa(int(row.index))
			}
			it := core.Iface{Name: name, Up: row.up, IPs: info.ips}
			if prev, ok := d.ifs[row.index]; ok && dt > 0 {
				it.RX, it.TX = rate(row.rx, prev[0], dt), rate(row.tx, prev[1], dt)
			}
			out.Ifaces = append(out.Ifaces, it)
		}
		d.ifs[row.index] = [2]uint64{row.rx, row.tx}
	})
}

func cpuName() string {
	key, _ := syscall.UTF16PtrFromString(`HARDWARE\DESCRIPTION\System\CentralProcessor\0`)
	val, _ := syscall.UTF16PtrFromString("ProcessorNameString")
	var h syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, key, 0, syscall.KEY_READ, &h) != nil {
		return ""
	}
	defer syscall.RegCloseKey(h)
	var buf [128]uint16
	n := uint32(len(buf) * 2)
	var typ uint32
	if syscall.RegQueryValueEx(h, val, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n) != nil {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
}
