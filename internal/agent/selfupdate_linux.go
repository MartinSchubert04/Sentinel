package agent

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// systemdDir es donde se instalan las units (se cambia en tests).
var systemdDir = "/etc/systemd/system"

// ensureUpdateUnits instala o pone al día sentinel-agent-update.path y .service y deja el
// .path habilitado. Solo como root y si el agente está instalado como servicio
// (sentinel-agent.service en systemdDir); si no, no hace nada. changed=true si escribió algo.
func ensureUpdateUnits(out io.Writer) (changed bool, err error) {
	if os.Geteuid() != 0 {
		return false, nil
	}
	if _, err := os.Stat(filepath.Join(systemdDir, "sentinel-agent.service")); err != nil {
		return false, nil
	}
	changed, err = writeUnits(systemdDir)
	if err != nil {
		return changed, err
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return changed, nil
	}
	if changed {
		if b, err := exec.Command("systemctl", "daemon-reload").CombinedOutput(); err != nil {
			return changed, fmt.Errorf("systemctl daemon-reload: %v: %s", err, b)
		}
	}
	if b, err := exec.Command("systemctl", "enable", "--now", updatePathUnit).CombinedOutput(); err != nil {
		return changed, fmt.Errorf("systemctl enable %s: %v: %s", updatePathUnit, err, b)
	}
	if changed {
		fmt.Fprintln(out, "Auto-update instalado: el agente se puede actualizar desde la UI.")
	}
	return changed, nil
}

// writeUnits escribe en dir las units que falten o hayan cambiado.
func writeUnits(dir string) (bool, error) {
	changed := false
	for name, content := range updateUnits {
		path := filepath.Join(dir, name)
		if b, err := os.ReadFile(path); err == nil && bytes.Equal(b, []byte(content)) {
			continue
		}
		tmp := path + ".new"
		if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
			return changed, err
		}
		if err := os.Rename(tmp, path); err != nil {
			os.Remove(tmp)
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

// selfUpdateCapable: corre bajo systemd con StateDirectory y la unit .path está habilitada.
func selfUpdateCapable() bool {
	if os.Getenv("STATE_DIRECTORY") == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(systemdDir, "paths.target.wants", updatePathUnit))
	return err == nil
}

// platformSelfUpdate deja el pedido en el StateDirectory: lo atiende
// sentinel-agent-update.service como root (request.go). Vuelve enseguida.
func platformSelfUpdate(version string) error {
	dir := os.Getenv("STATE_DIRECTORY")
	if dir == "" {
		return errors.New("el agente no corre con StateDirectory de systemd")
	}
	os.Remove(filepath.Join(dir, resultFile)) // que no quede el resultado de un pedido anterior
	f, err := os.CreateTemp(dir, ".update-request-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_, err = f.WriteString(version + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, filepath.Join(dir, requestFile))
	}
	if err != nil {
		os.Remove(name)
		return fmt.Errorf("dejar el pedido de actualización: %w", err)
	}
	return nil
}

// platformUpdateResult: el error que dejó el updater para el pedido de version, si falló.
func platformUpdateResult(version string, since time.Time) string {
	dir := os.Getenv("STATE_DIRECTORY")
	if dir == "" {
		return ""
	}
	return readResult(dir, version, since)
}

// manualUpdateHint es lo que hay que correr a mano si no hay auto-update.
const manualUpdateHint = "sudo sentinel agent update"
