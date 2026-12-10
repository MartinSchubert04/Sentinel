package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/store"
)

var migrations = []string{
	`CREATE TABLE alerts_rules (id TEXT PRIMARY KEY, pos INTEGER NOT NULL, data TEXT NOT NULL) WITHOUT ROWID;
	CREATE TABLE alerts_history (id INTEGER PRIMARY KEY, key TEXT NOT NULL, rule TEXT NOT NULL, rule_name TEXT NOT NULL,
		subject TEXT NOT NULL, severity TEXT NOT NULL, title TEXT NOT NULL, text TEXT NOT NULL, lim TEXT NOT NULL,
		value REAL, link TEXT NOT NULL, ts INTEGER NOT NULL, ended INTEGER, acked INTEGER, notified INTEGER NOT NULL DEFAULT 0);
	CREATE INDEX alerts_history_open ON alerts_history(ended) WHERE ended IS NULL;
	CREATE INDEX alerts_history_ts ON alerts_history(ts);
	CREATE TABLE alerts_silences (key TEXT PRIMARY KEY, until INTEGER NOT NULL, until_resolved INTEGER NOT NULL) WITHOUT ROWID;
	CREATE TABLE alerts_kv (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID;`,
}

const historyCols = `id, key, rule, rule_name, subject, severity, title, text, lim, value, link, ts, ended, acked, notified`

func scanAlert(sc interface{ Scan(...any) error }) (*Alert, error) {
	a := &Alert{}
	var ended, acked sql.NullInt64
	var value sql.NullFloat64
	var notified int
	if err := sc.Scan(&a.ID, &a.Key, &a.Rule, &a.RuleName, &a.Subject, &a.Severity, &a.Title, &a.Text, &a.Limit, &value,
		&a.Link, &a.Started, &ended, &acked, &notified); err != nil {
		return nil, err
	}
	a.Ended, a.AckedAt, a.Notified = ended.Int64, acked.Int64, notified != 0
	if value.Valid {
		a.Value = ptr(value.Float64)
	}
	return a, nil
}

// load lee reglas, alertas abiertas, silencios y las apps vistas.
func (m *Module) load() error {
	db := m.env.DB
	rows, err := db.Query(`SELECT data FROM alerts_rules ORDER BY pos`)
	if err != nil {
		return err
	}
	var saved []Rule
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return err
		}
		var r Rule
		if json.Unmarshal([]byte(raw), &r) == nil && kindOf(r.Kind) != nil {
			if r.Exclude == nil {
				r.Exclude = []string{}
			}
			saved = append(saved, r)
		}
	}
	rows.Close()
	m.rules = mergeDefaults(saved)

	rows, err = db.Query(`SELECT ` + historyCols + ` FROM alerts_history WHERE ended IS NULL`)
	if err != nil {
		return err
	}
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			rows.Close()
			return err
		}
		if old := m.active[a.Key]; old != nil {
			// No debería pasar: si hay dos abiertas con la misma clave, queda la más nueva.
			if old.ID > a.ID {
				continue
			}
		}
		m.active[a.Key] = a
	}
	rows.Close()

	rows, err = db.Query(`SELECT key, until, until_resolved FROM alerts_silences`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k string
		var s silence
		var ur int
		if err := rows.Scan(&k, &s.Until, &ur); err != nil {
			rows.Close()
			return err
		}
		s.UntilResolved = ur != 0
		m.silence[k] = s
	}
	rows.Close()

	var raw string
	if err := db.QueryRow(`SELECT value FROM alerts_kv WHERE key='apps_seen'`).Scan(&raw); err == nil {
		json.Unmarshal([]byte(raw), &m.w.appSeen)
		if m.w.appSeen == nil {
			m.w.appSeen = map[string]*appSeen{}
		}
	}
	return nil
}

func nullable(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

func (m *Module) insertAlert(a *Alert) error {
	if m.env.DB == nil {
		return nil
	}
	res, err := m.env.DB.Exec(`INSERT INTO alerts_history(key, rule, rule_name, subject, severity, title, text, lim, value, link, ts)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, a.Key, a.Rule, a.RuleName, a.Subject, a.Severity, a.Title, a.Text, a.Limit, a.Value, a.Link, a.Started)
	if err != nil {
		return err
	}
	a.ID, err = res.LastInsertId()
	return err
}

func (m *Module) updateAlert(a *Alert) error {
	if m.env.DB == nil {
		return nil
	}
	_, err := m.env.DB.Exec(`UPDATE alerts_history SET rule_name=?, severity=?, title=?, text=?, lim=?, value=?, link=?, ended=?, acked=?
		WHERE id=?`, a.RuleName, a.Severity, a.Title, a.Text, a.Limit, a.Value, a.Link, nullable(a.Ended), nullable(a.AckedAt), a.ID)
	return err
}

func (m *Module) saveSilence(key string, s silence) {
	if m.env.DB == nil {
		return
	}
	ur := 0
	if s.UntilResolved {
		ur = 1
	}
	if _, err := m.env.DB.Exec(`INSERT INTO alerts_silences(key, until, until_resolved) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET until=excluded.until, until_resolved=excluded.until_resolved`, key, s.Until, ur); err != nil {
		m.log("warn", "no se pudo guardar el silencio", "err", err)
	}
}

func (m *Module) deleteSilence(key string) {
	if m.env.DB != nil {
		m.env.DB.Exec(`DELETE FROM alerts_silences WHERE key=?`, key)
	}
}

// saveApps guarda las apps vistas. Con m.mu tomado.
func (m *Module) saveApps() {
	if m.env.DB == nil {
		return
	}
	b, _ := json.Marshal(m.w.appSeen)
	if _, err := m.env.DB.Exec(`INSERT INTO alerts_kv(key, value) VALUES('apps_seen', ?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, string(b)); err != nil {
		m.log("warn", "no se pudieron guardar las apps vistas", "err", err)
	}
}

func (m *Module) saveRules(rules []Rule) error {
	if m.env.DB == nil {
		return nil
	}
	tx, err := m.env.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM alerts_rules`); err != nil {
		return err
	}
	for i, r := range rules {
		b, _ := json.Marshal(r)
		if _, err := tx.Exec(`INSERT INTO alerts_rules(id, pos, data) VALUES(?,?,?)`, r.ID, i, string(b)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// historyFilter es lo que acepta GET /api/alerts/history.
type historyFilter struct {
	Severity string // mínima
	Rule     string
	State    string // open | resolved | "" (todas)
	Q        string
	Before   int64 // id: las anteriores a esa
	Limit    int
}

func (m *Module) history(ctx context.Context, f historyFilter) ([]Alert, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.Severity != "" {
		sevs := []string{}
		for s, r := range sevRank {
			if r >= sevRank[f.Severity] {
				sevs = append(sevs, "'"+s+"'")
			}
		}
		where = append(where, "severity IN ("+strings.Join(sevs, ",")+")")
	}
	if f.Rule != "" {
		where = append(where, "rule = ?")
		args = append(args, f.Rule)
	}
	switch f.State {
	case "open":
		where = append(where, "ended IS NULL")
	case "resolved":
		where = append(where, "ended IS NOT NULL")
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		where = append(where, "(title LIKE ? ESCAPE '\\' OR subject LIKE ? ESCAPE '\\' OR text LIKE ? ESCAPE '\\')")
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q) + "%"
		args = append(args, like, like, like)
	}
	if f.Before > 0 {
		where = append(where, "id < ?")
		args = append(args, f.Before)
	}
	args = append(args, f.Limit)
	rows, err := m.env.DB.QueryContext(ctx, `SELECT `+historyCols+` FROM alerts_history WHERE `+strings.Join(where, " AND ")+
		` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alert{}
	ms := m.now().UnixMilli()
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return nil, err
		}
		m.mu.Lock()
		if live := m.active[a.Key]; live != nil && live.ID == a.ID {
			a = live
		}
		v := m.view(a, ms)
		m.mu.Unlock()
		out = append(out, v)
	}
	return out, rows.Err()
}

// cleanup borra el historial viejo y los silencios vencidos (una vez por hora).
func (m *Module) cleanup(ctx context.Context) {
	days := store.Int(m.env.Settings, "alerts.history_days", 90)
	cut := m.now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	if m.env.DB != nil {
		if _, err := m.env.DB.ExecContext(ctx, `DELETE FROM alerts_history WHERE ended IS NOT NULL AND ended < ?`, cut); err != nil {
			m.log("warn", "no se pudo limpiar el historial", "err", err)
		}
	}
	m.mu.Lock()
	m.expireSilences(m.now())
	m.mu.Unlock()
}

// prune es el pruner de core.Budget: borra las alertas resueltas más viejas.
func (m *Module) prune(ctx context.Context, bytes int64) error {
	var rows int64
	if err := m.env.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM alerts_history WHERE ended IS NOT NULL`).Scan(&rows); err != nil || rows == 0 {
		return err
	}
	per := int64(300)
	if size := store.PrefixSize(ctx, m.env.DB, "alerts_history"); size > 0 {
		per = max(size/rows, 1)
	}
	n := min(rows, bytes/per+1)
	_, err := m.env.DB.ExecContext(ctx, `DELETE FROM alerts_history WHERE id IN
		(SELECT id FROM alerts_history WHERE ended IS NOT NULL ORDER BY id LIMIT ?)`, n)
	return err
}
