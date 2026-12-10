package agent

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// En Windows el servicio corre como LocalSystem: el agente mismo baja la versión pedida, la
// verifica, renombra el .exe en uso a .old, pone el nuevo y lanza un proceso aparte
// (`sentinel agent restart`, el binario nuevo) que reinicia el servicio. Si el proceso no
// llega a reiniciarlo, el servicio sigue con el binario viejo en memoria y el server marca el
// pedido como fallido por timeout.

func ensureUpdateUnits(io.Writer) (bool, error) { return false, nil }

// selfUpdateCapable: corre como servicio, con un token elevado (LocalSystem o un
// administrador) y puede escribir en la carpeta del .exe.
func selfUpdateCapable() bool {
	if is, err := svc.IsWindowsService(); err != nil || !is {
		return false
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	f, err := os.CreateTemp(filepath.Dir(exe), ".probe-*")
	if err != nil {
		return false
	}
	f.Close()
	os.Remove(f.Name())
	return true
}

func platformSelfUpdate(version string) error {
	tag, err := doUpdate(updateOpts{version: version, noRestart: true, out: os.Stderr})
	if err != nil || tag == "" {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "agent", "restart")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("lanzar el reinicio del servicio: %w", err)
	}
	cmd.Process.Release()
	return nil
}

func platformUpdateResult(string, time.Time) string { return "" }

const manualUpdateHint = `& "$env:ProgramFiles\Sentinel\sentinel.exe" agent update`
