package power

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

// power_minute y power_hour: por enchufe (device) y período; w, cpu_w y gpu_w son promedios
// de las muestras con el equipo prendido, wh la energía del período.
var migrations = []string{
	`CREATE TABLE power_minute (device TEXT NOT NULL, ts INTEGER NOT NULL, n INTEGER NOT NULL,
		w REAL, cpu_w REAL, gpu_w REAL, wh REAL NOT NULL, PRIMARY KEY(device, ts)) WITHOUT ROWID;
	CREATE TABLE power_hour (device TEXT NOT NULL, ts INTEGER NOT NULL, n INTEGER NOT NULL,
		w REAL, cpu_w REAL, gpu_w REAL, wh REAL NOT NULL, PRIMARY KEY(device, ts)) WITHOUT ROWID;
	CREATE INDEX power_minute_ts ON power_minute(ts);`,
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

// acc acumula las lecturas del minuto en curso de un enchufe.
type acc struct {
	ts              int64
	n, nCPU, nGPU   int
	w, cpu, gpu, wh float64
}

func (a *acc) add(ts int64, w float64, cpu, gpu *float64, dt float64) (done acc, ok bool) {
	minute := ts / 60 * 60
	if a.n > 0 && a.ts != minute {
		done, ok = *a, true
		*a = acc{}
	}
	a.ts = minute
	a.n++
	a.w += w
	a.wh += w * dt / 3600
	if cpu != nil {
		a.cpu += *cpu
		a.nCPU++
	}
	if gpu != nil {
		a.gpu += *gpu
		a.nGPU++
	}
	return
}

func avg(sum float64, n int) any {
	if n == 0 {
		return nil
	}
	return sum / float64(n)
}

const hourFromMinute = `INSERT OR REPLACE INTO power_hour
	SELECT device, ts/3600*3600, SUM(n), SUM(w*n)/SUM(n),
		SUM(cpu_w*n)/SUM(CASE WHEN cpu_w IS NULL THEN 0 ELSE n END),
		SUM(gpu_w*n)/SUM(CASE WHEN gpu_w IS NULL THEN 0 ELSE n END), SUM(wh)
	FROM power_minute WHERE device=? AND ts>=? AND ts<? GROUP BY 1, 2`

// flush guarda un minuto (sumándolo si ya había algo en ese minuto) y rehace su hora.
func (m *Module) flush(device string, a acc) {
	hour := a.ts / 3600 * 3600
	tx, err := m.env.DB.Begin()
	if err == nil {
		_, err = tx.Exec(`INSERT INTO power_minute(device, ts, n, w, cpu_w, gpu_w, wh) VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(device, ts) DO UPDATE SET
				w=(w*n+excluded.w*excluded.n)/(n+excluded.n),
				cpu_w=COALESCE(excluded.cpu_w, cpu_w), gpu_w=COALESCE(excluded.gpu_w, gpu_w),
				wh=wh+excluded.wh, n=n+excluded.n`,
			device, a.ts, a.n, a.w/float64(a.n), avg(a.cpu, a.nCPU), avg(a.gpu, a.nGPU), a.wh)
		if err == nil {
			_, err = tx.Exec(hourFromMinute, device, hour, hour+3600)
		}
		if err == nil {
			err = tx.Commit()
		} else {
			tx.Rollback()
		}
	}
	if err != nil {
		m.env.Log.Log("warn", "power", "no se pudo guardar el minuto", "plug", device, "err", err)
	}
}

func (m *Module) flushAll() {
	m.mu.Lock()
	todo := map[string]acc{}
	for id, ps := range m.state {
		if ps.acc.n > 0 {
			todo[id] = ps.acc
			ps.acc = acc{}
		}
	}
	m.mu.Unlock()
	for id, a := range todo {
		m.flush(id, a)
	}
}

func (m *Module) cleanup(ctx context.Context) {
	days := store.Int(m.env.Settings, "power.minute_days", 30)
	cut := m.now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	if _, err := m.env.DB.ExecContext(ctx, `DELETE FROM power_minute WHERE ts < ?`, cut); err != nil {
		m.env.Log.Log("warn", "power", "no se pudieron borrar minutos viejos", "err", err)
	}
}

// prune libera espacio para el presupuesto: primero minutos, después horas, lo más viejo.
func (m *Module) prune(ctx context.Context, bytes int64) error {
	n, err := store.PruneOldest(ctx, m.env.DB, "power_minute", "device, ts", bytes)
	if err != nil || n > 0 {
		return err
	}
	_, err = store.PruneOldest(ctx, m.env.DB, "power_hour", "device, ts", bytes)
	return err
}

// ---------- consultas ----------

// Point es un punto de /api/power/history: T para series por tiempo, L para días (YYYY-MM-DD)
// y meses (YYYY-MM). Cost es null si todavía no hay precio (billing sin facturas).
type Point struct {
	T    int64    `json:"t,omitempty"`
	L    string   `json:"l,omitempty"`
	W    float64  `json:"w"`
	WMax *float64 `json:"w_max,omitempty"` // solo con view=power: la hora más alta del bucket
	CPUW *float64 `json:"cpu_w"`
	GPUW *float64 `json:"gpu_w"`
	KWh  float64  `json:"kwh"`
	Cost *float64 `json:"cost"`
}

func price(t time.Time) (float64, bool) {
	if f := core.Hooks.PriceKWh; f != nil {
		return f(t)
	}
	return 0, false
}

func cost(kwh float64, t time.Time) *float64 {
	if p, ok := price(t); ok {
		c := kwh * p
		return &c
	}
	return nil
}

// bucketQuery suma por bucket los promedios de cada enchufe (device vacío = todos).
func bucketQuery(table, bucket, device string) string {
	where := "ts >= ?"
	if device != "" {
		where += " AND device = ?"
	}
	q := fmt.Sprintf(`SELECT b, SUM(w), SUM(cpu_w), SUM(gpu_w), SUM(wh) FROM (
		SELECT device, %s AS b, SUM(w*n)/SUM(n) w,
			SUM(cpu_w*n)/SUM(CASE WHEN cpu_w IS NULL THEN 0 ELSE n END) cpu_w,
			SUM(gpu_w*n)/SUM(CASE WHEN gpu_w IS NULL THEN 0 ELSE n END) gpu_w, SUM(wh) wh
		FROM %s WHERE %s GROUP BY device, b) GROUP BY b ORDER BY b`, bucket, table, where)
	return q
}

type row struct {
	b        int64
	w        float64
	cpu, gpu *float64
	wh       float64
}

func (m *Module) buckets(ctx context.Context, table, bucket, device string, since int64) ([]row, error) {
	q := bucketQuery(table, bucket, device)
	args := []any{since}
	if device != "" {
		args = append(args, device)
	}
	rs, err := m.env.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []row
	for rs.Next() {
		var r row
		var w sql.NullFloat64
		if err := rs.Scan(&r.b, &w, &r.cpu, &r.gpu, &r.wh); err != nil {
			return nil, err
		}
		r.w = w.Float64
		out = append(out, r)
	}
	return out, rs.Err()
}

func r1p(f *float64) *float64 {
	if f == nil {
		return nil
	}
	v := round1(*f)
	return &v
}

// dayOffset: los días se agrupan con el desfase horario actual (Argentina no tiene horario de verano).
func dayOffset() int64 {
	_, off := time.Now().Zone()
	return int64(off)
}

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func (m *Module) history(ctx context.Context, device, rng string) ([]Point, error) {
	now := m.now()
	byTime := func(table string, since, step int64) ([]Point, error) {
		rows, err := m.buckets(ctx, table, fmt.Sprintf("ts/%d*%d", step, step), device, since)
		pts := make([]Point, len(rows))
		for i, r := range rows {
			kwh := r.wh / 1000
			pts[i] = Point{T: r.b, W: round1(r.w), CPUW: r1p(r.cpu), GPUW: r1p(r.gpu), KWh: kwh, Cost: cost(kwh, time.Unix(r.b, 0))}
		}
		return pts, err
	}
	switch rng {
	case "15m":
		// Para arrancar el gráfico en vivo con lo que ya pasó: un punto por minuto guardado (el
		// minuto en curso todavía no está en la base; lo trae el stream).
		return byTime("power_minute", now.Unix()-15*60, 60)
	case "", "24h":
		return byTime("power_minute", now.Unix()-86400, 600)
	case "7d":
		return byTime("power_hour", now.Unix()-7*86400, 3600)
	case "30d":
		return m.days(ctx, device, startOfDay(now.AddDate(0, 0, -29)).Unix())
	case "12m":
		days, err := m.days(ctx, device, time.Date(now.Year(), now.Month()-11, 1, 0, 0, 0, 0, now.Location()).Unix())
		return byMonth(days), err
	}
	return nil, fmt.Errorf("rango inválido (15m, 24h, 7d, 30d, 12m)")
}

// powerHistory es /api/power/history con view=power: la potencia por tiempo (t) también en
// 30d (cada 2 h) y 12m (por día local), para el gráfico de líneas. Sale de power_hour, así que
// no necesita otra tabla: cada bucket promedia sus horas medidas y w_max es la hora más alta.
// En 15m, 24h y 7d es lo mismo que sin view (ya es potencia por tiempo).
func (m *Module) powerHistory(ctx context.Context, device, rng string) ([]Point, error) {
	now := m.now()
	switch rng {
	case "30d":
		return m.powerSeries(ctx, device, startOfDay(now.AddDate(0, 0, -29)).Unix(), 7200, dayOffset())
	case "12m":
		return m.powerSeries(ctx, device, time.Date(now.Year(), now.Month()-11, 1, 0, 0, 0, 0, now.Location()).Unix(), 86400, dayOffset())
	}
	return m.history(ctx, device, rng)
}

// powerSeries agrupa las horas (la suma de los enchufes en cada hora) en buckets de step
// segundos alineados a la hora local (off = desfase horario). w, cpu_w y gpu_w son el promedio
// de las horas medidas del bucket (cpu_w y gpu_w, de las que los tienen); w_max, la hora más
// alta; kwh, la suma. T es el comienzo del bucket.
func (m *Module) powerSeries(ctx context.Context, device string, since, step, off int64) ([]Point, error) {
	hours, err := m.buckets(ctx, "power_hour", "ts", device, since)
	if err != nil {
		return nil, err
	}
	type sums struct {
		w, max, cpu, gpu, wh float64
		n, ncpu, ngpu        int
	}
	var out []Point
	var acc []sums
	for _, h := range hours {
		b := (h.b+off)/step*step - off
		if len(out) == 0 || out[len(out)-1].T != b {
			out = append(out, Point{T: b})
			acc = append(acc, sums{})
		}
		a := &acc[len(acc)-1]
		a.w, a.n, a.wh = a.w+h.w, a.n+1, a.wh+h.wh
		a.max = max(a.max, h.w)
		if h.cpu != nil {
			a.cpu, a.ncpu = a.cpu+*h.cpu, a.ncpu+1
		}
		if h.gpu != nil {
			a.gpu, a.ngpu = a.gpu+*h.gpu, a.ngpu+1
		}
	}
	for i, a := range acc {
		p := &out[i]
		p.W, p.WMax = round1(a.w/float64(a.n)), ptr(round1(a.max))
		if a.ncpu > 0 {
			p.CPUW = ptr(round1(a.cpu / float64(a.ncpu)))
		}
		if a.ngpu > 0 {
			p.GPUW = ptr(round1(a.gpu / float64(a.ngpu)))
		}
		p.KWh = a.wh / 1000
		// El precio del medio del bucket (el mediodía en 12m), como los días de 30d.
		p.Cost = cost(p.KWh, time.Unix(p.T+step/2, 0))
	}
	return out, nil
}

// days devuelve energía y costo por día local, con el precio de cada día.
func (m *Module) days(ctx context.Context, device string, since int64) ([]Point, error) {
	off := dayOffset()
	rows, err := m.buckets(ctx, "power_hour", fmt.Sprintf("(ts+%d)/86400", off), device, since)
	pts := make([]Point, len(rows))
	for i, r := range rows {
		day := time.Unix(r.b*86400, 0).UTC()
		noon := time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, time.Local)
		kwh := r.wh / 1000
		pts[i] = Point{L: day.Format("2006-01-02"), W: round1(r.w), CPUW: r1p(r.cpu), GPUW: r1p(r.gpu), KWh: kwh, Cost: cost(kwh, noon)}
	}
	return pts, err
}

// byMonth suma los días por mes; el costo queda null si falta en algún día. La potencia (w,
// cpu_w, gpu_w) es el promedio de los días medidos del mes; cpu_w y gpu_w, de los días que
// los tienen (null si ninguno).
func byMonth(days []Point) []Point {
	var out []Point
	type sums struct {
		w, cpu, gpu    float64
		nw, ncpu, ngpu int
	}
	var acc []sums
	for _, d := range days {
		mo := d.L[:7]
		if len(out) == 0 || out[len(out)-1].L != mo {
			out = append(out, Point{L: mo, Cost: ptr(0)})
			acc = append(acc, sums{})
		}
		p, a := &out[len(out)-1], &acc[len(acc)-1]
		p.KWh += d.KWh
		if p.Cost != nil && d.Cost != nil {
			*p.Cost += *d.Cost
		} else {
			p.Cost = nil
		}
		a.w, a.nw = a.w+d.W, a.nw+1
		if d.CPUW != nil {
			a.cpu, a.ncpu = a.cpu+*d.CPUW, a.ncpu+1
		}
		if d.GPUW != nil {
			a.gpu, a.ngpu = a.gpu+*d.GPUW, a.ngpu+1
		}
	}
	for i, a := range acc {
		if a.nw > 0 {
			out[i].W = round1(a.w / float64(a.nw))
		}
		if a.ncpu > 0 {
			out[i].CPUW = ptr(round1(a.cpu / float64(a.ncpu)))
		}
		if a.ngpu > 0 {
			out[i].GPUW = ptr(round1(a.gpu / float64(a.ngpu)))
		}
	}
	return out
}

// Amount es energía y costo de un período.
type Amount struct {
	KWh  float64  `json:"kwh"`
	Cost *float64 `json:"cost"`
}

// add suma energía y costo; un costo desconocido deja el total en null.
func (a *Amount) add(kwh float64, c *float64) {
	a.KWh += kwh
	if c == nil {
		a.Cost = nil
	} else if a.Cost != nil {
		*a.Cost += *c
	}
}

type DeviceAmount struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Amount
}

type Period struct {
	Total   Amount         `json:"total"`
	Devices []DeviceAmount `json:"devices"`
}

// Summary es /api/power/summary.
type Summary struct {
	Today        Period  `json:"today"`
	Month        Period  `json:"month"`
	Forecast     Amount  `json:"forecast"`      // el mes entero al ritmo de los días medidos
	DaysMeasured float64 `json:"days_measured"` // desde el primer dato del mes
}

func (m *Module) summary(ctx context.Context) (Summary, error) {
	now := m.now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	today := now.Format("2006-01-02")
	m.mu.Lock()
	plugs := append([]Plug{}, m.plugs...)
	m.mu.Unlock()
	if len(plugs) == 0 {
		plugs = m.loadPlugs()
	}
	s := Summary{Today: Period{Devices: []DeviceAmount{}}, Month: Period{Devices: []DeviceAmount{}}}
	s.Today.Total.Cost, s.Month.Total.Cost = ptr(0), ptr(0)
	for _, p := range plugs {
		days, err := m.days(ctx, p.ID, monthStart.Unix())
		if err != nil {
			return s, err
		}
		td, mo := DeviceAmount{ID: p.ID, Name: p.Name}, DeviceAmount{ID: p.ID, Name: p.Name}
		td.Cost, mo.Cost = ptr(0), ptr(0)
		for _, d := range days {
			mo.add(d.KWh, d.Cost)
			if d.L == today {
				td.add(d.KWh, d.Cost)
			}
		}
		if len(days) == 0 {
			if _, ok := price(now); !ok {
				td.Cost, mo.Cost = nil, nil
			}
		}
		s.Today.Devices = append(s.Today.Devices, td)
		s.Month.Devices = append(s.Month.Devices, mo)
		s.Today.Total.add(td.KWh, td.Cost)
		s.Month.Total.add(mo.KWh, mo.Cost)
	}
	if _, ok := price(now); !ok {
		s.Today.Total.Cost, s.Month.Total.Cost = nil, nil
	}
	var first sql.NullInt64
	m.env.DB.QueryRowContext(ctx, `SELECT MIN(ts) FROM power_hour WHERE ts >= ?`, monthStart.Unix()).Scan(&first)
	if first.Valid {
		s.DaysMeasured = float64(now.Unix()-first.Int64) / 86400
	}
	if s.DaysMeasured > 0 {
		left := float64(monthStart.AddDate(0, 1, 0).Unix()-now.Unix()) / 86400
		f := 1 + left/s.DaysMeasured
		s.Forecast.KWh = s.Month.Total.KWh * f
		if c := s.Month.Total.Cost; c != nil {
			s.Forecast.Cost = ptr(*c * f)
		}
	} else if s.Month.Total.Cost != nil {
		s.Forecast.Cost = ptr(0)
	}
	return s, nil
}

// energyKWh (core.Hooks.EnergyKWh): kWh por enchufe entre from y to. Las horas completas salen
// de power_hour; los bordes, de power_minute (si todavía están).
func (m *Module) energyKWh(from, to time.Time) map[string]float64 {
	out := map[string]float64{}
	f, t := from.Unix(), to.Unix()
	if t <= f {
		return out
	}
	h0 := (f + 3599) / 3600 * 3600 // primera hora completa
	h1 := t / 3600 * 3600          // fin de la última hora completa
	add := func(q string, args ...any) {
		rows, err := m.env.DB.Query(q, args...)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var d string
			var wh float64
			if rows.Scan(&d, &wh) == nil {
				out[d] += wh / 1000
			}
		}
	}
	if h0 < h1 {
		add(`SELECT device, SUM(wh) FROM power_hour WHERE ts >= ? AND ts < ? GROUP BY device`, h0, h1)
		add(`SELECT device, SUM(wh) FROM power_minute WHERE (ts >= ? AND ts < ?) OR (ts >= ? AND ts < ?) GROUP BY device`, f, h0, h1, t)
	} else {
		add(`SELECT device, SUM(wh) FROM power_minute WHERE ts >= ? AND ts < ? GROUP BY device`, f, t)
	}
	return out
}

// hostPower (core.Hooks.HostPower): potencia promedio de los enchufes de un equipo por bucket.
// Cada enchufe se promedia por separado y después se suman (un equipo con dos enchufes).
func (m *Module) hostPower(ctx context.Context, host string, since, step int64) (map[int64]core.PowerAvg, error) {
	var ids []any
	for _, p := range m.loadPlugs() {
		if p.HostID == host {
			ids = append(ids, p.ID)
		}
	}
	if len(ids) == 0 || step <= 0 {
		return nil, nil
	}
	table := "power_hour"
	if step < 3600 {
		table = "power_minute"
	}
	q := fmt.Sprintf(`SELECT b, SUM(w), SUM(cpu_w), SUM(gpu_w) FROM (
		SELECT device, ts/%[1]d*%[1]d AS b, SUM(w*n)/SUM(n) w,
			SUM(cpu_w*n)/SUM(CASE WHEN cpu_w IS NULL THEN 0 ELSE n END) cpu_w,
			SUM(gpu_w*n)/SUM(CASE WHEN gpu_w IS NULL THEN 0 ELSE n END) gpu_w
		FROM %[2]s WHERE ts >= ? AND device IN (?%[3]s) GROUP BY device, b) GROUP BY b`,
		step, table, strings.Repeat(",?", len(ids)-1))
	rs, err := m.env.DB.QueryContext(ctx, q, append([]any{since}, ids...)...)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := map[int64]core.PowerAvg{}
	for rs.Next() {
		var b int64
		var w sql.NullFloat64
		var a core.PowerAvg
		if err := rs.Scan(&b, &w, &a.CPUW, &a.GPUW); err != nil {
			return nil, err
		}
		a.W = round1(w.Float64)
		a.CPUW, a.GPUW = r1p(a.CPUW), r1p(a.GPUW)
		out[b] = a
	}
	return out, rs.Err()
}
