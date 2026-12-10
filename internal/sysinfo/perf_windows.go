package sysinfo

import (
	"encoding/binary"
	"strings"
	"syscall"
	"unsafe"
)

// Temperaturas de las zonas térmicas de ACPI y potencia de la CPU (RAPL) sin drivers ni
// permisos de administrador: los contadores de rendimiento "Thermal Zone Information" y
// "Energy Meter" que publica el kernel, leídos con la API de consumo de PerfLib V2 de
// advapi32 (PerfOpenQueryHandle/PerfQueryCounterData). Es lo mismo que lee el Monitor de
// rendimiento, pero sin pdh.dll: PDH suma ~7 MB de working set al proceso y esto ~1 MB.
// Una lectura de los dos conjuntos tarda ~0,5 ms.
//
// Limitaciones: las zonas de ACPI son las que define la placa; en una notebook suelen seguir
// a la CPU, en un escritorio pueden ser de la placa o no existir. "Energy Meter" existe si
// el firmware expone RAPL por la interfaz EMI de Windows (común en notebooks Intel, no
// siempre en escritorios). Si el driver PawnIO está, la temperatura y la potencia de la CPU
// salen de ahí (más precisas) y esto queda para los sensores del detalle.

var (
	procPerfOpenQueryHandle  = advapi32.NewProc("PerfOpenQueryHandle")
	procPerfCloseQueryHandle = advapi32.NewProc("PerfCloseQueryHandle")
	procPerfAddCounters      = advapi32.NewProc("PerfAddCounters")
	procPerfQueryCounterData = advapi32.NewProc("PerfQueryCounterData")
)

// GUIDs de los conjuntos de contadores (fijos: los define el manifiesto del proveedor).
var (
	guidThermalZone = [16]byte{0x12, 0x54, 0xbc, 0x52, 0xc2, 0xda, 0x9c, 0x44, 0x8b, 0xc2, 0x96, 0x44, 0x38, 0x88, 0xfe, 0x6b} // {52bc5412-dac2-449c-8bc2-96443888fe6b}
	guidEnergyMeter = [16]byte{0x0d, 0xf2, 0xeb, 0x06, 0xfb, 0x17, 0x38, 0x43, 0xa0, 0x8d, 0x7a, 0x99, 0xf1, 0x7c, 0xa6, 0x78} // {06ebf20d-17fb-4338-a08d-7a99f17ca678}
)

const (
	tzHighPrecision = 3 // décimas de kelvin
	emiTime         = 1 // milisegundos
	emiEnergy       = 2 // picovatios-hora, acumulado
)

// perfTemp es una zona térmica; perfPower la potencia de un canal RAPL entre dos lecturas.
type perfTemp struct {
	name string
	c    float64
}

type perfPower struct {
	name string
	w    float64
}

type perfReader struct {
	q    uintptr
	buf  []byte
	last map[string][2]uint64 // canal RAPL → {ms, pWh} de la lectura anterior

	temps  []perfTemp
	powers []perfPower
}

// openPerf abre la consulta; nil si no hay ninguno de los dos conjuntos.
func openPerf() *perfReader {
	if procPerfOpenQueryHandle.Find() != nil {
		return nil // Windows anterior a 10
	}
	var q uintptr
	if rc, _, _ := procPerfOpenQueryHandle.Call(0, uintptr(unsafe.Pointer(&q))); rc != 0 {
		return nil
	}
	ok := false
	for _, g := range [][16]byte{guidThermalZone, guidEnergyMeter} {
		// PERF_COUNTER_IDENTIFIER (40 bytes) + nombre de instancia "*": todos los contadores
		// (PERF_WILDCARD_COUNTER) de todas las instancias.
		var id [48]byte
		copy(id[:], g[:])
		le := binary.LittleEndian
		le.PutUint32(id[20:], uint32(len(id)))
		le.PutUint32(id[24:], 0xFFFFFFFF)
		le.PutUint32(id[28:], 0xFFFFFFFF)
		id[40] = '*'
		if rc, _, _ := procPerfAddCounters.Call(q, uintptr(unsafe.Pointer(&id[0])), uintptr(len(id))); rc == 0 && le.Uint32(id[16:]) == 0 {
			ok = true
		}
	}
	if !ok {
		procPerfCloseQueryHandle.Call(q)
		return nil
	}
	p := &perfReader{q: q, buf: make([]byte, 2048), last: map[string][2]uint64{}}
	p.read()
	return p
}

func (p *perfReader) close() {
	if p != nil {
		procPerfCloseQueryHandle.Call(p.q)
	}
}

// read actualiza temps y powers. La potencia es el promedio desde la lectura anterior.
func (p *perfReader) read() {
	if p == nil {
		return
	}
	p.temps, p.powers = p.temps[:0], p.powers[:0]
	var got uint32
	for {
		rc, _, _ := procPerfQueryCounterData.Call(p.q, uintptr(unsafe.Pointer(&p.buf[0])), uintptr(len(p.buf)), uintptr(unsafe.Pointer(&got)))
		if (rc == 8 || rc == 122) && got > uint32(len(p.buf)) && got < 1<<20 { // ERROR_NOT_ENOUGH_MEMORY, ERROR_INSUFFICIENT_BUFFER
			p.buf = make([]byte, got)
			continue
		}
		if rc != 0 {
			return
		}
		break
	}
	parsePerfData(p.buf[:got], func(set int, inst string, vals *[5]uint64) {
		switch set {
		case perfThermal:
			if v := vals[tzHighPrecision]; v > 2000 && v < 4500 { // entre -73 °C y 177 °C: si no, no es una lectura
				p.temps = append(p.temps, perfTemp{name: strings.TrimPrefix(inst, `\_TZ.`), c: float64(v)/10 - 273.15})
			}
		case perfEnergy:
			if inst == "_Total" {
				return
			}
			cur := [2]uint64{vals[emiTime], vals[emiEnergy]}
			if prev, ok := p.last[inst]; ok && cur[0] > prev[0] && cur[1] >= prev[1] {
				// pWh → J es ×3,6e-9; ms → s es ÷1000.
				p.powers = append(p.powers, perfPower{name: inst, w: float64(cur[1]-prev[1]) * 3.6e-6 / float64(cur[0]-prev[0])})
			}
			p.last[inst] = cur
		}
	})
}

// cpuTemp es la zona más caliente (-1 si no hay).
func (p *perfReader) cpuTemp() float64 {
	t := -1.0
	if p != nil {
		for _, z := range p.temps {
			t = max(t, z.c)
		}
	}
	return t
}

// pkgW es la potencia del paquete de la CPU (-1 si no hay).
func (p *perfReader) pkgW() float64 {
	if p != nil {
		for _, x := range p.powers {
			if strings.HasSuffix(x.name, "_PKG") {
				return x.w
			}
		}
	}
	return -1
}

// raplLabel: "RAPL_Package0_PP0" → "núcleos".
func raplLabel(name string) string {
	_, ch, _ := strings.Cut(name, "Package")
	pkg, ch, _ := strings.Cut(ch, "_")
	l := map[string]string{"PKG": "CPU paquete", "PP0": "CPU núcleos", "PP1": "GPU integrada", "DRAM": "memoria", "PSYS": "plataforma"}[ch]
	if l == "" {
		l = ch
	}
	if pkg != "0" {
		l += " " + pkg
	}
	return l
}

// Qué conjunto es cada bloque de la respuesta. Los bloques no vienen en el orden en que se
// agregaron y no dicen su GUID: se reconocen por los ids de sus contadores (las zonas
// térmicas van de 0 a 3; Energy Meter, de 1 a 4).
const (
	perfThermal = iota
	perfEnergy
)

// parsePerfData recorre la respuesta de PerfQueryCounterData: PERF_DATA_HEADER y un bloque por
// cada conjunto agregado. Cada bloque PERF_COUNTERSET trae los ids de los contadores
// (PERF_MULTI_COUNTERS) y las instancias (PERF_MULTI_INSTANCES): PERF_INSTANCE_HEADER +
// nombre UTF-16 + un PERF_COUNTER_DATA por contador. fn recibe el conjunto (perfThermal o
// perfEnergy), la instancia y los valores por id de contador (ids 0 a 4).
func parsePerfData(b []byte, fn func(set int, inst string, vals *[5]uint64)) {
	le := binary.LittleEndian
	if len(b) < 48 {
		return
	}
	n := int(le.Uint32(b[4:]))
	off := 48 // sizeof(PERF_DATA_HEADER)
	var ids [16]uint32
	for blk := 0; blk < n && off+16 <= len(b); blk++ {
		status, typ, size := le.Uint32(b[off:]), le.Uint32(b[off+4:]), int(le.Uint32(b[off+8:]))
		end := off + size
		if size < 16 || end > len(b) {
			return
		}
		if status != 0 || typ != 6 { // PERF_COUNTERSET
			off = end
			continue
		}
		p := off + 16
		msz, nc := int(le.Uint32(b[p:])), int(le.Uint32(b[p+4:]))
		if nc > len(ids) || p+8+4*nc > end {
			return
		}
		kind := perfEnergy
		for k := 0; k < nc; k++ {
			ids[k] = le.Uint32(b[p+8+4*k:])
			if ids[k] == 0 {
				kind = perfThermal
			}
		}
		p += msz
		if p+8 > end {
			return
		}
		ninst := int(le.Uint32(b[p+4:]))
		q := p + 8
		for j := 0; j < ninst && q+8 <= end; j++ {
			isz := int(le.Uint32(b[q:]))
			if isz < 8 || q+isz > end {
				return
			}
			nameU := unsafe.Slice((*uint16)(unsafe.Pointer(&b[q+8])), (isz-8)/2)
			name := syscall.UTF16ToString(nameU)
			r := q + isz
			var vals [5]uint64
			for k := 0; k < nc && r+8 <= end; k++ {
				dsz, sz := le.Uint32(b[r:]), int(le.Uint32(b[r+4:]))
				if sz < 8 || r+sz > end {
					return
				}
				if ids[k] < uint32(len(vals)) {
					switch dsz {
					case 4:
						vals[ids[k]] = uint64(le.Uint32(b[r+8:]))
					case 8:
						vals[ids[k]] = le.Uint64(b[r+8:])
					}
				}
				r += sz
			}
			fn(kind, name, &vals)
			q = r
		}
		off = end
	}
}
