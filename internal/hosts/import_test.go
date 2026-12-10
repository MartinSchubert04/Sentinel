package hosts

import (
	"path/filepath"
	"testing"

	"github.com/MartinSchubert04/sentinel/internal/store"
)

func TestImportConsumo(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "consumo.db")
	old, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tb := range []string{"minute", "hour"} {
		if _, err := old.Exec(`CREATE TABLE ` + tb + `(ts INTEGER PRIMARY KEY, n INTEGER, cpu REAL, ram REAL,
			gpu REAL, gpu_temp REAL, cpu_w REAL, gpu_w REAL, wall_w REAL, wh REAL, rx REAL, tx REAL) WITHOUT ROWID`); err != nil {
			t.Fatal(err)
		}
	}
	old.Exec(`INSERT INTO minute VALUES(60,12,10,50,0,0,8,0,40,0.6,6000,600),(120,12,20,25,30,45,9,20,60,1,0,0)`)
	old.Exec(`INSERT INTO hour VALUES(3600,720,15,40,10,42,8,5,50,50,360000,3600)`)
	old.Close()

	db, err := store.Open(filepath.Join(dir, "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := store.Migrate(db, "hosts", migrations); err != nil {
		t.Fatal(err)
	}
	// Un minuto que Sentinel ya midió no se pisa.
	db.Exec(`INSERT INTO hosts_minute(host, ts, n, cpu) VALUES('server', 120, 6, 99)`)

	got, err := ImportConsumo(db, path, "server", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if got["hosts_minute/server"] != 1 || got["hosts_hour/server"] != 1 {
		t.Fatalf("filas %v", got)
	}
	var cpu, ram, rx float64
	var gpu, gtemp any
	db.QueryRow(`SELECT cpu, ram_used, net_rx, gpu_util, gpu_temp FROM hosts_minute WHERE host='server' AND ts=60`).Scan(&cpu, &ram, &rx, &gpu, &gtemp)
	if cpu != 10 || ram != 500 || rx != 100 || gpu != nil || gtemp != nil {
		t.Errorf("minuto 60: cpu %v ram %v rx %v gpu %v temp %v", cpu, ram, rx, gpu, gtemp)
	}
	db.QueryRow(`SELECT cpu FROM hosts_minute WHERE host='server' AND ts=120`).Scan(&cpu)
	if cpu != 99 {
		t.Errorf("se pisó el minuto medido por Sentinel: cpu %v", cpu)
	}
	var hgtemp, hrx float64
	db.QueryRow(`SELECT gpu_temp, net_rx FROM hosts_hour WHERE host='server' AND ts=3600`).Scan(&hgtemp, &hrx)
	if hgtemp != 42 || hrx != 100 {
		t.Errorf("hora: gpu_temp %v net_rx %v", hgtemp, hrx)
	}
}
