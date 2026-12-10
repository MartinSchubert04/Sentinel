package hosts

import (
	"context"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// La historia trae w del enchufe (core.Hooks.HostPower) en todos los rangos, completa cpu_w
// y gpu_w con lo del enchufe cuando el equipo no los tiene y suma los períodos que solo
// tienen enchufe.
func TestHistoryPotenciaDelEnchufe(t *testing.T) {
	env, _ := testEnv(t)
	m := New(env).(*Module)
	now := time.Unix(1_765_000_000/86400*86400+12*3600, 0)
	m.now = func() time.Time { return now }
	cpuW := 30.0
	// Un minuto con cpu_w del equipo y sin GPU.
	m.Accept(core.AgentPayload{ID: "pc", Metrics: core.HostMetrics{CPU: 10, CPUW: &cpuW}})
	now = now.Add(2 * time.Minute)
	m.Accept(core.AgentPayload{ID: "pc", Metrics: core.HostMetrics{CPU: 10, CPUW: &cpuW}})

	gpu, other := 50.0, 7.0
	var steps []int64
	core.Hooks.HostPower = func(_ context.Context, host string, since, step int64) (map[int64]core.PowerAvg, error) {
		steps = append(steps, step)
		if host != "pc" {
			return nil, nil
		}
		b := (now.Unix() - 120) / step * step
		return map[int64]core.PowerAvg{
			b:        {W: 120, CPUW: &other, GPUW: &gpu},
			b - step: {W: 80},
		}, nil
	}
	defer func() { core.Hooks.HostPower = nil }()

	for _, rng := range []string{"1h", "24h", "7d", "30d", "12m"} {
		pts, err := m.history(context.Background(), "pc", rng)
		if err != nil {
			t.Fatalf("%s: %v", rng, err)
		}
		if len(pts) != 2 {
			t.Fatalf("%s: %d puntos, esperaba 2: %v", rng, len(pts), pts)
		}
		old, cur := pts[0], pts[1]
		if old["w"] != 80.0 || old["cpu"] != nil {
			t.Errorf("%s: período solo con enchufe: %v", rng, old)
		}
		if cur["w"] != 120.0 || cur["cpu_w"] != 30.0 || cur["gpu_w"] != 50.0 {
			t.Errorf("%s: w, cpu_w (del equipo) y gpu_w (del enchufe): %v", rng, cur)
		}
	}
	if got := steps; len(got) != 5 || got[4] != 86400 {
		t.Errorf("pasos: %v", got)
	}
	if _, err := m.history(context.Background(), "pc", "2y"); err == nil {
		t.Error("rango inválido")
	}
}
