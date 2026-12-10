package billing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Las facturas se guardan enteras en JSON (columna data); desde/hasta van aparte para
// ordenar y para no cargar dos veces el mismo período.
const schema = `
CREATE TABLE IF NOT EXISTS billing_bills (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	provider    TEXT    NOT NULL,
	period_from TEXT    NOT NULL,
	period_to   TEXT    NOT NULL,
	data        TEXT    NOT NULL,
	created_at  INTEGER NOT NULL,
	updated_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS billing_bills_from ON billing_bills(period_from);
`

var errNotFound = errors.New("no existe esa factura")

type store struct{ db *sql.DB }

func (s store) migrate() error {
	_, err := s.db.Exec(schema)
	return err
}

// list devuelve las facturas de la más nueva a la más vieja (por inicio del período).
func (s store) list() ([]Bill, error) {
	rows, err := s.db.Query(`SELECT id, data, created_at, updated_at FROM billing_bills ORDER BY period_from DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bills := []Bill{}
	for rows.Next() {
		var id, c, u int64
		var data string
		if err := rows.Scan(&id, &data, &c, &u); err != nil {
			return nil, err
		}
		var b Bill
		if err := json.Unmarshal([]byte(data), &b); err != nil {
			continue // fila rota: no tira abajo el resto
		}
		b.ID, b.CreatedAt, b.UpdatedAt = id, c, u
		bills = append(bills, b)
	}
	return bills, rows.Err()
}

// samePeriod devuelve el id de otra factura con el mismo período (0 si no hay).
func (s store) samePeriod(b Bill) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT id FROM billing_bills WHERE period_from = ? AND period_to = ? AND id != ?`, b.From, b.To, b.ID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func encode(b Bill) (string, error) {
	b.ID, b.CreatedAt, b.UpdatedAt = 0, 0, 0
	data, err := json.Marshal(b)
	return string(data), err
}

func (s store) insert(b *Bill) error {
	now := time.Now().UnixMilli()
	data, err := encode(*b)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`INSERT INTO billing_bills (provider, period_from, period_to, data, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		b.Provider, b.From, b.To, data, now, now)
	if err != nil {
		return err
	}
	b.ID, _ = res.LastInsertId()
	b.CreatedAt, b.UpdatedAt = now, now
	return nil
}

func (s store) update(b *Bill) error {
	now := time.Now().UnixMilli()
	data, err := encode(*b)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE billing_bills SET provider = ?, period_from = ?, period_to = ?, data = ?, updated_at = ? WHERE id = ?`,
		b.Provider, b.From, b.To, data, now, b.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	_ = s.db.QueryRow(`SELECT created_at FROM billing_bills WHERE id = ?`, b.ID).Scan(&b.CreatedAt)
	b.UpdatedAt = now
	return nil
}

func (s store) delete(id int64) error {
	res, err := s.db.Exec(`DELETE FROM billing_bills WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return nil
}

// size es lo que ocupan las facturas (aproximado: el JSON de cada una más algo por fila).
func (s store) size() int64 {
	var n sql.NullInt64
	_ = s.db.QueryRow(`SELECT SUM(length(data) + 64) FROM billing_bills`).Scan(&n)
	return n.Int64
}

// prune borra las facturas más viejas hasta liberar bytes, pero deja siempre las dos más
// nuevas (sin ellas no hay precios ni proyección). Las facturas pesan muy poco: en la
// práctica no se llama nunca.
func (s store) prune(ctx context.Context, bytes int64) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id, length(data) + 64 FROM billing_bills ORDER BY period_from ASC, id ASC`)
	if err != nil {
		return err
	}
	type r struct{ id, n int64 }
	var all []r
	for rows.Next() {
		var x r
		if err := rows.Scan(&x.id, &x.n); err != nil {
			rows.Close()
			return err
		}
		all = append(all, x)
	}
	rows.Close()
	freed := int64(0)
	for i := 0; i < len(all)-2 && freed < bytes; i++ {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM billing_bills WHERE id = ?`, all[i].id); err != nil {
			return err
		}
		freed += all[i].n
	}
	return nil
}
