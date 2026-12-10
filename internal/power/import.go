package power

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

// Migración desde consumo-pc (sentinel import-consumo --dir <carpeta>):
//   - config.json: intervalo → power.interval, retención → power.minute_days,
//     hosts_permitidos → core.allowed_hosts (se suman a los que haya).
//   - tuya.json: el enchufe principal pasa a "server" (asociado al equipo server) y cada uno de
//     "otros" a su id de siempre (el de sus tablas); las local_key van a secrets.json.
//   - data/consumo.db: minute/hour → device "server"; minute_<id>/hour_<id> → device <id>.
//
// Es idempotente: los enchufes se reemplazan por id y las filas que ya existen no se tocan.

// ImportStats resume lo importado, sin datos sensibles (ni IPs ni claves).
type ImportStats struct {
	Plugs     []string         // ids de los enchufes
	Keys      int              // local_key guardadas
	Rows      map[string]int64 // filas nuevas por tabla destino y device ("power_minute/server")
	Settings  []string         // settings escritos
	ListenIPs int              // IPs extra donde escuchaba (van en --listen, no son un setting)
}

type oldTuya struct {
	DeviceID string    `json:"device_id"`
	LocalKey string    `json:"local_key"`
	IP       string    `json:"ip"`
	Version  string    `json:"version"`
	ID       string    `json:"id"`
	Nombre   string    `json:"nombre"`
	Otros    []oldTuya `json:"otros"`
}

func Import(db *sql.DB, st *core.Store, dir string) (ImportStats, error) {
	stats := ImportStats{Rows: map[string]int64{}}
	if err := store.Migrate(db, "power", migrations); err != nil {
		return stats, err
	}
	if err := importConfig(st, filepath.Join(dir, "config.json"), &stats); err != nil {
		return stats, err
	}
	devices, err := importTuya(st, filepath.Join(dir, "tuya.json"), &stats)
	if err != nil {
		return stats, err
	}
	dbPath := filepath.Join(dir, "data", "consumo.db")
	if _, err := os.Stat(dbPath); err != nil {
		return stats, fmt.Errorf("no está %s: %w", dbPath, err)
	}
	return stats, importData(db, dbPath, devices, &stats)
}

func importConfig(st *core.Store, path string, stats *ImportStats) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	var c struct {
		IntervaloSeg  int      `json:"intervalo_seg"`
		RetencionDias int      `json:"retencion_minutos_dias"`
		Hosts         []string `json:"hosts_permitidos"`
		Escuchar      []string `json:"escuchar"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return fmt.Errorf("config.json: %w", err)
	}
	set := func(key string, v any) error {
		stats.Settings = append(stats.Settings, key)
		return store.Put(st, key, v)
	}
	if c.IntervaloSeg > 0 {
		if err := set("power.interval", c.IntervaloSeg); err != nil {
			return err
		}
	}
	if c.RetencionDias > 0 {
		if err := set("power.minute_days", c.RetencionDias); err != nil {
			return err
		}
	}
	if len(c.Hosts) > 0 {
		hosts := store.List(st, "core.allowed_hosts")
		for _, h := range c.Hosts {
			if h = strings.TrimSpace(h); h != "" && !slices.Contains(hosts, h) {
				hosts = append(hosts, h)
			}
		}
		if err := set("core.allowed_hosts", hosts); err != nil {
			return err
		}
	}
	for _, ip := range c.Escuchar {
		if ip != "" && ip != "127.0.0.1" {
			stats.ListenIPs++
		}
	}
	return nil
}

// importTuya devuelve, por sufijo de tabla de consumo-pc ("" = el principal), el device nuevo.
func importTuya(st *core.Store, path string, stats *ImportStats) (map[string]string, error) {
	devices := map[string]string{"": "server"}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return devices, nil
	} else if err != nil {
		return nil, err
	}
	var t oldTuya
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, fmt.Errorf("tuya.json inválido")
	}
	raw, _ := st.Get("power.plugs")
	var plugs []Plug
	json.Unmarshal(raw, &plugs)
	put := func(p Plug, key string) error {
		if p.Version != "3.4" {
			p.Version = "3.5"
		}
		if i := slices.IndexFunc(plugs, func(x Plug) bool { return x.ID == p.ID }); i >= 0 {
			if p.HostID == "" {
				p.HostID = plugs[i].HostID // no pisar una asociación hecha desde la UI
			}
			plugs[i] = p
		} else {
			plugs = append(plugs, p)
		}
		stats.Plugs = append(stats.Plugs, p.ID)
		if key != "" {
			stats.Keys++
			return st.SetSecret(keySecret(p.ID), key)
		}
		return nil
	}
	if t.DeviceID != "" {
		if err := put(Plug{ID: "server", Name: "Server", DeviceID: t.DeviceID, IP: t.IP, Version: t.Version, HostID: "server"}, t.LocalKey); err != nil {
			return nil, err
		}
	}
	for _, o := range t.Otros {
		id := slug(o.ID)
		if id == "" {
			id = slug(o.Nombre)
		}
		if id == "" || id == "server" {
			continue
		}
		name := o.Nombre
		if name == "" {
			name = id
		}
		if err := put(Plug{ID: id, Name: name, DeviceID: o.DeviceID, IP: o.IP, Version: o.Version}, o.LocalKey); err != nil {
			return nil, err
		}
		devices["_"+id] = id
	}
	return devices, store.Put(st, "power.plugs", plugs)
}

func importData(db *sql.DB, path string, devices map[string]string, stats *ImportStats) error {
	old, err := store.OpenReadOnly(path)
	if err != nil {
		return fmt.Errorf("abrir %s: %w", path, err)
	}
	defer old.Close()
	var check string
	if err := old.QueryRow(`PRAGMA quick_check`).Scan(&check); err != nil || check != "ok" {
		return fmt.Errorf("la base de consumo-pc no pasa quick_check (%v %s)", err, check)
	}
	rows, err := old.Query(`SELECT name FROM sqlite_schema WHERE type='table' AND (name IN ('minute','hour') OR name LIKE 'minute\_%' ESCAPE '\' OR name LIKE 'hour\_%' ESCAPE '\')`)
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		tables = append(tables, n)
	}
	rows.Close()
	for _, t := range tables {
		kind, suffix := "minute", strings.TrimPrefix(t, "minute")
		if strings.HasPrefix(t, "hour") {
			kind, suffix = "hour", strings.TrimPrefix(t, "hour")
		}
		dev, ok := devices[suffix]
		if !ok {
			dev = strings.TrimPrefix(suffix, "_") // tabla de un enchufe que ya no está en tuya.json
		}
		n, err := copyTable(old, db, t, "power_"+kind, dev, suffix != "")
		if err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
		stats.Rows["power_"+kind+"/"+dev] += n
	}
	return nil
}

// copyTable pasa las filas de una tabla de consumo-pc. Los equipos medidos solo por su enchufe
// no tienen CPU ni GPU: esas columnas quedan NULL.
func copyTable(old, db *sql.DB, from, to, device string, plugOnly bool) (int64, error) {
	rows, err := old.Query(`SELECT ts, n, wall_w, cpu_w, gpu_w, wh FROM "` + from + `" ORDER BY ts`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	ins, err := tx.Prepare(`INSERT INTO ` + to + `(device, ts, n, w, cpu_w, gpu_w, wh) VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(device, ts) DO NOTHING`)
	if err != nil {
		return 0, err
	}
	defer ins.Close()
	var total int64
	for rows.Next() {
		var ts, n int64
		var w, cpu, gpu, wh sql.NullFloat64
		if err := rows.Scan(&ts, &n, &w, &cpu, &gpu, &wh); err != nil {
			return 0, err
		}
		var c, g any
		if !plugOnly {
			c, g = nullable(cpu), nullable(gpu)
		}
		res, err := ins.Exec(device, ts, n, nullable(w), c, g, wh.Float64)
		if err != nil {
			return 0, err
		}
		k, _ := res.RowsAffected()
		total += k
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	return total, tx.Commit()
}

func nullable(f sql.NullFloat64) any {
	if f.Valid {
		return f.Float64
	}
	return nil
}
