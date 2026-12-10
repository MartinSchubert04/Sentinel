package sysinfo

import (
	"bytes"
	"os"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// GPU NVIDIA por libnvidia-ml.so.1 (lo mismo que usa nvidia-smi), sin cgo y sin lanzar
// procesos. Solo en amd64: purego hace que el binario se enlace dinámicamente con libc y
// en el hub (arm64, sin NVIDIA) eso es memoria y arranque de más por nada.

type gpuDev struct {
	lib    uintptr
	syms   map[string]uintptr
	handle uintptr
	name   string
	fans   uint32
}

var nvmlPaths = []string{
	"/usr/lib/x86_64-linux-gnu/libnvidia-ml.so.1", "/usr/lib64/libnvidia-ml.so.1", "/usr/lib/libnvidia-ml.so.1",
}

func gpuOpen() *gpuDev {
	path := ""
	for _, p := range nvmlPaths {
		if _, err := os.Stat(p); err == nil {
			path = p
			break
		}
	}
	if path == "" {
		return nil // sin driver: ni se intenta cargar
	}
	h, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil
	}
	g := &gpuDev{lib: h, syms: map[string]uintptr{}}
	if g.call("nvmlInit_v2") != 0 || g.call("nvmlDeviceGetHandleByIndex_v2", 0, uintptr(unsafe.Pointer(&g.handle))) != 0 {
		return nil
	}
	var buf [96]byte
	if g.call("nvmlDeviceGetName", g.handle, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))) == 0 {
		if i := bytes.IndexByte(buf[:], 0); i >= 0 {
			g.name = string(buf[:i])
		}
	}
	g.call("nvmlDeviceGetNumFans", g.handle, uintptr(unsafe.Pointer(&g.fans)))
	return g
}

// call llama a una función de NVML; devuelve su código (0 = OK, 999 = no existe).
func (g *gpuDev) call(name string, args ...uintptr) uintptr {
	sym, ok := g.syms[name]
	if !ok {
		sym, _ = purego.Dlsym(g.lib, name)
		g.syms[name] = sym
	}
	if sym == 0 {
		return 999
	}
	rc, _, _ := purego.SyscallN(sym, args...)
	return uintptr(uint32(rc))
}

func (g *gpuDev) read(m *core.GPUMetrics) bool {
	if g == nil {
		return false
	}
	*m = core.GPUMetrics{Name: g.name}
	var mw, temp uint32
	var util struct{ GPU, Memory uint32 }
	if g.call("nvmlDeviceGetPowerUsage", g.handle, uintptr(unsafe.Pointer(&mw))) == 0 {
		m.PowerW = float64(mw) / 1000
	}
	if g.call("nvmlDeviceGetUtilizationRates", g.handle, uintptr(unsafe.Pointer(&util))) == 0 {
		m.Util = float64(util.GPU)
	}
	if g.call("nvmlDeviceGetTemperature", g.handle, 0, uintptr(unsafe.Pointer(&temp))) == 0 {
		m.TempC = float64(temp)
	}
	// v2 separa la VRAM reservada por el driver; así "usada" coincide con nvidia-smi.
	var mem2 struct {
		Version                     uint32
		Total, Reserved, Free, Used uint64
	}
	mem2.Version = uint32(unsafe.Sizeof(mem2)) | 2<<24
	if g.call("nvmlDeviceGetMemoryInfo_v2", g.handle, uintptr(unsafe.Pointer(&mem2))) == 0 {
		m.MemUsed, m.MemTotal = mem2.Used, mem2.Total
	} else {
		var mem struct{ Total, Free, Used uint64 }
		if g.call("nvmlDeviceGetMemoryInfo", g.handle, uintptr(unsafe.Pointer(&mem))) == 0 {
			m.MemUsed, m.MemTotal = mem.Used, mem.Total
		}
	}
	var sum, n float64
	for i := uint32(0); i < g.fans; i++ {
		var v uint32
		if g.call("nvmlDeviceGetFanSpeed_v2", g.handle, uintptr(i), uintptr(unsafe.Pointer(&v))) == 0 {
			sum, n = sum+float64(v), n+1
		}
	}
	if n > 0 {
		pct := sum / n
		m.FanPct = &pct
	}
	return true
}

func (g *gpuDev) close() {
	if g != nil {
		g.call("nvmlShutdown")
	}
}
