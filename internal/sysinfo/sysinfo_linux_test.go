package sysinfo

import (
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Contra el /proc real del equipo donde corre el test.

func TestReaderLinux(t *testing.T) {
	r := New(Options{})
	defer r.Close()
	time.Sleep(200 * time.Millisecond)
	var m core.HostMetrics
	r.Metrics(&m)
	if m.RAMTotal == 0 || m.RAMUsed == 0 || m.RAMUsed > m.RAMTotal || m.Uptime <= 0 || m.DiskTotal == 0 {
		t.Fatalf("resumen sin datos: %+v", m)
	}
	if m.CPU < 0 || m.CPU > 100 {
		t.Fatalf("cpu = %v", m.CPU)
	}
	d := r.Detail()
	if len(d.Cores) == 0 || len(d.Procs) == 0 || len(d.Disks) == 0 {
		t.Fatalf("detalle incompleto: núcleos %d, procesos %d, discos %d", len(d.Cores), len(d.Procs), len(d.Disks))
	}
	var sum uint64
	for k, v := range d.RAM {
		if k != "cache" && k[:min(5, len(k))] != "unit:" {
			sum += v
		}
	}
	if len(d.RAM) > 0 && sum == 0 {
		t.Fatalf("desglose de RAM vacío: %v", d.RAM)
	}
	t.Logf("cpu=%q núcleos=%v ram=%v", d.CPUName, d.Cores, d.RAM)
}

func TestMetricsAllocs(t *testing.T) {
	r := New(Options{})
	defer r.Close()
	if r.gpu != nil {
		t.Skip("con NVML: purego asigna en cada llamada (solo en equipos con GPU NVIDIA)")
	}
	var m core.HostMetrics
	r.ctrAt = time.Now().Add(time.Hour) // el conteo de contenedores es cada 30 s: fuera de la cuenta
	allocs := testing.AllocsPerRun(50, func() { r.Metrics(&m) })
	if allocs > 0 {
		t.Fatalf("Metrics asigna %v veces por tick", allocs)
	}
}

func BenchmarkMetrics(b *testing.B) {
	r := New(Options{})
	defer r.Close()
	var m core.HostMetrics
	b.ReportAllocs()
	for b.Loop() {
		r.Metrics(&m)
	}
}

func BenchmarkDetail(b *testing.B) {
	r := New(Options{})
	defer r.Close()
	r.Detail()
	b.ReportAllocs()
	for b.Loop() {
		r.Detail()
	}
}
