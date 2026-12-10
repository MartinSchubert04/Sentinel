package hosts

// Migración del histórico de equipo desde consumo-pc (sentinel import-consumo):
// data/consumo.db guarda en minute/hour, para la PC donde corría, CPU %, RAM %, GPU (uso y
// temperatura), potencia de CPU y GPU, y bytes de red del período. Pasan a hosts_minute y
// hosts_hour del equipo que se indique. Las tablas minute_<id>/hour_<id> son de enchufes de
// otros equipos (sin CPU): de esas se ocupa power.Import.
//
// Lo que Sentinel ya midió gana: solo se insertan los períodos que no están. Los minutos más
// viejos que hosts.minute_days los borra la próxima limpieza; las horas se guardan siempre.

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/MartinSchubert04/sentinel/internal/store"
)

// ImportConsumo copia minute y hour de la base de consumo-pc en path al equipo host.
// ramTotal (bytes) convierte el % de RAM a bytes usados; en 0 la RAM queda sin dato.
// Devuelve las filas nuevas por tabla.
func ImportConsumo(db *sql.DB, path, host string, ramTotal uint64) (map[string]int64, error) {
	if err := store.Migrate(db, "hosts", migrations); err != nil {
		return nil, err
	}
	old, err := store.OpenReadOnly(path)
	if err != nil {
		return nil, fmt.Errorf("abrir %s: %w", path, err)
	}
	defer old.Close()
	out := map[string]int64{}
	for _, t := range []struct {
		from, to string
		secs     float64
	}{{"minute", "hosts_minute", 60}, {"hour", "hosts_hour", 3600}} {
		n, err := importHostTable(old, db, t.from, t.to, host, t.secs, ramTotal)
		if err != nil {
			return out, fmt.Errorf("%s: %w", t.from, err)
		}
		out[t.to+"/"+host] = n
	}
	return out, nil
}

func importHostTable(old, db *sql.DB, from, to, host string, secs float64, ramTotal uint64) (int64, error) {
	rows, err := old.Query(`SELECT ts, n, cpu, ram, gpu, gpu_temp, cpu_w, gpu_w, rx, tx FROM "` + from + `" ORDER BY ts`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	ins, err := tx.Prepare(`INSERT OR IGNORE INTO ` + to + `(host, ts, n, ` + strings.Join(cols, ", ") + `)
		VALUES(?,?,?` + strings.Repeat(",?", ncols) + `)`)
	if err != nil {
		return 0, err
	}
	defer ins.Close()
	idx := map[string]int{}
	for i, c := range cols {
		idx[c] = i
	}
	var total int64
	for rows.Next() {
		var ts, n int64
		var cpu, ram, gpu, gtemp, cpuW, gpuW, rx, tx sql.NullFloat64
		if err := rows.Scan(&ts, &n, &cpu, &ram, &gpu, &gtemp, &cpuW, &gpuW, &rx, &tx); err != nil {
			return total, err
		}
		v := make([]any, ncols)
		set := func(col string, x sql.NullFloat64, f func(float64) float64) {
			if x.Valid {
				v[idx[col]] = f(x.Float64)
			}
		}
		same := func(x float64) float64 { return x }
		perSec := func(x float64) float64 { return x / secs }
		set("cpu", cpu, same)
		set("cpu_w", cpuW, same)
		set("net_rx", rx, perSec)
		set("net_tx", tx, perSec)
		// consumo-pc anotaba 0 cuando no había GPU o no se pudo leer: eso no es un dato.
		if gpu.Valid && (gpu.Float64 > 0 || gtemp.Float64 > 0 || gpuW.Float64 > 0) {
			set("gpu_util", gpu, same)
			set("gpu_temp", gtemp, same)
			set("gpu_w", gpuW, same)
		}
		if ramTotal > 0 && ram.Valid && ram.Float64 > 0 {
			v[idx["ram_used"]] = ram.Float64 / 100 * float64(ramTotal)
			v[idx["ram_total"]] = float64(ramTotal)
		}
		res, err := ins.Exec(append([]any{host, ts, n}, v...)...)
		if err != nil {
			return total, err
		}
		k, _ := res.RowsAffected()
		total += k
	}
	if err := rows.Err(); err != nil {
		return total, err
	}
	return total, tx.Commit()
}
