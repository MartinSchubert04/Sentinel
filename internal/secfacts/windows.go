//go:build windows

package secfacts

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// collectOS lee lo de Windows con una sola corrida de PowerShell (unos segundos, cada
// security.every): puertos, firewall, Defender, reinicio pendiente y la build. Las
// actualizaciones pendientes no se cuentan: preguntarle a Windows Update tarda minutos.
func collectOS(ctx context.Context, f *core.SecurityFacts) {
	out, err := run(ctx, 90*time.Second, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-Command", WindowsScript)
	if err != nil {
		f.Errors["windows"] = "PowerShell: " + errText(err)
	} else if err := ParseWindows(out, f); err != nil {
		f.Errors["windows"] = "no se entendió la salida de PowerShell: " + err.Error()
	}
	// OpenSSH Server de Windows usa el mismo formato de sshd_config.
	cfg := filepath.Join(os.Getenv("ProgramData"), "ssh", "sshd_config")
	if _, err := os.Stat(cfg); err == nil {
		rd := SSHConfigReader{ReadFile: os.ReadFile, Glob: filepath.Glob}
		if s, ok := ParseSSHDConfig(cfg, rd); ok {
			f.SSH = s
		}
	}
}
