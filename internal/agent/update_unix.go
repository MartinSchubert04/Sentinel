//go:build !windows

package agent

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// openNoFollow abre path para leer sin seguir un link en el último componente.
func openNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
}

// replaceBinary pone tmp en lugar de exe con un rename (atómico en el mismo sistema de
// archivos): el proceso que corre sigue con el binario viejo hasta que se reinicia.
func replaceBinary(exe, tmp string) error {
	if st, err := os.Stat(exe); err == nil {
		os.Chmod(tmp, st.Mode().Perm())
	}
	return os.Rename(tmp, exe)
}

// restartService reinicia sentinel-agent si systemd lo tiene habilitado (hace falta root).
func restartService() error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		fmt.Println("Sin systemd: reiniciá el agente a mano.")
		return nil
	}
	if exec.Command("systemctl", "is-enabled", "--quiet", "sentinel-agent").Run() != nil {
		fmt.Println("El servicio sentinel-agent no está instalado: no se reinicia nada.")
		return nil
	}
	if out, err := exec.Command("systemctl", "restart", "sentinel-agent").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl restart sentinel-agent: %v: %s", err, out)
	}
	fmt.Println("Servicio sentinel-agent reiniciado.")
	return nil
}
