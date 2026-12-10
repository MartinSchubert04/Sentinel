package logs

import (
	"cmp"
	"context"
	"encoding/json"
	"hash/fnv"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// El id de una línea es ts<<idShift | nivel<<lvShift | contador: ordenar por id es ordenar
// por hora, un rango de horas es un rango de ids y el índice de texto (que solo guarda el id)
// alcanza para contar por intervalo y nivel sin leer las líneas. Hasta 128 líneas del mismo
// nivel por milisegundo.
const (
	idShift = 10
	lvShift = 7
	seqMask = 1<<lvShift - 1
)

func lineID(ts int64, lv int, seq uint64) int64 {
	return ts<<idShift | int64(lv)<<lvShift | int64(seq&seqMask)
}

// bucket es el balde de fichas del tope de líneas por segundo de un equipo.
type bucket struct {
	tokens float64
	at     time.Time
}

// Ingest recibe líneas de cualquier fuente. No bloquea: filtra, encola y vuelve.
func (m *Module) Ingest(lines []core.LogLine) {
	if len(lines) == 0 {
		return
	}
	cfg := m.cfg.Load()
	now := time.Now()
	kick := false
	m.mu.Lock()
	for i := range lines {
		l := &lines[i]
		lv, _ := levelNum(l.Level)
		if lv < cfg.minLevel || ignored(cfg.ignore, l.Unit) {
			continue
		}
		if cfg.rate > 0 && !m.take(l.Host, now, cfg.rate) {
			m.dropped[l.Host]++
			continue
		}
		if len(m.queue) >= maxQueue {
			m.full++
			continue
		}
		m.queue = append(m.queue, *l)
	}
	kick = len(m.queue) >= flushAt
	m.mu.Unlock()
	if kick {
		select {
		case m.kick <- struct{}{}:
		default:
		}
	}
}

func ignored(patterns []string, unit string) bool {
	for _, p := range patterns {
		if p == unit {
			return true
		}
		if ok, _ := path.Match(p, unit); ok {
			return true
		}
	}
	return false
}

// take saca una ficha del balde del equipo: rate por segundo, hasta 10 s acumulados.
func (m *Module) take(host string, now time.Time, rate float64) bool {
	b := m.buckets[host]
	burst := rate * 10
	if b == nil {
		b = &bucket{tokens: burst, at: now}
		m.buckets[host] = b
	}
	b.tokens = min(burst, b.tokens+now.Sub(b.at).Seconds()*rate)
	b.at = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Dropped devuelve lo descartado desde que arrancó: por equipo (tope) y por cola llena.
func (m *Module) Dropped() (byHost map[string]int64, full int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	byHost = make(map[string]int64, len(m.dropped))
	for k, v := range m.dropped {
		byHost[k] = v
	}
	return byHost, m.full
}

// ---------- escritura ----------

// Line es una línea guardada, como la devuelve la API.
type Line struct {
	ID     int64             `json:"id"`
	TS     int64             `json:"ts"`
	LastTS int64             `json:"last_ts,omitempty"` // la última repetición, si repeat > 1
	Host   string            `json:"host"`
	Source string            `json:"source"`
	Unit   string            `json:"unit"`
	Level  string            `json:"level"`
	Msg    string            `json:"msg"`
	Fields map[string]string `json:"fields,omitempty"`
	Repeat int               `json:"repeat,omitempty"` // solo si es > 1
	lv     int
}

// dedupEntry es una línea reciente, para juntar las repetidas.
type dedupEntry struct {
	line  *Line
	dirty bool // ya está en la lista de filas a actualizar de esta tanda
	saved bool // la fila ya está en la base
}

// Repeat avisa en el tail que una línea ya mostrada se repitió.
type Repeat struct {
	ID     int64 `json:"id"`
	Repeat int   `json:"repeat"`
	LastTS int64 `json:"last_ts"`
}

// normalize deja la línea lista para guardar.
func normalize(l *core.LogLine, now int64) Line {
	out := Line{TS: l.TS, Host: strings.ToLower(strings.TrimSpace(l.Host)), Source: strings.ToLower(strings.TrimSpace(l.Source)),
		Unit: strings.TrimSpace(l.Unit), Fields: l.Fields}
	if out.TS <= 0 || out.TS > now+24*3600_000 {
		out.TS = now
	}
	if out.Host == "" {
		out.Host = "server"
	}
	if out.Source == "" {
		out.Source = "otro"
	}
	out.lv, _ = levelNum(l.Level)
	out.Level = levelName(out.lv)
	msg := l.Msg
	if strings.IndexByte(msg, 0x1b) >= 0 {
		msg = stripANSI(msg)
	}
	msg = strings.TrimRight(msg, "\r\n \t")
	if !utf8.ValidString(msg) {
		msg = strings.ToValidUTF8(msg, "�")
	}
	if len(msg) > maxMsg {
		msg = strings.ToValidUTF8(msg[:maxMsg], "") + "…"
	}
	out.Msg = msg
	return out
}

// stripANSI saca las secuencias de color y cursor (ESC [ ... letra) que dejan muchos contenedores.
func stripANSI(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != 0x1b {
			b.WriteByte(c)
			continue
		}
		if i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			i = j
			continue
		}
		if i+1 < len(s) {
			i++ // ESC + un carácter
		}
	}
	return b.String()
}

// dedupKey: equipo + unidad + mensaje en minúsculas, con los números como # y los espacios juntos.
func dedupKey(l *Line) uint64 {
	h := fnv.New64a()
	h.Write([]byte(l.Host))
	h.Write([]byte{0})
	h.Write([]byte(l.Unit))
	h.Write([]byte{0})
	var buf [64]byte
	b := buf[:0]
	digit, space := false, false
	for _, r := range strings.ToLower(l.Msg) {
		switch {
		case r >= '0' && r <= '9':
			if !digit {
				b = append(b, '#')
			}
			digit, space = true, false
			continue
		case r == ' ' || r == '\t':
			if !space {
				b = append(b, ' ')
			}
			digit, space = false, true
			continue
		}
		digit, space = false, false
		b = utf8.AppendRune(b, r)
		if len(b) > 48 {
			h.Write(b)
			b = b[:0]
		}
	}
	h.Write(b)
	return h.Sum64()
}

// flush escribe la cola en una transacción.
func (m *Module) flush(ctx context.Context) {
	m.mu.Lock()
	batch := m.queue
	m.queue = nil
	m.mu.Unlock()
	cfg := m.cfg.Load()
	now := time.Now().UnixMilli()
	// Las entradas viejas del dedupe ya no juntan nada (con 2 minutos de margen para las
	// líneas que llegan tarde de los agentes).
	for k, e := range m.dedup {
		if now-e.line.TS > cfg.window+120_000 || len(m.dedup) > maxDedupKey {
			delete(m.dedup, k)
		}
	}
	if len(batch) == 0 {
		return
	}
	lines := make([]*Line, len(batch))
	for i := range batch {
		l := normalize(&batch[i], now)
		lines[i] = &l
	}
	slices.SortStableFunc(lines, func(a, b *Line) int { return cmp.Compare(a.TS, b.TS) })

	// Las repetidas se suman a la primera: si es de esta tanda se inserta ya con su cuenta;
	// si ya estaba guardada, se actualiza.
	fresh := lines[:0:0]
	var repeats []*Line
	for _, l := range lines {
		l.Repeat, l.LastTS = 1, l.TS
		if cfg.window > 0 && l.Msg != "" {
			k := dedupKey(l)
			if e := m.dedup[k]; e != nil && l.TS-e.line.TS < cfg.window {
				e.line.Repeat++
				e.line.LastTS = max(e.line.LastTS, l.TS)
				if e.saved && !e.dirty {
					e.dirty = true
					repeats = append(repeats, e.line)
				}
				continue
			}
			m.dedup[k] = &dedupEntry{line: l}
		}
		fresh = append(fresh, l)
	}
	if err := m.write(ctx, fresh, repeats); err != nil {
		// Si la base falla, esta tanda se pierde (no se reintenta, para no crecer sin tope).
		if msg := err.Error(); msg != m.failed {
			m.failed = msg
			m.env.Log.Log("error", "logs", "no se pudieron guardar las líneas", "err", err, "lines", len(fresh))
		}
		for k, e := range m.dedup {
			if !e.saved {
				delete(m.dedup, k)
			}
		}
		return
	}
	m.failed = ""
	m.publishTail(fresh, repeats)
	for _, e := range m.dedup {
		if !e.saved && e.line.ID != 0 {
			e.saved = true
			e.line.Fields = nil // el dedupe no las necesita
		}
		e.dirty = false
	}
}

func (m *Module) write(ctx context.Context, fresh, repeats []*Line) error {
	tx, err := m.env.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ins, err := tx.Prepare(`INSERT OR IGNORE INTO logs_lines(id, ts, last_ts, host, source, unit, level, msg, fields, repeat)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer ins.Close()
	fts, err := tx.Prepare(`INSERT INTO logs_fts(rowid, msg, unit) VALUES(?, ?, ?)`)
	if err != nil {
		return err
	}
	defer fts.Close()
	type rkey struct {
		t                  int64
		host, source, unit string
		level              int
	}
	mins := map[rkey]int{}
	for _, l := range fresh {
		var fields any
		if len(l.Fields) > 0 {
			b, _ := json.Marshal(l.Fields)
			fields = string(b)
		}
		for try := 0; try <= seqMask; try++ {
			id := lineID(l.TS, l.lv, m.seq)
			m.seq++
			res, err := ins.Exec(id, l.TS, l.LastTS, l.Host, l.Source, l.Unit, l.lv, l.Msg, fields, l.Repeat)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 1 {
				l.ID = id
				break
			}
		}
		if l.ID == 0 {
			continue // más de 128 líneas del mismo nivel en el mismo milisegundo: se descarta
		}
		if _, err := fts.Exec(l.ID, l.Msg, l.Unit); err != nil {
			return err
		}
		mins[rkey{l.TS / 60_000, l.Host, l.Source, l.Unit, l.lv}]++
	}
	hours, days := map[rkey]int{}, map[rkey]int{}
	for k, n := range mins {
		k.t /= 60
		hours[k] += n
		k.t /= 24
		days[k] += n
	}
	for _, x := range []struct {
		table string
		agg   map[rkey]int
	}{{"logs_min", mins}, {"logs_hour", hours}, {"logs_day", days}} {
		if len(x.agg) == 0 {
			continue
		}
		up, err := tx.Prepare(`INSERT INTO ` + x.table + `(t, host, source, unit, level, n) VALUES(?, ?, ?, ?, ?, ?)
			ON CONFLICT(t, host, source, unit, level) DO UPDATE SET n = n + excluded.n`)
		if err != nil {
			return err
		}
		for k, n := range x.agg {
			if _, err := up.Exec(k.t, k.host, k.source, k.unit, k.level, n); err != nil {
				up.Close()
				return err
			}
		}
		up.Close()
	}
	if len(repeats) > 0 {
		st, err := tx.Prepare(`UPDATE logs_lines SET repeat = ?, last_ts = ? WHERE id = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, l := range repeats {
			if _, err := st.Exec(l.Repeat, l.LastTS, l.ID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
