package home

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/store"
)

// home_minute y home_hour: por entidad seguida y período, promedio (v), mínimo (lo) y
// máximo (hi) del valor; n en la hora es cuántos minutos tuvo dato.
var migrations = []string{
	`CREATE TABLE home_minute (entity TEXT NOT NULL, ts INTEGER NOT NULL, v REAL NOT NULL,
		lo REAL NOT NULL, hi REAL NOT NULL, PRIMARY KEY(entity, ts)) WITHOUT ROWID;
	CREATE TABLE home_hour (entity TEXT NOT NULL, ts INTEGER NOT NULL, n INTEGER NOT NULL, v REAL NOT NULL,
		lo REAL NOT NULL, hi REAL NOT NULL, PRIMARY KEY(entity, ts)) WITHOUT ROWID;
	CREATE INDEX home_minute_ts ON home_minute(ts);
	CREATE INDEX home_hour_ts ON home_hour(ts);`,
}

// recorder junta los valores del minuto en curso de cada entidad seguida.
type recorder struct {
	mu  sync.Mutex
	acc map[string]*minuteAcc
}

type minuteAcc struct {
	n           int
	sum, lo, hi float64
}

func newRecorder() *recorder { return &recorder{acc: map[string]*minuteAcc{}} }

func (r *recorder) add(id string, v float64, _ time.Time) {
	r.mu.Lock()
	a := r.acc[id]
	if a == nil {
		a = &minuteAcc{lo: v, hi: v}
		r.acc[id] = a
	}
	a.n++
	a.sum += v
	a.lo, a.hi = math.Min(a.lo, v), math.Max(a.hi, v)
	r.mu.Unlock()
}

func (r *recorder) take() map[string]*minuteAcc {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.acc
	r.acc = map[string]*minuteAcc{}
	return out
}

// historyLoop guarda un minuto al terminar cada minuto y limpia una vez por hora.
func (m *Module) historyLoop(ctx context.Context) {
	if m.env.DB == nil {
		return
	}
	m.cleanup(ctx)
	lastClean := m.now()
	for {
		next := m.now().Truncate(time.Minute).Add(time.Minute)
		t := time.NewTimer(time.Until(next) + 200*time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		m.flushMinute(ctx, next.Add(-time.Minute))
		if m.now().Sub(lastClean) >= time.Hour {
			m.cleanup(ctx)
			lastClean = m.now()
		}
	}
}

// flushMinute guarda el minuto que empieza en start para cada entidad seguida: lo que llegó
// durante el minuto más el valor que tiene ahora (un sensor quieto también tiene dato).
func (m *Module) flushMinute(ctx context.Context, start time.Time) {
	cfg := m.config()
	acc := m.hist.take()
	type row struct {
		id        string
		v, lo, hi float64
	}
	var cands []string
	vals := map[string]float64{}
	m.mu.RLock()
	for id, s := range m.states {
		if domainOf(id) != "sensor" || !cfg.tracks(id, attrStr(s.A, "device_class")) {
			continue
		}
		if cfg.hidden(id, "sensor") || m.regHiddenLocked(id) {
			continue
		}
		v, ok := parseNum(s.S)
		if !ok && acc[id] == nil {
			continue
		}
		cands = append(cands, id)
		if ok {
			vals[id] = v
		}
	}
	connected := m.st.State == "connected"
	m.mu.RUnlock()
	// Tope: las primeras maxTracked por nombre (estable de un minuto al otro).
	sort.Strings(cands)
	if len(cands) > maxTracked {
		cands = cands[:maxTracked]
	}
	tracked := make(map[string]bool, len(cands))
	var rows []row
	for _, id := range cands {
		tracked[id] = true
		a := acc[id]
		if a == nil {
			a = &minuteAcc{}
		}
		if v, ok := vals[id]; ok && connected {
			if a.n == 0 {
				a.lo, a.hi = v, v
			}
			a.n++
			a.sum += v
			a.lo, a.hi = math.Min(a.lo, v), math.Max(a.hi, v)
		}
		if a.n > 0 {
			rows = append(rows, row{id, a.sum / float64(a.n), a.lo, a.hi})
		}
	}
	m.mu.Lock()
	m.tracked = tracked
	m.mu.Unlock()
	if len(rows) == 0 {
		return
	}
	ts := start.Unix() / 60 * 60
	hour := ts / 3600 * 3600
	tx, err := m.env.DB.BeginTx(ctx, nil)
	if err != nil {
		m.log("warn", "no se pudo guardar el minuto", "err", err)
		return
	}
	defer tx.Rollback()
	for _, r := range rows {
		if _, err = tx.Exec(`INSERT INTO home_minute(entity, ts, v, lo, hi) VALUES(?,?,?,?,?)
			ON CONFLICT(entity, ts) DO UPDATE SET v=excluded.v, lo=excluded.lo, hi=excluded.hi`,
			r.id, ts, r.v, r.lo, r.hi); err != nil {
			break
		}
	}
	if err == nil {
		_, err = tx.Exec(`INSERT OR REPLACE INTO home_hour(entity, ts, n, v, lo, hi)
			SELECT entity, ts/3600*3600, COUNT(*), AVG(v), MIN(lo), MAX(hi) FROM home_minute
			WHERE ts >= ? AND ts < ? GROUP BY entity, ts/3600*3600`, hour, hour+3600)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		m.log("warn", "no se pudo guardar el minuto", "err", err)
	}
}

// cleanup borra los minutos más viejos que home.minute_days.
func (m *Module) cleanup(ctx context.Context) {
	cut := m.now().Add(-time.Duration(m.config().minuteDays) * 24 * time.Hour).Unix()
	if _, err := m.env.DB.ExecContext(ctx, `DELETE FROM home_minute WHERE ts < ?`, cut); err != nil {
		m.log("warn", "no se pudieron borrar minutos viejos", "err", err)
	}
}

// prune libera espacio para el presupuesto: primero minutos, después horas, lo más viejo.
func (m *Module) prune(ctx context.Context, bytes int64) error {
	n, err := store.PruneOldest(ctx, m.env.DB, "home_minute", "entity, ts", bytes)
	if err != nil || n > 0 {
		return err
	}
	_, err = store.PruneOldest(ctx, m.env.DB, "home_hour", "entity, ts", bytes)
	return err
}

// ---------- consultas ----------

// Point es un punto de la historia: t en ms; v promedio, lo y hi mínimo y máximo del período.
type Point struct {
	T  int64   `json:"t"`
	V  float64 `json:"v"`
	Lo float64 `json:"lo"`
	Hi float64 `json:"hi"`
}

// StateSpan es un tramo de un estado no numérico (prendido desde t hasta el siguiente).
type StateSpan struct {
	T int64  `json:"t"`
	S string `json:"s"`
}

// History es la historia de /api/home/entity/{id}.
type History struct {
	Range   string      `json:"range"`  // 24h | 7d
	Source  string      `json:"source"` // sentinel | ha
	Step    int64       `json:"step"`   // segundos por punto
	Numeric bool        `json:"numeric"`
	Points  []Point     `json:"points"`
	States  []StateSpan `json:"states"`
	Error   string      `json:"error,omitempty"`
}

func rangeSpan(r string) (time.Duration, int64, bool) {
	switch r {
	case "24h":
		return 24 * time.Hour, 300, true
	case "7d":
		return 7 * 24 * time.Hour, 3600, true
	}
	return 0, 0, false
}

// ownHistory lee la historia propia; ok si cubre casi todo el rango pedido.
func (m *Module) ownHistory(ctx context.Context, id, rng string) ([]Point, bool, error) {
	span, step, _ := rangeSpan(rng)
	now := m.now()
	since := now.Add(-span).Unix()
	q := `SELECT ts/?*? b, AVG(v), MIN(lo), MAX(hi), MIN(ts) FROM home_minute WHERE entity=? AND ts>=? GROUP BY b ORDER BY b`
	if rng == "7d" {
		q = `SELECT ts/?*? b, AVG(v), MIN(lo), MAX(hi), MIN(ts) FROM home_hour WHERE entity=? AND ts>=? GROUP BY b ORDER BY b`
	}
	rows, err := m.env.DB.QueryContext(ctx, q, step, step, id, since)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	pts := []Point{}
	var first int64
	for rows.Next() {
		var p Point
		var b, mn int64
		if err := rows.Scan(&b, &p.V, &p.Lo, &p.Hi, &mn); err != nil {
			return nil, false, err
		}
		if first == 0 {
			first = mn
		}
		p.T = b * 1000
		pts = append(pts, p)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	covers := len(pts) >= 2 && first <= since+step*2
	return pts, covers, nil
}

// haSample es un valor de la historia de HA: t en segundos, s el estado.
type haSample struct {
	t float64
	s string
}

func isoSec(s string) float64 {
	if s == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return float64(t.UnixNano()) / 1e9
}

// haHistory le pide la historia a HA (history/history_during_period, sin atributos).
func (m *Module) haHistory(ctx context.Context, id string, from, to time.Time) ([]haSample, error) {
	m.mu.RLock()
	c := m.c
	m.mu.RUnlock()
	if c == nil {
		return nil, errors.New("no hay conexión con Home Assistant")
	}
	raw, err := c.call(ctx, map[string]any{
		"type": "history/history_during_period", "entity_ids": []string{id},
		"start_time": from.UTC().Format(time.RFC3339), "end_time": to.UTC().Format(time.RFC3339),
		"minimal_response": true, "no_attributes": true, "significant_changes_only": false,
	})
	if err != nil {
		if c.err() == nil {
			ms := missingFrom("history/history_during_period", err)
			if ms.Reason != "error" {
				m.setStatus(func(s *Status) {
					s.Missing = mergeMissing(nil, append(s.Missing, ms))
					s.Caps = capsFrom(s.Missing)
				})
			}
		}
		return nil, err
	}
	var res map[string][]struct {
		S  string  `json:"s"`
		LU float64 `json:"lu"`
		LC float64 `json:"lc"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("historia de HA: %w", err)
	}
	out := make([]haSample, 0, len(res[id]))
	for _, x := range res[id] {
		t := x.LU
		if t == 0 {
			t = x.LC
		}
		out = append(out, haSample{t, x.S})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].t < out[j].t })
	return out, nil
}

// resample pasa cambios de estado (el valor vale hasta el cambio siguiente) a puntos cada
// step segundos con el promedio ponderado por tiempo, el mínimo y el máximo. Donde no hubo
// número (unavailable) queda hueco.
func resample(samples []haSample, from, to, step int64) []Point {
	pts := []Point{}
	if step <= 0 || to <= from {
		return pts
	}
	i := 0
	var cur *float64
	// valor vigente al empezar
	for i < len(samples) && samples[i].t <= float64(from) {
		cur = numPtr(samples[i].s)
		i++
	}
	for b := from / step * step; b < to; b += step {
		bs, be := float64(max(b, from)), float64(min(b+step, to))
		t := bs
		var wsum, dur float64
		lo, hi := math.Inf(1), math.Inf(-1)
		take := func(until float64) {
			if cur != nil && until > t {
				wsum += *cur * (until - t)
				dur += until - t
				lo, hi = math.Min(lo, *cur), math.Max(hi, *cur)
			}
		}
		for i < len(samples) && samples[i].t < be {
			take(samples[i].t)
			t = math.Max(t, samples[i].t)
			cur = numPtr(samples[i].s)
			if cur != nil {
				lo, hi = math.Min(lo, *cur), math.Max(hi, *cur)
			}
			i++
		}
		take(be)
		if dur > 0 {
			pts = append(pts, Point{T: b * 1000, V: wsum / dur, Lo: lo, Hi: hi})
		}
	}
	return pts
}

func numPtr(s string) *float64 {
	if v, ok := parseNum(s); ok {
		return &v
	}
	return nil
}

// spans pasa la historia de HA a tramos de estado (los repetidos se juntan). Como mucho 500.
func spans(samples []haSample, from int64) []StateSpan {
	out := []StateSpan{}
	for _, x := range samples {
		t := int64(math.Max(x.t, float64(from)) * 1000)
		if len(out) > 0 && out[len(out)-1].S == x.s {
			continue
		}
		out = append(out, StateSpan{T: t, S: x.s})
	}
	if len(out) > 500 {
		out = out[len(out)-500:]
	}
	return out
}

// History arma la historia de una entidad: la propia si es seguida y cubre el rango; si no,
// la de HA.
func (m *Module) History(ctx context.Context, e Entity, rng string) History {
	span, step, _ := rangeSpan(rng)
	h := History{Range: rng, Step: step, Points: []Point{}, States: []StateSpan{}}
	h.Numeric = e.Num != nil || e.StateClass != "" || e.Unit != ""
	if e.Tracked && m.env.DB != nil {
		pts, covers, err := m.ownHistory(ctx, e.ID, rng)
		if err == nil && covers {
			h.Source, h.Points, h.Numeric = "sentinel", pts, true
			return h
		}
		if err == nil && len(pts) > 0 {
			h.Source, h.Points = "sentinel", pts // por si HA no contesta
		}
	}
	now := m.now()
	from := now.Add(-span)
	samples, err := m.haHistory(ctx, e.ID, from, now)
	if err != nil {
		if h.Source == "" {
			h.Error = haHistoryErr(err)
		}
		return h
	}
	h.Source = "ha"
	numeric := 0
	for _, s := range samples {
		if _, ok := parseNum(s.s); ok {
			numeric++
		}
	}
	if h.Numeric || numeric > 0 && numeric*2 >= len(samples) {
		h.Numeric = true
		h.Points = resample(samples, from.Unix(), now.Unix(), step)
	} else {
		h.Points = []Point{}
	}
	h.States = spans(samples, from.Unix())
	return h
}

func haHistoryErr(err error) string {
	if isUnauthorized(err) {
		return "El usuario de HA no tiene permiso para pedir la historia."
	}
	return "No se pudo pedir la historia a Home Assistant: " + err.Error()
}
