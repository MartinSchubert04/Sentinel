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

// Métricas de Windows por llamadas directas a la API (sin WMI ni procesos).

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
	procFreeMibTable         = iphlpapi.NewProc("FreeMibTable")
)

// Reader lee el sistema. Crear con New; no usar desde varias goroutines a la vez.
type Reader struct {
	prevCPU        cpuTimes
	prevRX, prevTX uint64
	prevAt         time.Time

	sens               *sensores
	gpu                *gpuDev
	gpuV               core.GPUMetrics
	tempV, fanV, cpuWV float64

	det *detail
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
	r := &Reader{sens: openSensores(dir), gpu: gpuOpen()}
	var m core.HostMetrics
	r.Metrics(&m)
	return r
}

func (r *Reader) Close() {
	r.sens.close()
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
	dt := now.Sub(r.prevAt).Seconds()
	first := r.prevAt.IsZero()

	t := readCPUTimes()
	if !first {
		m.CPU = t.usage(r.prevCPU)
	}
	r.prevCPU = t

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

	var rx, tx uint64
	eachIfRow(func(r ifRow) {
		if r.physical && r.up {
			rx += r.rx
			tx += r.tx
		}
	})
	if !first {
		m.NetRX, m.NetTX = rate(rx, r.prevRX, dt), rate(tx, r.prevTX, dt)
	}
	r.prevRX, r.prevTX = rx, tx

	if sys := os.Getenv("SystemDrive"); sys != "" {
		if total, free, ok := diskSpace(sys + `\`); ok {
			m.DiskTotal, m.DiskUsed = total, total-free
		}
	}
	s := r.sens.read()
	if s.CPUTemp >= 0 {
		r.tempV = s.CPUTemp
		m.TempC = &r.tempV
	}
	if s.CPUPkgW >= 0 {
		r.cpuWV = s.CPUPkgW
		m.CPUW = &r.cpuWV
	}
	if s.FanRPM >= 0 {
		r.fanV = s.FanRPM
		m.FanRPM = &r.fanV
	}
	if r.gpu.read(&r.gpuV) {
		m.GPU = &r.gpuV
	}
	r.prevAt = now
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
func eachIfRow(fn func(ifRow)) {
	const (
		rowSize   = 1352
		offIndex  = 8
		offAlias  = 28   // WCHAR[257]
		offFlags  = 1152 // bit 0 = HardwareInterface
		offOper   = 1156 // 1 = IfOperStatusUp
		offInOct  = 1208
		offOutOct = 1280
	)
	var table *byte // memoria de Windows, fuera del heap de Go
	if rc, _, _ := procGetIfTable2.Call(uintptr(unsafe.Pointer(&table))); rc != 0 || table == nil {
		return
	}
	defer procFreeMibTable.Call(uintptr(unsafe.Pointer(table)))
	n := *(*uint32)(unsafe.Pointer(table))
	rows := unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(table), 8)), int(n)*rowSize)
	le := binary.LittleEndian
	for i := 0; i < int(n); i++ {
		b := rows[i*rowSize:]
		fn(ifRow{
			index:    le.Uint32(b[offIndex:]),
			physical: b[offFlags]&1 != 0,
			up:       le.Uint32(b[offOper:]) == 1,
			rx:       le.Uint64(b[offInOct:]),
			tx:       le.Uint64(b[offOutOct:]),
		})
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

	if out != nil {
		ms := readMem()
		out.RAM = map[string]uint64{"usada": ms.TotalPhys - ms.AvailPhys}
		out.Disks = readDisks()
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

// readDisks: discos fijos con su espacio y sistema de archivos. TODO: lectura/escritura por
// segundo (IOCTL_DISK_PERFORMANCE); por ahora van en cero.
func readDisks() []core.Disk {
	mask, _, _ := procGetLogicalDrives.Call()
	out := []core.Disk{}
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		root := [4]uint16{uint16('A' + i), ':', '\\', 0}
		if t, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(&root[0]))); t != 3 { // DRIVE_FIXED
			continue
		}
		letter := string(rune('A'+i)) + ":"
		total, free, ok := diskSpace(letter + `\`)
		if !ok {
			continue
		}
		var fs [32]uint16
		procGetVolumeInfoW.Call(uintptr(unsafe.Pointer(&root[0])), 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&fs[0])), uintptr(len(fs)))
		out = append(out, core.Disk{Mount: letter, Dev: letter, FS: syscall.UTF16ToString(fs[:]), Total: total, Used: total - free})
	}
	return out
}

func (r *Reader) sensors() []core.Sensor {
	out := []core.Sensor{}
	s := r.sens.read()
	if s.CPUTemp >= 0 {
		out = append(out, core.Sensor{Name: "CPU", Kind: "temp", Value: round1(s.CPUTemp), Unit: "°C"})
	}
	if s.CPUPkgW >= 0 {
		out = append(out, core.Sensor{Name: "CPU paquete", Kind: "power", Value: round1(s.CPUPkgW), Unit: "W"})
	}
	if s.FanRPM >= 0 {
		out = append(out, core.Sensor{Name: "Ventilador CPU", Kind: "fan", Value: round1(s.FanRPM), Unit: "rpm"})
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
	sort.Slice(list, func(i, j int) bool {
		if list[i].cpu != list[j].cpu {
			return list[i].cpu > list[j].cpu
		}
		return list[i].mem > list[j].mem
	})
	n := min(len(list), TopProcs)
	out.Procs = make([]core.Proc, n)
	for i, s := range list[:n] {
		name := "System"
		if s.nameOff > 0 && s.nameLen > 0 && s.nameOff+s.nameLen <= len(d.procBuf) {
			u := make([]uint16, s.nameLen/2)
			for k := range u {
				u[k] = le.Uint16(d.procBuf[s.nameOff+2*k:])
			}
			name = string(utf16.Decode(u))
		}
		cpu := 0.0
		if dt > 0 {
			cpu = round1(float64(s.cpu) / 1e7 / dt * 100) // unidades de 100 ns
		}
		out.Procs[i] = core.Proc{PID: int(s.pid), Name: name, CPU: cpu, RSS: s.mem}
	}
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
