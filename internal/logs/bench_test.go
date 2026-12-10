package logs

// Benchmark de búsqueda con 1 M de líneas sintéticas (7 días, 4 equipos, 20 contenedores y
// 20 servicios de systemd, niveles con 75 % de info):
//
//	go test ./internal/logs -run '^$' -bench Queries -benchtime 20x
//
// La base se arma una vez (tarda alrededor de un minuto) y queda en la carpeta temporal del
// sistema para las corridas siguientes (SENTINEL_LOGS_BENCH_DB para otra ruta).
// Resultados en docs/PLAN.md (sección Logs).

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

const benchLines = 1_000_000

var benchWords = strings.Fields(`connection established closed reset refused timeout retry request response
	client server upstream downstream handler worker queue job task scheduler cron backup snapshot disk
	volume mount network interface address route dns query cache hit miss update install package service
	unit started stopped failed restart reload config loaded saved user session login logout token auth
	camera stream frame detect object person car motion recording segment clip event zone mqtt broker
	publish subscribe topic message payload sensor state entity automation script integration device
	temperature humidity power energy battery level signal wifi ethernet bluetooth zigbee usb kernel
	memory cpu load process thread pid signal exit code status ok warning error critical debug info`)

var benchUnits = func() []string {
	var u []string
	for _, s := range []string{"frigate", "homeassistant", "mosquitto", "adguard", "nginx", "postgres", "redis",
		"grafana", "jellyfin", "immich", "paperless", "vaultwarden", "uptime-kuma", "zigbee2mqtt", "esphome",
		"node-red", "syncthing", "nextcloud", "portainer", "watchtower"} {
		u = append(u, s)
	}
	for _, s := range []string{"ssh", "cron", "systemd-logind", "systemd-networkd", "systemd-resolved", "docker",
		"containerd", "tailscaled", "smartd", "rsyslog", "NetworkManager", "bluetooth", "avahi-daemon", "polkit",
		"udisks2", "fstrim", "apt-daily", "unattended-upgrades", "chrony", "sentinel-agent"} {
		u = append(u, s+".service")
	}
	return u
}()

func benchDB(b *testing.B) *Module {
	path := os.Getenv("SENTINEL_LOGS_BENCH_DB")
	if path == "" {
		path = filepath.Join(os.TempDir(), "sentinel-logs-bench-v2.db")
	}
	_, statErr := os.Stat(path)
	db, err := store.Open(path)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { db.Close() })
	vals := map[string][]byte{"logs.dedupe": []byte("0"), "logs.rate": []byte("0"), "logs.min_level": []byte(`"debug"`)}
	env := core.Env{DB: db, Bus: core.NewBus(), Log: nopLog{}, Prune: core.NewBudget(),
		Settings: &core.Store{Get: func(k string) ([]byte, bool) { v, ok := vals[k]; return v, ok }}}
	m := New(env).(*Module)
	if m.err != nil {
		b.Fatal(m.err)
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM logs_lines`).Scan(&n)
	if statErr == nil && n >= benchLines {
		return m
	}
	start := time.Now()
	r := rand.New(rand.NewPCG(1, 2))
	now := time.Now().UnixMilli()
	span := int64(7 * 24 * 3600_000)
	batch := make([]core.LogLine, 0, 5000)
	for i := n; i < benchLines; i++ {
		batch = append(batch, benchLine(r, now-span+int64(i)*span/benchLines))
		if len(batch) == cap(batch) {
			m.Ingest(batch)
			m.flush(context.Background())
			batch = batch[:0]
		}
	}
	m.Ingest(batch)
	m.flush(context.Background())
	db.Exec(`PRAGMA optimize`)
	b.Logf("base de %d líneas armada en %s", benchLines, time.Since(start).Round(time.Second))
	return m
}

func benchLine(r *rand.Rand, ts int64) core.LogLine {
	host := "server"
	switch x := r.IntN(100); {
	case x >= 95:
		host = "nas"
	case x >= 85:
		host = "main"
	case x >= 60:
		host = "hub"
	}
	unit := benchUnits[min(r.IntN(len(benchUnits)), r.IntN(len(benchUnits)))] // las primeras escriben más
	source := "journald"
	if !strings.Contains(unit, ".") {
		// Cada contenedor corre en un equipo; los servicios de systemd están en todos.
		source = "docker"
		host = []string{"server", "server", "server", "hub", "nas"}[len(unit)%5]
	}
	level := "info"
	switch x := r.IntN(1000); {
	case x < 50:
		level = "debug"
	case x < 100:
		level = "notice"
	case x < 200:
		level = "warn"
	case x < 240:
		level = "error"
	case x < 250:
		level = "crit"
	}
	var sb strings.Builder
	for j := range 6 + r.IntN(10) {
		if j > 0 {
			sb.WriteByte(' ')
		}
		if r.IntN(6) == 0 {
			fmt.Fprintf(&sb, "%d", r.IntN(100000))
		} else {
			sb.WriteString(benchWords[r.IntN(len(benchWords))])
		}
	}
	if r.IntN(5000) == 0 {
		sb.WriteString(" zzrareword")
	}
	return core.LogLine{TS: ts, Host: host, Source: source, Unit: unit, Level: level, Msg: sb.String()}
}

func BenchmarkQueries(b *testing.B) {
	m := benchDB(b)
	ctx := context.Background()
	now := time.Now().UnixMilli()
	day, week := now-24*3600_000, now-7*24*3600_000
	cases := []struct {
		name, kind, q string
		from          int64
	}{
		{"search/todo-24h", "search", "", day},
		{"search/todo-7d", "search", "", week},
		{"search/palabra-comun-7d", "search", "timeout", week},
		{"search/palabra-rara-7d", "search", "zzrareword", week},
		{"search/frase-7d", "search", `"connection refused"`, week},
		{"search/prefijo-7d", "search", "camer*", week},
		{"search/texto-y-exclusion-7d", "search", "timeout -retry", week},
		{"search/solo-exclusion-24h", "search", "-timeout", day},
		{"search/host-chico-error-7d", "search", "host:nas level:error", week},
		{"search/unit-comodin-warn-7d", "search", "unit:frigate* level:>=warn", week},
		{"search/texto-y-filtros-7d", "search", "timeout host:hub level:>=warn", week},
		{"search/crit-7d", "search", "level:crit", week},
		{"histogram/todo-24h", "histogram", "", day},
		{"histogram/todo-7d", "histogram", "", week},
		{"histogram/filtros-7d", "histogram", "host:hub level:>=warn", week},
		{"histogram/palabra-comun-24h", "histogram", "timeout", day},
		{"histogram/palabra-comun-7d", "histogram", "timeout", week},
		{"facets/todo-24h", "facets", "", day},
		{"facets/todo-7d", "facets", "", week},
		{"facets/palabra-comun-24h", "facets", "timeout", day},
		{"facets/palabra-rara-7d", "facets", "zzrareword", week},
	}
	for _, c := range cases {
		q, err := ParseQuery(c.q)
		if err != nil {
			b.Fatal(err)
		}
		r := request{q: q, from: c.from, to: now, limit: 200}
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				var err error
				switch c.kind {
				case "search":
					_, err = m.search(ctx, r)
				case "histogram":
					_, err = m.histogram(ctx, r)
				case "facets":
					_, err = m.facets(ctx, r)
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkIngest mide la escritura: líneas por segundo que entran en una tanda.
func BenchmarkIngest(b *testing.B) {
	m := testModule(b, map[string]any{"logs.dedupe": 0, "logs.rate": 0, "logs.min_level": "debug"})
	r := rand.New(rand.NewPCG(3, 4))
	now := time.Now().UnixMilli()
	batch := make([]core.LogLine, 5000)
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		for j := range batch {
			batch[j] = benchLine(r, now-int64(i*len(batch)+j))
		}
		m.Ingest(batch)
		m.flush(context.Background())
	}
	b.ReportMetric(float64(b.N*len(batch))/b.Elapsed().Seconds(), "líneas/s")
}
