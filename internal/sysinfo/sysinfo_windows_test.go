package sysinfo

import (
	"encoding/binary"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Corre sobre el Windows real: tiene que medir sin permisos de administrador.
func TestWindowsReader(t *testing.T) {
	p := openPerf()
	if p != nil {
		t.Logf("perf: zonas %+v", p.temps)
		p.close()
	}
	r := New(Options{PawnIODir: t.TempDir()})
	defer r.Close()
	time.Sleep(1100 * time.Millisecond)
	var m core.HostMetrics
	r.Metrics(&m)
	if m.RAMTotal == 0 || m.RAMUsed == 0 || m.DiskTotal == 0 || m.Uptime == 0 {
		t.Errorf("resumen incompleto: %+v", m)
	}
	t.Logf("temp %v cpu_w %v", ptrVal(m.TempC), ptrVal(m.CPUW))
	d := r.Detail()
	if len(d.Cores) == 0 || len(d.Procs) == 0 || len(d.Disks) == 0 {
		t.Fatalf("detalle incompleto: %d núcleos, %d procesos, %d discos", len(d.Cores), len(d.Procs), len(d.Disks))
	}
	var parts uint64
	for k, v := range d.RAM {
		if k == "procesos" || k == "kernel" || k == "modificada" {
			parts += v
		}
	}
	if d.RAM["procesos"] == 0 || d.RAM["commit"] == 0 || parts > m.RAMTotal {
		t.Errorf("desglose de RAM: %v (total %d)", d.RAM, m.RAMTotal)
	}
	t.Logf("ram %v", d.RAM)
	t.Logf("discos %+v", d.Disks)
	t.Logf("sensores %+v", d.Sensors)
}

func ptrVal(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

// Una respuesta de PerfQueryCounterData armada a mano: los bloques vienen en cualquier orden
// y se reconocen por los ids de sus contadores.
func TestParsePerfData(t *testing.T) {
	le := binary.LittleEndian
	u32 := func(b []byte, v uint32) []byte { return le.AppendUint32(b, v) }
	inst := func(name string, vals map[uint32]uint64, ids []uint32) []byte {
		u := utf16.Encode([]rune(name + "\x00"))
		nameB := make([]byte, 0, len(u)*2)
		for _, c := range u {
			nameB = le.AppendUint16(nameB, c)
		}
		for len(nameB)%8 != 0 {
			nameB = append(nameB, 0)
		}
		b := u32(u32(nil, uint32(8+len(nameB))), 0)
		b = append(b, nameB...)
		for _, id := range ids {
			b = u32(u32(b, 8), 16)
			b = le.AppendUint64(b, vals[id])
		}
		return b
	}
	block := func(ids []uint32, insts ...[]byte) []byte {
		mc := u32(u32(nil, uint32(8+4*len(ids)+4*(len(ids)%2))), uint32(len(ids)))
		for _, id := range ids {
			mc = u32(mc, id)
		}
		for len(mc)%8 != 0 {
			mc = append(mc, 0)
		}
		var body []byte
		for _, in := range insts {
			body = append(body, in...)
		}
		mi := u32(u32(nil, uint32(8+len(body))), uint32(len(insts)))
		payload := append(append(mc, mi...), body...)
		return append(u32(u32(u32(u32(nil, 0), 6), uint32(16+len(payload))), 0), payload...)
	}
	energy := []uint32{1, 2, 3, 4}
	thermal := []uint32{0, 1, 2, 3}
	b1 := block(energy, inst("RAPL_Package0_PKG", map[uint32]uint64{1: 1000, 2: 5e9}, energy))
	b2 := block(thermal, inst(`\_TZ.TZS0`, map[uint32]uint64{3: 3232}, thermal))
	hdr := make([]byte, 48)
	le.PutUint32(hdr[4:], 2)
	buf := append(append(hdr, b1...), b2...)
	got := map[string][5]uint64{}
	kinds := map[string]int{}
	parsePerfData(buf, func(set int, name string, v *[5]uint64) { got[name], kinds[name] = *v, set })
	if kinds["RAPL_Package0_PKG"] != perfEnergy || got["RAPL_Package0_PKG"][emiEnergy] != 5e9 || got["RAPL_Package0_PKG"][emiTime] != 1000 {
		t.Errorf("RAPL: %v %v", kinds, got)
	}
	if kinds[`\_TZ.TZS0`] != perfThermal || got[`\_TZ.TZS0`][tzHighPrecision] != 3232 {
		t.Errorf("zona térmica: %v %v", kinds, got)
	}
	parsePerfData(buf[:70], func(int, string, *[5]uint64) {}) // cortado: no tiene que romper
	if raplLabel("RAPL_Package0_PP1") != "GPU integrada" || raplLabel("RAPL_Package1_PKG") != "CPU paquete 1" {
		t.Error("raplLabel")
	}
}
