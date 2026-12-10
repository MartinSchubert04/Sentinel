package apps

import (
	"context"
	"database/sql"
	"time"
)

// overrides guarda lo que el usuario cambia a mano (tabla apps_overrides). Sin base
// (por ejemplo en cmd/probe) queda solo en memoria.
type overrides struct {
	db *sql.DB
}

const schema = `CREATE TABLE IF NOT EXISTS apps_overrides (
	id          TEXT PRIMARY KEY,
	name        TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	icon        TEXT NOT NULL DEFAULT '',
	url         TEXT NOT NULL DEFAULT '',
	hidden      INTEGER NOT NULL DEFAULT 0,
	updated     INTEGER NOT NULL DEFAULT 0
)`

func (o *overrides) init(ctx context.Context) error {
	if o.db == nil {
		return nil
	}
	_, err := o.db.ExecContext(ctx, schema)
	return err
}

func (o *overrides) load(ctx context.Context) (map[string]Override, error) {
	out := map[string]Override{}
	if o.db == nil {
		return out, nil
	}
	rows, err := o.db.QueryContext(ctx, `SELECT id, name, description, icon, url, hidden FROM apps_overrides`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var ov Override
		var hidden int
		if err := rows.Scan(&id, &ov.Name, &ov.Desc, &ov.Icon, &ov.URL, &hidden); err != nil {
			return out, err
		}
		ov.Hidden = hidden != 0
		out[id] = ov
	}
	return out, rows.Err()
}

// save guarda el override; si quedó vacío, borra la fila.
func (o *overrides) save(ctx context.Context, id string, ov Override) error {
	if o.db == nil {
		return nil
	}
	if ov.empty() {
		_, err := o.db.ExecContext(ctx, `DELETE FROM apps_overrides WHERE id = ?`, id)
		return err
	}
	hidden := 0
	if ov.Hidden {
		hidden = 1
	}
	_, err := o.db.ExecContext(ctx, `INSERT INTO apps_overrides (id, name, description, icon, url, hidden, updated)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, description = excluded.description,
			icon = excluded.icon, url = excluded.url, hidden = excluded.hidden, updated = excluded.updated`,
		id, ov.Name, ov.Desc, ov.Icon, ov.URL, hidden, time.Now().Unix())
	return err
}
