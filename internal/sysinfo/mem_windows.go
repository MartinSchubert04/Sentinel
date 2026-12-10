package sysinfo

import (
	"sort"
	"unsafe"
)

// Desglose de la RAM en Windows (HostDetail.RAM), en bytes. Las mismas categorías que el
// Administrador de tareas y RAMMap, de NtQuerySystemInformation(SystemMemoryListInformation),
// que no pide permisos de administrador:
//
//	procesos      working set privado de todos los procesos (lo que es solo de cada uno)
//	kernel        el resto de lo que está en uso: kernel, drivers, páginas compartidas entre
//	              procesos (DLLs), caché del sistema que está en uso
//	modificada    páginas que hay que escribir al disco antes de reusarlas (cuenta como en uso)
//	cache         lista en espera (standby): caché que se libera sola, no cuenta como en uso
//	proc:<nombre> los programas que más usan (working set privado sumando todos sus procesos,
//	              hasta 6, de 8 MB para arriba), ya contados dentro de procesos
//	commit        memoria comprometida (lo que los programas reservaron: RAM + paginación) y
//	commit_limit  su límite. No son partes de la RAM.
//
// procesos + kernel + modificada = RAMUsed del resumen; lo que falta para el total es libre.

const pageSize = 4096 // páginas de 4 KB en todas las arquitecturas de Windows actuales

type memLists struct {
	standby, modified, free uint64 // bytes
}

// readMemLists lee SYSTEM_MEMORY_LIST_INFORMATION: ZeroPageCount, FreePageCount,
// ModifiedPageCount, ModifiedNoWritePageCount, BadPageCount, PageCountByPriority[8] (standby),
// RepurposedPagesByPriority[8], ModifiedPageCountPageFile (todos ULONG_PTR).
func readMemLists() (memLists, bool) {
	var buf [22]uint64
	var ret uint32
	st, _, _ := procNtQuerySystemInfo.Call(80, uintptr(unsafe.Pointer(&buf[0])), unsafe.Sizeof(buf), uintptr(unsafe.Pointer(&ret)))
	if uint32(st) != 0 || ret < 13*8 {
		return memLists{}, false
	}
	var standby uint64
	for _, v := range buf[5:13] {
		standby += v
	}
	return memLists{
		standby:  standby * pageSize,
		modified: (buf[2] + buf[3]) * pageSize,
		free:     (buf[0] + buf[1]) * pageSize,
	}, true
}

// ramBreakdown arma el desglose. private es la suma del working set privado de los procesos
// y byName lo mismo por nombre de programa (de collectProcs).
func ramBreakdown(private uint64, byName map[string]uint64) map[string]uint64 {
	ms := readMem()
	used := ms.TotalPhys - min(ms.AvailPhys, ms.TotalPhys)
	out := map[string]uint64{}
	inUse := used
	if l, ok := readMemLists(); ok {
		out["cache"] = l.standby
		out["modificada"] = min(l.modified, used)
		inUse -= out["modificada"]
	}
	// Las lecturas no son simultáneas: se acota para que las partes no pasen del total.
	out["procesos"] = min(private, inUse)
	out["kernel"] = inUse - out["procesos"]
	if ms.TotalPage > 0 {
		out["commit"] = ms.TotalPage - min(ms.AvailPage, ms.TotalPage)
		out["commit_limit"] = ms.TotalPage
	}
	type prog struct {
		name  string
		bytes uint64
	}
	progs := make([]prog, 0, len(byName))
	for n, b := range byName {
		progs = append(progs, prog{n, b})
	}
	sort.Slice(progs, func(i, j int) bool { return progs[i].bytes > progs[j].bytes })
	for i, p := range progs {
		if i == 6 || p.bytes < 8<<20 {
			break
		}
		out["proc:"+p.name] = p.bytes
	}
	return out
}
