package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteUnits(t *testing.T) {
	dir := t.TempDir()
	changed, err := writeUnits(dir)
	if err != nil || !changed {
		t.Fatalf("primera vez: %v %v", changed, err)
	}
	for name, content := range updateUnits {
		if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != content {
			t.Errorf("%s no quedó igual", name)
		}
	}
	if changed, err := writeUnits(dir); err != nil || changed {
		t.Errorf("segunda vez no tendría que cambiar nada: %v %v", changed, err)
	}
	os.WriteFile(filepath.Join(dir, updatePathUnit), []byte("vieja"), 0o644)
	if changed, _ := writeUnits(dir); !changed {
		t.Error("no actualizó una unit cambiada")
	}

	// Capability: hace falta StateDirectory y la .path habilitada.
	orig := systemdDir
	systemdDir = dir
	defer func() { systemdDir = orig }()
	t.Setenv("STATE_DIRECTORY", t.TempDir())
	if selfUpdateCapable() {
		t.Error("sin la .path habilitada no hay auto-update")
	}
	os.MkdirAll(filepath.Join(dir, "paths.target.wants"), 0o755)
	os.Symlink(filepath.Join(dir, updatePathUnit), filepath.Join(dir, "paths.target.wants", updatePathUnit))
	if !selfUpdateCapable() {
		t.Error("con la .path habilitada hay auto-update")
	}

	// El pedido queda en el StateDirectory con la versión sola.
	if err := platformSelfUpdate("1.4.0"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(os.Getenv("STATE_DIRECTORY"), requestFile))
	if v, err := parseRequest(b); err != nil || v != "1.4.0" {
		t.Errorf("pedido %q: %v", b, err)
	}
}
