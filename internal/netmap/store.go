package netmap

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/store"
)

// Tablas:
//   - net_devices: un renglón por equipo conocido; data es el Device (lo automático) en JSON.
//   - net_overrides: nombre y tipo que corrigió el usuario.
//   - net_presence: un renglón por equipo y franja de 10 minutos en que estuvo conectado.
//   - net_dns_hour: consultas y bloqueadas por equipo y hora (del registro de AdGuard).
//   - net_meta: clave → valor (hasta dónde se leyó el registro de AdGuard).
var migrations = []string{
	`CREATE TABLE net_devices (id TEXT PRIMARY KEY, mac TEXT, ip TEXT, first_seen INTEGER NOT NULL,
		last_seen INTEGER NOT NULL, data TEXT NOT NULL);
	CREATE TABLE net_overrides (id TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL DEFAULT '',
		updated INTEGER NOT NULL);
	CREATE TABLE net_presence (device TEXT NOT NULL, ts INTEGER NOT NULL, PRIMARY KEY(device, ts)) WITHOUT ROWID;
	CREATE INDEX net_presence_ts ON net_presence(ts);
	CREATE TABLE net_dns_hour (device TEXT NOT NULL, ts INTEGER NOT NULL, queries INTEGER NOT NULL,
		blocked INTEGER NOT NULL, PRIMARY KEY(device, ts)) WITHOUT ROWID;
	CREATE INDEX net_dns_hour_ts ON net_dns_hour(ts);
	CREATE TABLE net_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);`,
}

// slot es la franja de presencia (10 minutos), en segundos.
const slot = 600

type db struct{ *sql.DB }

func (d db) loadDevices(ctx context.Context) (map[string]*Device, error) {
	out := map[string]*Device{}
	rows, err := d.QueryContext(ctx, `SELECT id, first_seen, last_seen, data FROM net_devices`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, data string
		var first, last int64
		if err := rows.Scan(&id, &first, &last, &data); err != nil {
			return nil, err
		}
		dv := &Device{}
		if json.Unmarshal([]byte(data), dv) != nil {
			continue
		}
		dv.ID, dv.FirstSeen, dv.LastSeen, dv.Online = id, first, last, false
		dv.signal = last
		dv.Override, dv.DNS = nil, nil
		out[id] = dv
	}
	return out, rows.Err()
}

func (d db) saveDevice(ctx context.Context, dv *Device) error {
	c := *dv
	c.Override, c.DNS, c.Online = nil, nil, false
	c.Name, c.Kind = "", ""
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = d.ExecContext(ctx, `INSERT INTO net_devices(id, mac, ip, first_seen, last_seen, data) VALUES(?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET mac=excluded.mac, ip=excluded.ip, first_seen=excluded.first_seen,
		last_seen=excluded.last_seen, data=excluded.data`, dv.ID, dv.MAC, dv.IP, dv.FirstSeen, dv.LastSeen, string(data))
	return err
}

func (d db) deleteDevice(ctx context.Context, id string) error {
	for _, q := range []string{`DELETE FROM net_devices WHERE id=?`, `DELETE FROM net_presence WHERE device=?`,
		`DELETE FROM net_dns_hour WHERE device=?`} {
		if _, err := d.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}

func (d db) loadOverrides(ctx context.Context) (map[string]Override, error) {
	out := map[string]Override{}
	rows, err := d.QueryContext(ctx, `SELECT id, name, kind FROM net_overrides`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var o Override
		if err := rows.Scan(&id, &o.Name, &o.Kind); err != nil {
			return nil, err
		}
		out[id] = o
	}
	return out, rows.Err()
}

func (d db) saveOverride(ctx context.Context, id string, o Override, now time.Time) error {
	if o.Name == "" && o.Kind == "" {
		_, err := d.ExecContext(ctx, `DELETE FROM net_overrides WHERE id=?`, id)
		return err
	}
	_, err := d.ExecContext(ctx, `INSERT INTO net_overrides(id, name, kind, updated) VALUES(?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, kind=excluded.kind, updated=excluded.updated`,
		id, o.Name, o.Kind, now.UnixMilli())
	return err
}

// markPresent anota que los equipos estuvieron conectados en la franja de t.
func (d db) markPresent(ctx context.Context, ids []string, t time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	ts := t.Unix() / slot * slot
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO net_presence(device, ts) VALUES(?,?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, id := range ids {
		if _, err := st.ExecContext(ctx, id, ts); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// presence devuelve, por hora desde since, qué fracción de la hora estuvo conectado.
func (d db) presence(ctx context.Context, id string, since time.Time) ([]PresenceHour, error) {
	rows, err := d.QueryContext(ctx, `SELECT ts FROM net_presence WHERE device=? AND ts>=? ORDER BY ts`, id, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PresenceHour{}
	for rows.Next() {
		var ts int64
		if err := rows.Scan(&ts); err != nil {
			return nil, err
		}
		h := ts / 3600 * 3600 * 1000
		if n := len(out); n > 0 && out[n-1].T == h {
			out[n-1].Online += float64(slot) / 3600
		} else {
			out = append(out, PresenceHour{T: h, Online: float64(slot) / 3600})
		}
	}
	for i := range out {
		out[i].Online = min(out[i].Online, 1)
	}
	return out, rows.Err()
}

// addDNS suma consultas a la hora de cada equipo.
func (d db) addDNS(ctx context.Context, rows map[dnsKey]DNSCount) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.PrepareContext(ctx, `INSERT INTO net_dns_hour(device, ts, queries, blocked) VALUES(?,?,?,?)
		ON CONFLICT(device, ts) DO UPDATE SET queries=queries+excluded.queries, blocked=blocked+excluded.blocked`)
	if err != nil {
		return err
	}
	defer st.Close()
	for k, c := range rows {
		if _, err := st.ExecContext(ctx, k.device, k.hour, c.Queries, c.Blocked); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type dnsKey struct {
	device string
	hour   int64 // segundos, comienzo de la hora
}

// dnsHours devuelve las consultas por hora desde since (device vacío = todos sumados).
func (d db) dnsHours(ctx context.Context, device string, since time.Time) ([]DNSHour, error) {
	q := `SELECT ts, SUM(queries), SUM(blocked) FROM net_dns_hour WHERE ts>=? GROUP BY ts ORDER BY ts`
	args := []any{since.Unix()}
	if device != "" {
		q = `SELECT ts, queries, blocked FROM net_dns_hour WHERE device=? AND ts>=? ORDER BY ts`
		args = []any{device, since.Unix()}
	}
	rows, err := d.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DNSHour{}
	for rows.Next() {
		var h DNSHour
		if err := rows.Scan(&h.T, &h.Queries, &h.Blocked); err != nil {
			return nil, err
		}
		h.T *= 1000
		out = append(out, h)
	}
	return out, rows.Err()
}

// dnsByDevice suma por equipo desde since.
func (d db) dnsByDevice(ctx context.Context, since time.Time) (map[string]DNSCount, error) {
	rows, err := d.QueryContext(ctx, `SELECT device, queries, blocked FROM net_dns_hour WHERE ts>=?`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]DNSCount{}
	for rows.Next() {
		var id string
		var q, b int
		if err := rows.Scan(&id, &q, &b); err != nil {
			return nil, err
		}
		c := out[id]
		c.Queries += q
		c.Blocked += b
		out[id] = c
	}
	return out, rows.Err()
}

// firstDNS es la primera hora con consultas guardadas (ms; 0 si no hay).
func (d db) firstDNS(ctx context.Context) int64 {
	var ts sql.NullInt64
	_ = d.QueryRowContext(ctx, `SELECT MIN(ts) FROM net_dns_hour`).Scan(&ts)
	return ts.Int64 * 1000
}

func (d db) meta(ctx context.Context, key string) string {
	var v string
	_ = d.QueryRowContext(ctx, `SELECT value FROM net_meta WHERE key=?`, key).Scan(&v)
	return v
}

func (d db) setMeta(ctx context.Context, key, value string) error {
	_, err := d.ExecContext(ctx, `INSERT INTO net_meta(key, value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// cleanup borra la historia más vieja que days días y los equipos que no se ven desde
// entonces (salvo los que el usuario corrigió). Devuelve los equipos borrados.
func (d db) cleanup(ctx context.Context, days int, now time.Time) ([]string, error) {
	cut := now.AddDate(0, 0, -days)
	if _, err := d.ExecContext(ctx, `DELETE FROM net_presence WHERE ts<?`, cut.Unix()); err != nil {
		return nil, err
	}
	if _, err := d.ExecContext(ctx, `DELETE FROM net_dns_hour WHERE ts<?`, cut.Unix()); err != nil {
		return nil, err
	}
	rows, err := d.QueryContext(ctx, `SELECT id FROM net_devices WHERE last_seen<? AND id NOT IN (SELECT id FROM net_overrides)`,
		cut.UnixMilli())
	if err != nil {
		return nil, err
	}
	var gone []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			gone = append(gone, id)
		}
	}
	rows.Close()
	for _, id := range gone {
		if err := d.deleteDevice(ctx, id); err != nil {
			return gone, err
		}
	}
	return gone, nil
}

// prune libera al menos bytes de la historia, lo más viejo primero (lo llama core.Budget).
func (d db) prune(ctx context.Context, bytes int64) error {
	half := bytes/2 + 1
	if _, err := store.PruneOldest(ctx, d.DB, "net_dns_hour", "device, ts", half); err != nil {
		return err
	}
	_, err := store.PruneOldest(ctx, d.DB, "net_presence", "device, ts", half)
	return err
}
