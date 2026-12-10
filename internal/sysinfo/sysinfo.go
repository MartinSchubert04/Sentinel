// Package sysinfo lee el estado del equipo donde corre: el resumen barato de cada push
// (core.HostMetrics) y el detalle caro (core.HostDetail), que solo se pide cuando alguien
// mira el equipo en la UI. Una implementación por sistema operativo:
//
//   - Linux (sysinfo_linux.go): /proc y /sys. Los archivos del resumen quedan abiertos y se
//     releen con pread(2) en un buffer fijo: cero asignaciones por tick. Contenedores por
//     cgroups v2 (sin preguntarle a Docker salvo los nombres), GPU NVIDIA por NVML con purego
//     (solo amd64, y solo si está libnvidia-ml.so.1).
//   - Windows (sysinfo_windows.go): llamadas directas a la API (sin WMI ni procesos), sin
//     permisos de administrador: listas de memoria (mem_windows.go), IO por volumen
//     (disk_windows.go), zonas térmicas de ACPI y potencia RAPL por los contadores del kernel
//     (perf_windows.go) y NVML por nvml.dll. Si está el driver PawnIO (hace falta correr como
//     administrador o LocalSystem), la temperatura, la potencia y el ventilador de la CPU
//     salen de ahí.
//
// Reader no es seguro para usar desde varias goroutines a la vez: lo usa un solo loop.
//
// # Desglose de RAM (HostDetail.RAM)
//
// En Linux, la RAM en uso (total - disponible) repartida por cgroup, en bytes:
//
//	contenedores  contenedores de Docker (memoria propia: anon + kernel + shmem)
//	docker        el motor de Docker (dockerd + containerd)
//	servicios     el resto de los servicios del sistema (system.slice, init.scope)
//	sesiones      las sesiones de usuario (escritorio, kiosco, SSH: user.slice)
//	kernel        lo que queda: kernel, buffers propios, páginas sin cgroup
//	cache         caché de disco (no cuenta como en uso; se libera sola)
//	unit:<nombre> los servicios o scopes que más usan (hasta 6, de 8 MB para arriba),
//	              ya contados dentro de servicios, sesiones o docker
//
// contenedores + docker + servicios + sesiones + kernel = RAMUsed del resumen.
//
// En Windows las claves son otras (procesos, kernel, modificada, cache, proc:<nombre>,
// commit y commit_limit): ver mem_windows.go.
package sysinfo

import "time"

// Options configura el Reader.
type Options struct {
	// PawnIODir es la carpeta con IntelMSR.bin y LpcIO.bin (solo Windows). Vacío = la
	// carpeta del ejecutable.
	PawnIODir string
}

// TopProcs es cuántos procesos van en el detalle.
const TopProcs = 15

// rate devuelve el ritmo por segundo de un contador entre dos lecturas; 0 si el contador
// volvió para atrás (reinicio, interfaz nueva) o no pasó tiempo.
func rate(cur, prev uint64, dt float64) float64 {
	if cur < prev || dt <= 0 {
		return 0
	}
	return float64(cur-prev) / dt
}

// counters guarda la lectura anterior de los contadores del resumen (CPU y red) y los
// últimos ritmos. Si se vuelve a medir antes de medio segundo (el primer push, justo después
// de New), repite los ritmos anteriores en vez de calcularlos sobre milisegundos.
type counters struct {
	cpu                     cpuTimes
	rx, tx                  uint64
	at                      time.Time
	lastCPU, lastRX, lastTX float64
}

func (c *counters) update(now time.Time, cpu cpuTimes, rx, tx uint64) (cpuPct, rxRate, txRate float64) {
	dt := now.Sub(c.at).Seconds()
	switch {
	case c.at.IsZero():
	case dt < 0.5:
		return c.lastCPU, c.lastRX, c.lastTX
	default:
		c.lastCPU, c.lastRX, c.lastTX = cpu.usage(c.cpu), rate(rx, c.rx, dt), rate(tx, c.tx, dt)
	}
	c.cpu, c.rx, c.tx, c.at = cpu, rx, tx, now
	return c.lastCPU, c.lastRX, c.lastTX
}
