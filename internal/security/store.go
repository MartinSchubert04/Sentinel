package security

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

var migrations = []string{
	`CREATE TABLE security_findings (id TEXT PRIMARY KEY, check_id TEXT NOT NULL, category TEXT NOT NULL,
		host TEXT NOT NULL, resource TEXT NOT NULL, severity TEXT NOT NULL, title TEXT NOT NULL, detail TEXT NOT NULL,
		fix TEXT NOT NULL, command TEXT NOT NULL, link TEXT NOT NULL, first_seen INTEGER NOT NULL, last_seen INTEGER NOT NULL,
		present INTEGER NOT NULL, resolved_at INTEGER NOT NULL, accepted_at INTEGER NOT NULL, accepted_reason TEXT NOT NULL) WITHOUT ROWID;
	CREATE INDEX security_findings_resolved ON security_findings(resolved_at);
	CREATE TABLE security_checks (check_id TEXT NOT NULL, host TEXT NOT NULL, category TEXT NOT NULL, result TEXT NOT NULL,
		note TEXT NOT NULL, ran_at INTEGER NOT NULL, PRIMARY KEY(check_id, host)) WITHOUT ROWID;
	CREATE TABLE security_facts (host TEXT PRIMARY KEY, ts INTEGER NOT NULL, data TEXT NOT NULL) WITHOUT ROWID;
	CREATE TABLE security_kv (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID;`,
}

type db struct{ *sql.DB }

const findingCols = `id, check_id, category, host, resource, severity, title, detail, fix, command, link, first_seen,
	last_seen, present, resolved_at, accepted_at, accepted_reason`

func (d db) loadFindings() (map[string]*Finding, error) {
	out := map[string]*Finding{}
	rows, err := d.Query(`SELECT ` + findingCols + ` FROM security_findings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		f := &Finding{}
		var present int
		if err := rows.Scan(&f.ID, &f.Check, &f.Category, &f.Host, &f.Resource, &f.Severity, &f.Title, &f.Detail, &f.Fix,
			&f.Command, &f.Link, &f.FirstSeen, &f.LastSeen, &present, &f.ResolvedAt, &f.AcceptedAt, &f.AcceptedReason); err != nil {
			return nil, err
		}
		f.present = present != 0
		f.updateState()
		out[f.ID] = f
	}
	return out, rows.Err()
}

func (d db) loadChecks() (map[string]*Check, error) {
	out := map[string]*Check{}
	rows, err := d.Query(`SELECT check_id, host, category, result, note, ran_at FROM security_checks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		c := &Check{}
		if err := rows.Scan(&c.ID, &c.Host, &c.Category, &c.Result, &c.Note, &c.RanAt); err != nil {
			return nil, err
		}
		out[checkKey(c.ID, c.Host)] = c
	}
	return out, rows.Err()
}

func (d db) loadFacts() (map[string]*core.SecurityFacts, map[string]int64, error) {
	facts, at := map[string]*core.SecurityFacts{}, map[string]int64{}
	rows, err := d.Query(`SELECT host, ts, data FROM security_facts`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var host, data string
		var ts int64
		if err := rows.Scan(&host, &ts, &data); err != nil {
			return nil, nil, err
		}
		var f core.SecurityFacts
		if json.Unmarshal([]byte(data), &f) == nil {
			facts[host], at[host] = &f, ts
		}
	}
	return facts, at, rows.Err()
}

func (d db) saveFacts(host string, ts int64, f *core.SecurityFacts) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	_, err = d.Exec(`INSERT INTO security_facts(host, ts, data) VALUES(?,?,?)
		ON CONFLICT(host) DO UPDATE SET ts=excluded.ts, data=excluded.data`, host, ts, string(b))
	return err
}

func (d db) deleteHost(host string) error {
	_, err := d.Exec(`DELETE FROM security_facts WHERE host=?`, host)
	return err
}

// save escribe los hallazgos y chequeos que cambiaron, en una transacción.
func (d db) save(findings []*Finding, checks []*Check) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, f := range findings {
		present := 0
		if f.present {
			present = 1
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO security_findings(`+findingCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			f.ID, f.Check, f.Category, f.Host, f.Resource, f.Severity, f.Title, f.Detail, f.Fix, f.Command, f.Link,
			f.FirstSeen, f.LastSeen, present, f.ResolvedAt, f.AcceptedAt, f.AcceptedReason); err != nil {
			return err
		}
	}
	for _, c := range checks {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO security_checks(check_id, host, category, result, note, ran_at) VALUES(?,?,?,?,?,?)`,
			c.ID, c.Host, c.Category, c.Result, c.Note, c.RanAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d db) deleteFindings(ids []string) error {
	for _, id := range ids {
		if _, err := d.Exec(`DELETE FROM security_findings WHERE id=?`, id); err != nil {
			return err
		}
	}
	return nil
}

func (d db) deleteChecks(keys [][2]string) error {
	for _, k := range keys {
		if _, err := d.Exec(`DELETE FROM security_checks WHERE check_id=? AND host=?`, k[0], k[1]); err != nil {
			return err
		}
	}
	return nil
}

func (d db) kvGet(key string, v any) bool {
	var raw string
	if d.QueryRow(`SELECT value FROM security_kv WHERE key=?`, key).Scan(&raw) != nil {
		return false
	}
	return json.Unmarshal([]byte(raw), v) == nil
}

func (d db) kvSet(key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = d.Exec(`INSERT INTO security_kv(key, value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, string(b))
	return err
}

func (d db) size(ctx context.Context) int64 { return store.PrefixSize(ctx, d.DB, "security_") }

// pruneResolved borra los hallazgos resueltos más viejos hasta liberar unos bytes (estimados
// con el tamaño promedio de una fila).
func (d db) pruneResolved(ctx context.Context, bytes int64) (int64, error) {
	var rows int64
	if err := d.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_findings`).Scan(&rows); err != nil || rows == 0 {
		return 0, err
	}
	per := max(store.PrefixSize(ctx, d.DB, "security_findings")/rows, 64)
	res, err := d.ExecContext(ctx, `DELETE FROM security_findings WHERE id IN
		(SELECT id FROM security_findings WHERE present=0 ORDER BY resolved_at LIMIT ?)`, bytes/per+1)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func checkKey(check, host string) string { return check + "|" + host }
