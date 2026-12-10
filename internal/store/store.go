// Package store abre la base SQLite compartida (modernc.org/sqlite, sin cgo), aplica las
// migraciones de cada módulo y mide cuánto ocupa cada tabla para el presupuesto de espacio.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite" // driver "sqlite"
)

// Open abre (o crea) la base en path con WAL y busy_timeout. Si la base es nueva, la deja con
// auto_vacuum=INCREMENTAL (tiene que ir antes que WAL y que cualquier tabla; en una base que ya
// tiene tablas no hace nada), para que el presupuesto pueda devolver espacio al disco sin un
// VACUUM completo.
func Open(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	for _, p := range []string{"busy_timeout(10000)", "auto_vacuum(INCREMENTAL)", "journal_mode(WAL)", "synchronous(NORMAL)", "foreign_keys(1)"} {
		q.Add("_pragma", p)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(abs)+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	return db, db.Ping()
}

// OpenReadOnly abre una base ajena (por ejemplo la de consumo-pc) solo para leer.
func OpenReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(abs)+"?mode=ro&_pragma=busy_timeout(10000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, db.Ping()
}

var migrateMu sync.Mutex

// Migrate aplica las migraciones de un módulo que falten. steps[i] lleva la base de la versión
// i a la i+1; cada paso corre en su propia transacción y se anota en schema_versions.
func Migrate(db *sql.DB, module string, steps []string) error {
	migrateMu.Lock()
	defer migrateMu.Unlock()
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_versions (module TEXT PRIMARY KEY, version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	err := db.QueryRow(`SELECT version FROM schema_versions WHERE module=?`, module).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	for i := v; i < len(steps); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(steps[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migración %d de %s: %w", i+1, module, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_versions(module, version) VALUES(?, ?)
			ON CONFLICT(module) DO UPDATE SET version=excluded.version`, module, i+1); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Size devuelve lo que ocupa el archivo de la base (páginas totales) y lo libre adentro.
func Size(ctx context.Context, db *sql.DB) (total, free int64, err error) {
	var pages, size, freelist int64
	if err = db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err != nil {
		return
	}
	if err = db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&size); err != nil {
		return
	}
	if err = db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&freelist); err != nil {
		return
	}
	return pages * size, freelist * size, nil
}

// TableSizes devuelve los bytes de cada tabla, índices incluidos. Usa dbstat si está; si no,
// reparte lo ocupado de la base en proporción a las filas (una estimación gruesa).
func TableSizes(ctx context.Context, db *sql.DB) (map[string]int64, error) {
	out := map[string]int64{}
	rows, err := db.QueryContext(ctx, `SELECT s.tbl_name, SUM(d.pgsize) FROM dbstat d
		JOIN sqlite_schema s ON s.name = d.name GROUP BY s.tbl_name`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var name string
			var n int64
			if err := rows.Scan(&name, &n); err != nil {
				return nil, err
			}
			out[name] = n
		}
		return out, rows.Err()
	}
	return estimateSizes(ctx, db)
}

func estimateSizes(ctx context.Context, db *sql.DB) (map[string]int64, error) {
	names, err := tables(ctx, db)
	if err != nil {
		return nil, err
	}
	counts := map[string]int64{}
	var sum int64
	for _, t := range names {
		var n int64
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+strings.ReplaceAll(t, `"`, `""`)+`"`).Scan(&n); err != nil {
			return nil, err
		}
		counts[t], sum = n, sum+n
	}
	total, free, err := Size(ctx, db)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for t, n := range counts {
		if sum > 0 {
			out[t] = (total - free) * n / sum
		}
	}
	return out, nil
}

func tables(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// PrefixSize suma lo que ocupan las tablas cuyo nombre empieza con prefix (por ejemplo
// "power_"): es el sizer típico que un módulo registra en core.Budget.
func PrefixSize(ctx context.Context, db *sql.DB, prefix string) int64 {
	sizes, err := TableSizes(ctx, db)
	if err != nil {
		return 0
	}
	var n int64
	for t, b := range sizes {
		if strings.HasPrefix(t, prefix) {
			n += b
		}
	}
	return n
}

// PruneOldest borra las filas más viejas de table (ordenadas por la columna ts) hasta liberar
// unos bytes, estimando el tamaño de una fila con lo que ocupa la tabla. keyCols son las
// columnas de su clave primaria (por ejemplo "device, ts"). Devuelve cuántas filas borró.
func PruneOldest(ctx context.Context, db *sql.DB, table, keyCols string, bytes int64) (int64, error) {
	var rows int64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&rows); err != nil || rows == 0 {
		return 0, err
	}
	size := PrefixSize(ctx, db, table)
	per := int64(64)
	if size > 0 {
		per = max(size/rows, 1)
	}
	n := min(rows, bytes/per+1)
	res, err := db.ExecContext(ctx, `DELETE FROM `+table+` WHERE (`+keyCols+`) IN
		(SELECT `+keyCols+` FROM `+table+` ORDER BY ts LIMIT ?)`, n)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
