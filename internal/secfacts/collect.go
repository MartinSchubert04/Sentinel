package secfacts

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Options dice qué más mirar además de lo del sistema.
type Options struct {
	// SecretsFile: el secrets.json de Sentinel (solo en el server), para revisar sus permisos.
	SecretsFile string
}

// Collect junta los hechos de seguridad de este equipo. Tarda unos segundos (apt list, ss,
// PowerShell en Windows): se llama cada security.every o a pedido, nunca en cada push.
func Collect(ctx context.Context, opts Options) *core.SecurityFacts {
	f := &core.SecurityFacts{TS: time.Now().Unix(), OS: runtime.GOOS, Errors: map[string]string{}}
	collectOS(ctx, f)
	f.Files = append(f.Files, fileChecks(opts, f.Docker)...)
	if len(f.Errors) == 0 {
		f.Errors = nil
	}
	return f
}

// run corre un comando que solo mira, con tiempo límite y en inglés (para que la salida se
// pueda leer).
func run(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	c, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(c, name, args...)
	cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C")
	return cmd.Output()
}

// fileChecks revisa los permisos (nunca el contenido) del secrets.json de Sentinel y de los
// .env de los proyectos de compose que corren en este equipo.
func fileChecks(opts Options, d *core.DockerFacts) []core.FilePerm {
	var out []core.FilePerm
	add := func(p, kind string) {
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			return
		}
		out = append(out, permOf(p, kind, st.Mode()))
	}
	if opts.SecretsFile != "" {
		add(opts.SecretsFile, "secrets")
	}
	if d != nil {
		var dirs []string
		for _, c := range d.Containers {
			if c.WorkingDir != "" && !slices.Contains(dirs, c.WorkingDir) {
				dirs = append(dirs, c.WorkingDir)
			}
		}
		slices.Sort(dirs)
		for _, dir := range dirs {
			names, _ := filepath.Glob(filepath.Join(dir, "*.env"))
			names = append([]string{filepath.Join(dir, ".env")}, names...)
			for _, n := range names {
				add(n, "env")
			}
		}
	}
	return out
}

// permOf arma el FilePerm de un archivo con sus permisos.
func permOf(p, kind string, mode fs.FileMode) core.FilePerm {
	perm := mode.Perm()
	return core.FilePerm{Path: p, Kind: kind, Mode: "0" + octal(uint32(perm)), Other: perm&0o004 != 0, Group: perm&0o040 != 0}
}

func octal(v uint32) string {
	const d = "01234567"
	s := []byte{d[v>>6&7], d[v>>3&7], d[v&7]}
	return string(s)
}

// errText es un error corto para mostrar.
func errText(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		s := string(ee.Stderr)
		if len(s) > 200 {
			s = s[:200]
		}
		return err.Error() + ": " + s
	}
	return err.Error()
}
