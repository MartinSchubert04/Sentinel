package hosts

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

// Columnas de hosts_minute y hosts_hour: promedios del período. Las que pueden faltar (un
// equipo sin sensor de temperatura o sin GPU) quedan NULL y no bajan el promedio.
var cols = []string{
	"cpu", "load1", "ram_used", "ram_total", "swap_used", "temp", "net_rx", "net_tx",
	"disk_used", "disk_total", "cpu_w", "gpu_w", "gpu_util", "gpu_temp", "containers", "fan_rpm",
}

const ncols = 16

func colDefs() string {
	var sb strings.Builder
	for _, c := range cols {
		sb.WriteString(", " + c + " REAL")
	}
	return sb.String()
}

// values: de una placa solo valen la RAM y la temperatura; el resto no se mide.
func values(m core.HostMetrics, device bool) [ncols]*float64 {
	f := func(x float64) *float64 { return &x }
	u := func(x uint64) *float64 { return f(float64(x)) }
	v := [ncols]*float64{
		f(m.CPU), f(m.Load1), u(m.RAMUsed), u(m.RAMTotal), u(m.SwapUsed), m.TempC, f(m.NetRX), f(m.NetTX),
		u(m.DiskUsed), u(m.DiskTotal), m.CPUW, nil, nil, nil, f(float64(m.Containers)), m.FanRPM,
	}
	if device {
		return [ncols]*float64{2: v[2], 3: v[3], 5: v[5]}
	}
	if g := m.GPU; g != nil {
		v[11], v[12], v[13] = f(g.PowerW), f(g.Util), f(g.TempC)
	}
	return v
}

// acc acumula los pushes del minuto en curso de un equipo.
type acc struct {
	ts  int64
	n   int
	sum [ncols]float64
	cnt [ncols]int
}

// add suma un push; si empezó otro minuto devuelve el anterior, ya cerrado, para guardarlo.
func (a *acc) add(ts int64, m core.HostMetrics, device bool) (done acc, ok bool) {
	minute := ts / 60 * 60
	if a.n > 0 && a.ts != minute {
		done, ok = *a, true
		*a = acc{}
	}
	a.ts = minute
	a.n++
	for i, v := range values(m, device) {
		if v != nil {
			a.sum[i] += *v
			a.cnt[i]++
		}
	}
	return
}

func (m *Module) flush(id string, a acc) {
	args := []any{id, a.ts, a.n}
	for i := range cols {
		if a.cnt[i] > 0 {
			args = append(args, a.sum[i]/float64(a.cnt[i]))
		} else {
			args = append(args, nil)
		}
	}
	ph := strings.Repeat(",?", ncols)
	var upd []string
	for _, c := range append([]string{"n"}, cols...) {
		upd = append(upd, c+"=excluded."+c)
	}
	hour := a.ts / 3600 * 3600
	tx, err := m.env.DB.Begin()
	if err == nil {
		_, err = tx.Exec(`INSERT INTO hosts_minute(host, ts, n, `+strings.Join(cols, ", ")+`) VALUES(?,?,?`+ph+`)
			ON CONFLICT(host, ts) DO UPDATE SET `+strings.Join(upd, ", "), args...)
		if err == nil {
			_, err = tx.Exec(`INSERT OR REPLACE INTO hosts_hour SELECT host, ts/3600*3600, SUM(n)`+avgCols()+`
				FROM hosts_minute WHERE host=? AND ts>=? AND ts<? GROUP BY 1, 2`, id, hour, hour+3600)
		}
		if err == nil {
			err = tx.Commit()
		} else {
			tx.Rollback()
		}
	}
	if err != nil {
		m.env.Log.Log("warn", "hosts", "no se pudo guardar el minuto", "id", id, "err", err)
	}
}

// avgCols: promedio ponderado por muestras de cada columna, ignorando los NULL.
func avgCols() string {
	var sb strings.Builder
	for _, c := range cols {
		fmt.Fprintf(&sb, ", SUM(%[1]s*n)/SUM(CASE WHEN %[1]s IS NULL THEN 0 ELSE n END)", c)
	}
	return sb.String()
}

// flushAll guarda los minutos de equipos que dejaron de mandar (o todos, al cerrar).
func (m *Module) flushAll(force bool) {
	now := m.now().Unix()
	type item struct {
		id string
		a  acc
	}
	var todo []item
	m.mu.Lock()
	for id, h := range m.hosts {
		if h.acc.n > 0 && (force || now/60*60 > h.acc.ts+60) {
			todo = append(todo, item{id, h.acc})
			h.acc = acc{}
		}
	}
	m.mu.Unlock()
	for _, it := range todo {
		m.flush(it.id, it.a)
	}
}

func (m *Module) cleanup(ctx context.Context) {
	days := store.Int(m.env.Settings, "hosts.minute_days", 7)
	cut := m.now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	if _, err := m.env.DB.ExecContext(ctx, `DELETE FROM hosts_minute WHERE ts < ?`, cut); err != nil {
		m.env.Log.Log("warn", "hosts", "no se pudieron borrar minutos viejos", "err", err)
	}
}

// prune libera espacio para el presupuesto: primero minutos, después horas, lo más viejo.
func (m *Module) prune(ctx context.Context, bytes int64) error {
	n, err := store.PruneOldest(ctx, m.env.DB, "hosts_minute", "host, ts", bytes)
	if err != nil || n > 0 {
		return err
	}
	_, err = store.PruneOldest(ctx, m.env.DB, "hosts_hour", "host, ts", bytes)
	return err
}

// history devuelve la serie de un equipo: 1h y 24h salen de los minutos, 7d, 30d y 12m de las
// horas. Cada punto trae además w, la potencia del enchufe del equipo (core.Hooks.HostPower,
// de power; null sin enchufe), y cpu_w y gpu_w se completan con lo que guardó el enchufe en
// los períodos en que el equipo no los tiene (por ejemplo, el histórico importado).
func (m *Module) history(ctx context.Context, id, rng string) ([]map[string]any, error) {
	now := m.now().Unix()
	var table string
	var since, step int64
	switch rng {
	case "1h":
		table, since, step = "hosts_minute", now-3600, 60
	case "", "24h":
		table, since, step = "hosts_minute", now-86400, 600
	case "7d":
		table, since, step = "hosts_hour", now-7*86400, 3600
	case "30d":
		table, since, step = "hosts_hour", now-30*86400, 6*3600
	case "12m":
		table, since, step = "hosts_hour", now-365*86400, 86400
	default:
		return nil, fmt.Errorf("rango inválido (1h, 24h, 7d, 30d, 12m)")
	}
	since = since / step * step
	rows, err := m.env.DB.QueryContext(ctx, fmt.Sprintf(`SELECT ts/%[1]d*%[1]d b`+avgCols()+` FROM %[2]s
		WHERE host=? AND ts>=? GROUP BY b ORDER BY b`, step, table), id, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pw map[int64]core.PowerAvg
	if f := core.Hooks.HostPower; f != nil {
		if pw, err = f(ctx, id, since, step); err != nil {
			m.env.Log.Log("warn", "hosts", "no se pudo leer la potencia del enchufe", "id", id, "err", err)
		}
	}
	out := []map[string]any{}
	seen := map[int64]bool{}
	for rows.Next() {
		var t int64
		vals := make([]*float64, ncols)
		dest := []any{&t}
		for i := range vals {
			dest = append(dest, &vals[i])
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		p := map[string]any{"t": t}
		for i, c := range cols {
			if vals[i] != nil {
				p[c] = *vals[i]
			} else {
				p[c] = nil
			}
		}
		addPower(p, pw, t)
		seen[t] = true
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Períodos con enchufe y sin datos del equipo (el equipo apagado o sin agente todavía).
	added := false
	for t := range pw {
		if !seen[t] {
			p := map[string]any{"t": t}
			for _, c := range cols {
				p[c] = nil
			}
			addPower(p, pw, t)
			out = append(out, p)
			added = true
		}
	}
	if added {
		slices.SortFunc(out, func(a, b map[string]any) int { return cmp.Compare(a["t"].(int64), b["t"].(int64)) })
	}
	return out, nil
}

// addPower pone w del enchufe y completa cpu_w y gpu_w si el equipo no los tiene.
func addPower(p map[string]any, pw map[int64]core.PowerAvg, t int64) {
	a, ok := pw[t]
	if !ok {
		p["w"] = nil
		return
	}
	p["w"] = a.W
	if p["cpu_w"] == nil && a.CPUW != nil {
		p["cpu_w"] = *a.CPUW
	}
	if p["gpu_w"] == nil && a.GPUW != nil {
		p["gpu_w"] = *a.GPUW
	}
}
