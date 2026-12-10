package logs

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Rango y filtro de una consulta. Los tiempos van en milisegundos.
type request struct {
	q        *Query
	from, to int64
	before   int64 // cursor: id de la última línea de la página anterior (0 = desde el final)
	limit    int
	tzOff    int64 // ms al este de UTC, para alinear los intervalos de un día con la medianoche local
}

const (
	maxLimit    = 1000
	facetScan   = 50_000 // líneas con texto (y filtros de equipo, fuente o unidad) que se miran para facetas e histograma
	unitFacetMx = 100
)

// meta arma el WHERE de los filtros de equipo, fuente, unidad y (si withLevel) nivel para
// columnas con prefijo p ("l." o "").
func (q *Query) meta(p string, withLevel bool) (string, []any) {
	var conds []string
	var args []any
	in := func(col string, vals []string, not bool) {
		if len(vals) == 0 {
			return
		}
		ph := strings.TrimSuffix(strings.Repeat("?,", len(vals)), ",")
		op := " IN ("
		if not {
			op = " NOT IN ("
		}
		conds = append(conds, p+col+op+ph+")")
		for _, v := range vals {
			args = append(args, v)
		}
	}
	in("host", q.Hosts.In, false)
	in("host", q.Hosts.Out, true)
	in("source", q.Sources.In, false)
	in("source", q.Sources.Out, true)
	unit := func(vals []string) string {
		var or []string
		for _, v := range vals {
			if strings.ContainsAny(v, "*?[") {
				or = append(or, p+"unit GLOB ?")
				args = append(args, v)
			} else if !strings.Contains(v, ".") {
				or = append(or, p+"unit IN (?, ?)")
				args = append(args, v, v+".service")
			} else {
				or = append(or, p+"unit = ?")
				args = append(args, v)
			}
		}
		return "(" + strings.Join(or, " OR ") + ")"
	}
	if len(q.Units.In) > 0 {
		conds = append(conds, unit(q.Units.In))
	}
	if len(q.Units.Out) > 0 {
		conds = append(conds, "NOT "+unit(q.Units.Out))
	}
	if withLevel && q.levelFilter() {
		conds = append(conds, p+"level IN ("+q.levelList()+")")
	}
	return strings.Join(conds, " AND "), args
}

func (q *Query) levelFilter() bool { return q.Levels != 0 && q.Levels != allLevels }

func (q *Query) levelList() string {
	var lv []string
	for i := range levelNames {
		if q.levelOK(i) {
			lv = append(lv, string(rune('0'+i)))
		}
	}
	return strings.Join(lv, ",")
}

// needJoin: hay filtros que el índice de texto no sabe (equipo, fuente, unidad). El nivel
// está en el id.
func (q *Query) needJoin() bool { return !q.Hosts.empty() || !q.Sources.empty() || !q.Units.empty() }

// lineSource arma FROM + WHERE sobre las líneas (con el índice de texto si hace falta) para
// ids en [lo, hi). El orden natural es por id (hora) descendente con "ORDER BY <ord> DESC".
func (q *Query) lineSource(lo, hi int64) (from, where, ord string, args []any) {
	pos, neg := q.ftsMatch()
	var conds []string
	withLevel := true
	if pos != "" {
		from = `logs_fts f CROSS JOIN logs_lines l ON l.id = f.rowid`
		conds = append(conds, `f.logs_fts MATCH ?`, `f.rowid >= ?`, `f.rowid < ?`)
		args = append(args, pos, lo, hi)
		if q.levelFilter() { // sobre el id del índice, antes de leer la línea
			conds = append(conds, `((f.rowid >> 7) & 7) IN (`+q.levelList()+`)`)
			withLevel = false
		}
		ord = "f.rowid"
	} else {
		from = `logs_lines l`
		conds = append(conds, `l.id >= ?`, `l.id < ?`)
		args = append(args, lo, hi)
		ord = "l.id"
	}
	if neg != "" {
		conds = append(conds, `l.id NOT IN (SELECT rowid FROM logs_fts WHERE logs_fts MATCH ? AND rowid >= ? AND rowid < ?)`)
		args = append(args, neg, lo, hi)
	}
	if mw, ma := q.meta("l.", withLevel); mw != "" {
		conds = append(conds, mw)
		args = append(args, ma...)
	}
	return from, strings.Join(conds, " AND "), ord, args
}

// ftsIDs recorre los ids del índice de texto que coinciden en [lo, hi), con el filtro de
// nivel, sin leer las líneas.
func (m *Module) ftsIDs(ctx context.Context, match string, q *Query, lo, hi int64, fn func(id int64)) error {
	sqlq := `SELECT rowid FROM logs_fts WHERE logs_fts MATCH ? AND rowid >= ? AND rowid < ?`
	if q.levelFilter() {
		sqlq += ` AND ((rowid >> 7) & 7) IN (` + q.levelList() + `)`
	}
	rows, err := m.env.DB.QueryContext(ctx, sqlq, match, lo, hi)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		fn(id)
	}
	return rows.Err()
}

// SearchResult es la respuesta de /api/logs/search.
type SearchResult struct {
	Lines  []Line `json:"lines"`            // de la más nueva a la más vieja
	Next   *int64 `json:"next"`             // cursor para la página siguiente (before); null si no hay más
	Total  int64  `json:"total"`            // ver total()
	Approx bool   `json:"approx,omitempty"` // el total es una estimación
	TookMs int64  `json:"took_ms"`
}

func (m *Module) search(ctx context.Context, r request) (*SearchResult, error) {
	start := time.Now()
	hi := (r.to + 1) << idShift
	if r.before > 0 {
		hi = min(hi, r.before)
	}
	from, where, ord, args := r.q.lineSource(r.from<<idShift, hi)
	rows, err := m.env.DB.QueryContext(ctx, `SELECT l.id, l.ts, l.last_ts, l.host, l.source, l.unit, l.level, l.msg, l.fields, l.repeat
		FROM `+from+` WHERE `+where+` ORDER BY `+ord+` DESC LIMIT ?`, append(args, r.limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	res := &SearchResult{Lines: []Line{}}
	for rows.Next() {
		var l Line
		var fields sql.NullString
		if err := rows.Scan(&l.ID, &l.TS, &l.LastTS, &l.Host, &l.Source, &l.Unit, &l.lv, &l.Msg, &fields, &l.Repeat); err != nil {
			return nil, err
		}
		finish(&l, fields.String)
		res.Lines = append(res.Lines, l)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(res.Lines) == r.limit {
		next := res.Lines[len(res.Lines)-1].ID
		res.Next = &next
	}
	res.Total, res.Approx, err = m.total(ctx, r)
	res.TookMs = time.Since(start).Milliseconds()
	return res, err
}

// total cuenta lo que coincide en el rango sin recorrer las líneas:
//   - sin texto: de los conteos por día, hora y minuto (exacto salvo los bordes);
//   - con texto: lo que encuentra el índice (con el nivel, que está en el id), por la
//     proporción de los conteos que pasa los filtros de equipo, fuente y unidad;
//   - solo exclusiones: los conteos menos las que tienen esas palabras.
func (m *Module) total(ctx context.Context, r request) (int64, bool, error) {
	combos, err := m.rollupCombos(ctx, r.from, r.to)
	if err != nil {
		return 0, false, err
	}
	var all, lvOnly, meta int64
	for _, c := range combos {
		all += c.n
		if r.q.levelOK(c.level) {
			lvOnly += c.n
			if r.q.matchMeta(c.host, c.source, c.unit, c.level) {
				meta += c.n
			}
		}
	}
	if !r.q.HasText() {
		return meta, false, nil
	}
	pos, neg := r.q.ftsMatch()
	lo, hi := r.from<<idShift, (r.to+1)<<idShift
	count := func(match string, q *Query) (int64, error) {
		var n int64
		err := m.ftsIDs(ctx, match, q, lo, hi, func(int64) { n++ })
		return n, err
	}
	if pos != "" {
		n, err := count(pos, r.q)
		if err != nil || !r.q.needJoin() {
			return n, false, err
		}
		if lvOnly == 0 {
			return 0, true, nil
		}
		return n * meta / lvOnly, true, nil
	}
	// Solo exclusiones: a lo que pasa los filtros se le restan las que tienen esas palabras.
	if !r.q.needJoin() {
		n, err := count(neg, r.q)
		return max(0, meta-n), false, err
	}
	withNeg := &Query{Terms: []Term{{Text: "x"}}, Hosts: r.q.Hosts, Sources: r.q.Sources, Units: r.q.Units, Levels: r.q.Levels}
	src, where, _, args := withNeg.lineSource(lo, hi)
	args[0] = neg
	var n int64
	err = m.env.DB.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT 1 FROM `+src+` WHERE `+where+` LIMIT ?)`,
		append(args, facetScan)...).Scan(&n)
	return max(0, meta-n), n >= facetScan, err
}

// finish completa una línea leída de la base.
func finish(l *Line, fields string) {
	l.Level = levelName(l.lv)
	if fields != "" {
		json.Unmarshal([]byte(fields), &l.Fields)
	}
	if l.Repeat <= 1 {
		l.Repeat, l.LastTS = 0, 0
	}
}

// ---------- conteos por equipo, fuente, unidad y nivel ----------

type combo struct {
	host, source, unit string
	level              int
	n                  int64
}

const (
	msMin  = 60_000
	msHour = 3_600_000
	msDay  = 86_400_000
)

// span es un tramo de una tabla de conteos: t en [lo, hi).
type span struct {
	table  string
	lo, hi int64
}

func ceilDiv(a, b int64) int64 { return (a + b - 1) / b }

// rollupSpans arma [from, to] con días enteros y, en los bordes, horas enteras y minutos.
// Los minutos se guardan 3 días: más atrás, el borde se cuenta con la hora entera.
func rollupSpans(from, to int64) []span {
	end := to + 1
	minOK := time.Now().Add(-minuteDays * 24 * time.Hour).UnixMilli()
	var out []span
	minutes := func(a, b int64) {
		switch {
		case a >= b:
		case a >= minOK:
			out = append(out, span{"logs_min", a / msMin, ceilDiv(b, msMin)})
		default:
			out = append(out, span{"logs_hour", a / msHour, ceilDiv(b, msHour)})
		}
	}
	hours := func(a, b int64) {
		h0, h1 := ceilDiv(a, msHour), b/msHour
		if h0 >= h1 {
			minutes(a, b)
			return
		}
		minutes(a, h0*msHour)
		out = append(out, span{"logs_hour", h0, h1})
		minutes(h1*msHour, b)
	}
	d0, d1 := ceilDiv(from, msDay), end/msDay
	if d0 >= d1 {
		hours(from, end)
		return out
	}
	hours(from, d0*msDay)
	out = append(out, span{"logs_day", d0, d1})
	hours(d1*msDay, end)
	return out
}

// rollupCombos suma los conteos guardados entre from y to (ms). La suma se hace en Go: con
// modernc, un GROUP BY de 100.000 filas tarda seis veces lo que leerlas.
func (m *Module) rollupCombos(ctx context.Context, from, to int64) ([]combo, error) {
	type key struct {
		host, source, unit string
		level              int
	}
	agg := map[key]int64{}
	for _, sp := range rollupSpans(from, to) {
		rows, err := m.env.DB.QueryContext(ctx, `SELECT host, source, unit, level, n FROM `+sp.table+` WHERE t >= ? AND t < ?`, sp.lo, sp.hi)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var k key
			var n int64
			if err := rows.Scan(&k.host, &k.source, &k.unit, &k.level, &n); err != nil {
				rows.Close()
				return nil, err
			}
			agg[k] += n
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	out := make([]combo, 0, len(agg))
	for k, n := range agg {
		out = append(out, combo{k.host, k.source, k.unit, k.level, n})
	}
	return out, nil
}

// textCombos cuenta las líneas que coinciden con el texto (sin los demás filtros), mirando
// como mucho facetScan líneas, de la más nueva para atrás. approx=true si cortó.
func (m *Module) textCombos(ctx context.Context, q *Query, from, to int64) ([]combo, bool, error) {
	onlyText := &Query{Terms: q.Terms}
	src, where, ord, args := onlyText.lineSource(from<<idShift, (to+1)<<idShift)
	rows, err := m.env.DB.QueryContext(ctx, `SELECT l.host, l.source, l.unit, l.id FROM `+src+` WHERE `+where+
		` ORDER BY `+ord+` DESC LIMIT ?`, append(args, facetScan)...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	type key struct {
		host, source, unit string
		level              int
	}
	agg := map[key]int64{}
	var seen int
	for rows.Next() {
		var k key
		var id int64
		if err := rows.Scan(&k.host, &k.source, &k.unit, &id); err != nil {
			return nil, false, err
		}
		k.level = int(id>>lvShift) & 7
		agg[k]++
		seen++
	}
	out := make([]combo, 0, len(agg))
	for k, n := range agg {
		out = append(out, combo{k.host, k.source, k.unit, k.level, n})
	}
	return out, seen >= facetScan, rows.Err()
}

// Facet es un valor de una faceta con su cantidad.
type Facet struct {
	Value string `json:"value"`
	N     int64  `json:"n"`
}

// Facets es la respuesta de /api/logs/facets. Cada faceta se cuenta con todos los filtros
// menos el suyo, así se ve qué más hay para sumar.
type Facets struct {
	Hosts   []Facet `json:"hosts"`
	Sources []Facet `json:"sources"`
	Units   []Facet `json:"units"`
	Levels  []Facet `json:"levels"`
	Total   int64   `json:"total"`
	Approx  bool    `json:"approx,omitempty"` // con texto, contadas sobre las últimas 50.000 que coinciden
	Dropped Dropped `json:"dropped"`
	TookMs  int64   `json:"took_ms"`
}

// Dropped es lo descartado desde que arrancó el server.
type Dropped struct {
	Rate  map[string]int64 `json:"rate"`  // por equipo, por pasar el tope de líneas por segundo
	Queue int64            `json:"queue"` // porque la escritura estaba atrasada
}

func (m *Module) facets(ctx context.Context, r request) (*Facets, error) {
	start := time.Now()
	var combos []combo
	var approx bool
	var err error
	if r.q.HasText() {
		combos, approx, err = m.textCombos(ctx, r.q, r.from, r.to)
	} else {
		combos, err = m.rollupCombos(ctx, r.from, r.to)
	}
	if err != nil {
		return nil, err
	}
	q := r.q
	hosts, sources, units, levels := map[string]int64{}, map[string]int64{}, map[string]int64{}, map[string]int64{}
	out := &Facets{Approx: approx}
	for _, c := range combos {
		h := q.Hosts.match(c.host, false)
		s := q.Sources.match(c.source, false)
		u := q.Units.match(c.unit, true)
		l := q.levelOK(c.level)
		if s && u && l {
			hosts[c.host] += c.n
		}
		if h && u && l {
			sources[c.source] += c.n
		}
		if h && s && l {
			units[c.unit] += c.n
		}
		if h && s && u {
			levels[levelName(c.level)] += c.n
		}
		if h && s && u && l {
			out.Total += c.n
		}
	}
	out.Hosts, out.Sources, out.Units = sortFacets(hosts, 0), sortFacets(sources, 0), sortFacets(units, unitFacetMx)
	out.Levels = []Facet{}
	for _, name := range levelNames {
		if n := levels[name]; n > 0 {
			out.Levels = append(out.Levels, Facet{name, n})
		}
	}
	rate, full := m.Dropped()
	out.Dropped = Dropped{Rate: rate, Queue: full}
	out.TookMs = time.Since(start).Milliseconds()
	return out, nil
}

func sortFacets(m map[string]int64, limit int) []Facet {
	out := make([]Facet, 0, len(m))
	for k, v := range m {
		if v > 0 {
			out = append(out, Facet{k, v})
		}
	}
	slices.SortFunc(out, func(a, b Facet) int {
		if c := cmp.Compare(b.N, a.N); c != 0 {
			return c
		}
		return strings.Compare(a.Value, b.Value)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ---------- histograma ----------

// Histogram es la respuesta de /api/logs/histogram: cantidad de líneas por intervalo y nivel.
type Histogram struct {
	From   int64      `json:"from"`
	To     int64      `json:"to"`
	Step   int64      `json:"step"`   // ms
	Levels []string   `json:"levels"` // el orden de los números de cada punto
	Points []HistPt   `json:"points"`
	Approx bool       `json:"approx,omitempty"`
	TookMs int64      `json:"took_ms"`
	counts [][6]int64 // por intervalo
}

// HistPt: N es null antes de la línea más vieja guardada (no se sabe, no es cero).
type HistPt struct {
	T int64     `json:"t"`
	N *[6]int64 `json:"n"`
}

var steps = []int64{10e3, 30e3, 60e3, 5 * 60e3, 10 * 60e3, 15 * 60e3, 30 * 60e3, 3600e3, 3 * 3600e3, 6 * 3600e3, 12 * 3600e3, 24 * 3600e3}

// pickStep elige el intervalo para que entren como mucho unos 120.
func pickStep(span int64) int64 {
	for _, s := range steps {
		if span/s <= 120 {
			return s
		}
	}
	return steps[len(steps)-1]
}

func (m *Module) histogram(ctx context.Context, r request) (*Histogram, error) {
	start := time.Now()
	step := pickStep(r.to - r.from)
	off := r.tzOff
	first := (r.from+off)/step*step - off
	n := int((r.to-first)/step) + 1
	h := &Histogram{From: r.from, To: r.to, Step: step, Levels: levelNames, counts: make([][6]int64, n)}
	add := func(ts int64, lv int, c int64) {
		i := int((ts - first) / step)
		if ts >= first && i < n && lv >= 0 && lv < 6 {
			h.counts[i][lv] += c
		}
	}
	db := m.env.DB
	lo, hi := r.from<<idShift, (r.to+1)<<idShift
	pos, _ := r.q.ftsMatch()
	minOK := time.Now().Add(-minuteDays*24*time.Hour).UnixMilli() <= r.from
	var err error
	switch {
	case !r.q.HasText() && (step%msHour == 0 || step%msMin == 0 && minOK):
		// De los conteos: filas (t, nivel, n) del rango, sumadas en Go.
		table, unit := "logs_hour", int64(msHour)
		if step%msHour != 0 {
			table, unit = "logs_min", msMin
		}
		where, args := r.q.meta("", true)
		if where != "" {
			where = " AND " + where
		}
		var rows *sql.Rows
		rows, err = db.QueryContext(ctx, `SELECT t, level, n FROM `+table+` WHERE t >= ? AND t <= ?`+where,
			append([]any{r.from / unit, r.to / unit}, args...)...)
		if err == nil {
			for rows.Next() {
				var t, c int64
				var lv int
				if err = rows.Scan(&t, &lv, &c); err != nil {
					break
				}
				add(max(t*unit, r.from), lv, c)
			}
			rows.Close()
		}
	case pos != "" && !r.q.needJoin():
		// Solo el índice de texto: hora y nivel salen del id.
		err = m.ftsIDs(ctx, r.q.ftsPos(), r.q, lo, hi, func(id int64) {
			add(id>>idShift, int(id>>lvShift)&7, 1)
		})
	default:
		src, where, ord, args := r.q.lineSource(lo, hi)
		limit := ""
		if r.q.HasText() {
			limit = ` LIMIT ` + itoa(facetScan)
		}
		var rows *sql.Rows
		rows, err = db.QueryContext(ctx, `SELECT l.id FROM `+src+` WHERE `+where+` ORDER BY `+ord+` DESC`+limit, args...)
		if err == nil {
			seen := 0
			for rows.Next() {
				var id int64
				if err = rows.Scan(&id); err != nil {
					break
				}
				add(id>>idShift, int(id>>lvShift)&7, 1)
				seen++
			}
			rows.Close()
			h.Approx = limit != "" && seen >= facetScan
		}
	}
	if err != nil {
		return nil, err
	}
	// Antes de la línea más vieja que queda no hay datos: null, no cero.
	var oldest sql.NullInt64
	db.QueryRowContext(ctx, `SELECT min(id) FROM logs_lines`).Scan(&oldest)
	h.Points = make([]HistPt, n)
	for i := range h.Points {
		t := first + int64(i)*step
		h.Points[i].T = t
		if oldest.Valid && t+step > oldest.Int64>>idShift {
			c := h.counts[i]
			h.Points[i].N = &c
		}
	}
	h.TookMs = time.Since(start).Milliseconds()
	return h, nil
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
