package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

func TestMarks(t *testing.T) {
	m := parseMarks("System 12\nApplication 7\nbasura\nOtro x\n")
	if m["System"] != 12 || m["Application"] != 7 || len(m) != 2 {
		t.Errorf("parseMarks: %v", m)
	}
	if s := formatMarks(m); s != "System 12\nApplication 7\n" {
		t.Errorf("formatMarks: %q", s)
	}
	if eventLevel(1) != "crit" || eventLevel(3) != "warn" || eventLevel(4) != "info" {
		t.Error("eventLevel")
	}
}

// Sobre el Event Log real: lee las advertencias y errores de la última hora (si hay), guarda
// el marcador y, al volver a arrancar, sigue desde ahí sin repetir.
func TestEventLogReal(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STATE_DIRECTORY", dir)
	tail := newLogTail("pc")
	if err := tail.start(); err != nil {
		t.Fatal(err)
	}
	var lines []core.LogLine
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		lines = tail.drain(lines, 10000)
		time.Sleep(200 * time.Millisecond)
	}
	if !tail.running() {
		t.Error("el lector terminó solo")
	}
	t.Logf("%d líneas de la última hora", len(lines))
	for i, l := range lines {
		if l.Source != "eventlog" || l.Host != "pc" || l.Unit == "" || l.Msg == "" || l.TS == 0 || l.Fields["channel"] == "" {
			t.Errorf("línea incompleta: %+v", l)
		}
		if l.Level != "warn" && l.Level != "error" && l.Level != "crit" {
			t.Errorf("nivel %q", l.Level)
		}
		if i < 3 {
			t.Logf("%s %s %s/%s: %.100s", time.UnixMilli(l.TS).Format(time.TimeOnly), l.Level, l.Fields["channel"], l.Unit, l.Msg)
		}
	}
	tail.commit()
	tail.stop()
	if tail.running() {
		t.Error("sigue corriendo después de stop")
	}
	if len(lines) == 0 {
		t.Skip("sin advertencias en la última hora: no se puede probar el marcador")
	}
	b, err := os.ReadFile(filepath.Join(dir, "eventlog.marks"))
	if err != nil || len(b) == 0 {
		t.Fatalf("marcador: %q %v", b, err)
	}
	t.Logf("marcador: %q", b)
	again := newLogTail("pc")
	if err := again.start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	more := again.drain(nil, 10000)
	again.stop()
	for _, l := range more {
		for _, old := range lines {
			if l.TS == old.TS && l.Msg == old.Msg && l.Unit == old.Unit {
				t.Errorf("repitió una línea ya confirmada: %+v", l)
			}
		}
	}
}
