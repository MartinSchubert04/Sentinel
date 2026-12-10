package sysinfo

import (
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

func BenchmarkMetricsWindows(b *testing.B) {
	r := New(Options{PawnIODir: b.TempDir()})
	defer r.Close()
	var m core.HostMetrics
	b.ReportAllocs()
	for b.Loop() {
		r.Metrics(&m)
	}
}

func BenchmarkPartesWindows(b *testing.B) {
	p := openPerf()
	defer p.close()
	b.Run("perf", func(b *testing.B) {
		for b.Loop() {
			p.read()
		}
	})
	b.Run("iftable", func(b *testing.B) {
		for b.Loop() {
			eachIfRow(func(ifRow) {})
		}
	})
	b.Run("mem", func(b *testing.B) {
		for b.Loop() {
			readMem()
		}
	})
	b.Run("cpu", func(b *testing.B) {
		for b.Loop() {
			readCPUTimes()
		}
	})
	b.Run("disco", func(b *testing.B) {
		for b.Loop() {
			diskSpace(`C:\`)
		}
	})
}

// Entre lecturas de la tabla completa, GetIfEntry2 de las interfaces físicas da lo mismo.
func TestNetBytesCache(t *testing.T) {
	r := &Reader{}
	now := time.Now()
	rx1, tx1 := r.netBytes(now) // tabla completa
	if len(r.ifIdx) == 0 {
		t.Skip("sin interfaces físicas conectadas")
	}
	rx2, tx2 := r.netBytes(now.Add(time.Second)) // GetIfEntry2
	if rx2 < rx1 || tx2 < tx1 || rx2-rx1 > 100<<20 || tx2-tx1 > 100<<20 {
		t.Errorf("tabla %d/%d, por interfaz %d/%d", rx1, tx1, rx2, tx2)
	}
}
