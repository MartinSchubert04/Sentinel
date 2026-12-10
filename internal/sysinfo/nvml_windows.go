package sysinfo

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// GPU NVIDIA por nvml.dll (lo mismo que usa nvidia-smi), sin lanzar procesos.

var (
	nvmlDLL         = syscall.NewLazyDLL(filepath.Join(os.Getenv("SystemRoot"), "System32", "nvml.dll"))
	nvmlInit        = nvmlDLL.NewProc("nvmlInit_v2")
	nvmlShutdown    = nvmlDLL.NewProc("nvmlShutdown")
	nvmlHandle      = nvmlDLL.NewProc("nvmlDeviceGetHandleByIndex_v2")
	nvmlName        = nvmlDLL.NewProc("nvmlDeviceGetName")
	nvmlPower       = nvmlDLL.NewProc("nvmlDeviceGetPowerUsage")
	nvmlUtil        = nvmlDLL.NewProc("nvmlDeviceGetUtilizationRates")
	nvmlMemory      = nvmlDLL.NewProc("nvmlDeviceGetMemoryInfo")
	nvmlMemoryV2    = nvmlDLL.NewProc("nvmlDeviceGetMemoryInfo_v2")
	nvmlTemperature = nvmlDLL.NewProc("nvmlDeviceGetTemperature")
	nvmlNumFans     = nvmlDLL.NewProc("nvmlDeviceGetNumFans")
	nvmlFanSpeed    = nvmlDLL.NewProc("nvmlDeviceGetFanSpeed_v2")
)

type gpuDev struct {
	handle uintptr
	name   string
	fans   uint32
	fanV   float64
}

func gpuOpen() *gpuDev {
	if nvmlDLL.Load() != nil {
		return nil
	}
	if rc, _, _ := nvmlInit.Call(); rc != 0 {
		return nil
	}
	g := &gpuDev{}
	if rc, _, _ := nvmlHandle.Call(0, uintptr(unsafe.Pointer(&g.handle))); rc != 0 {
		return nil
	}
	var buf [96]byte
	if rc, _, _ := nvmlName.Call(g.handle, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); rc == 0 {
		for i, c := range buf {
			if c == 0 {
				g.name = string(buf[:i])
				break
			}
		}
	}
	if nvmlNumFans.Find() == nil {
		nvmlNumFans.Call(g.handle, uintptr(unsafe.Pointer(&g.fans)))
	}
	return g
}

func (g *gpuDev) read(m *core.GPUMetrics) bool {
	if g == nil {
		return false
	}
	*m = core.GPUMetrics{Name: g.name}
	var mw, temp uint32
	var util struct{ GPU, Memory uint32 }
	if rc, _, _ := nvmlPower.Call(g.handle, uintptr(unsafe.Pointer(&mw))); rc == 0 {
		m.PowerW = float64(mw) / 1000
	}
	if rc, _, _ := nvmlUtil.Call(g.handle, uintptr(unsafe.Pointer(&util))); rc == 0 {
		m.Util = float64(util.GPU)
	}
	if rc, _, _ := nvmlTemperature.Call(g.handle, 0, uintptr(unsafe.Pointer(&temp))); rc == 0 {
		m.TempC = float64(temp)
	}
	// v2 separa la VRAM reservada por el driver; así "usada" coincide con nvidia-smi.
	var mem2 struct {
		Version                     uint32
		Total, Reserved, Free, Used uint64
	}
	mem2.Version = uint32(unsafe.Sizeof(mem2)) | 2<<24
	got := false
	if nvmlMemoryV2.Find() == nil {
		if rc, _, _ := nvmlMemoryV2.Call(g.handle, uintptr(unsafe.Pointer(&mem2))); rc == 0 {
			m.MemUsed, m.MemTotal, got = mem2.Used, mem2.Total, true
		}
	}
	if !got {
		var mem struct{ Total, Free, Used uint64 }
		if rc, _, _ := nvmlMemory.Call(g.handle, uintptr(unsafe.Pointer(&mem))); rc == 0 {
			m.MemUsed, m.MemTotal = mem.Used, mem.Total
		}
	}
	if g.fans > 0 && nvmlFanSpeed.Find() == nil {
		var sum, n float64
		for i := uint32(0); i < g.fans; i++ {
			var v uint32
			if rc, _, _ := nvmlFanSpeed.Call(g.handle, uintptr(i), uintptr(unsafe.Pointer(&v))); rc == 0 {
				sum, n = sum+float64(v), n+1
			}
		}
		if n > 0 {
			g.fanV = sum / n
			m.FanPct = &g.fanV
		}
	}
	return true
}

func (g *gpuDev) close() {
	if g != nil {
		nvmlShutdown.Call()
	}
}
