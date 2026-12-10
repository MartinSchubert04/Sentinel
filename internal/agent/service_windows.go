package agent

import (
	"context"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// Servicio nativo de Windows (golang.org/x/sys/windows/svc). El servicio lo crea, actualiza
// y quita deploy/install-agent.ps1: corre como LocalSystem, arranca con la PC sin iniciar
// sesión y el administrador de servicios lo reinicia si se cae.

const serviceName = "SentinelAgent"

type service struct{ run func(context.Context) }

func (s service) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.run(ctx)
	}()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending, WaitHint: 5000}
				cancel()
				<-done
				return false, 0
			}
		case <-done: // el loop terminó solo (no debería): el administrador lo reinicia
			cancel()
			return false, 1
		}
	}
}

// runAsService corre run bajo el administrador de servicios y vuelve cuando el servicio se
// detiene. Devuelve false enseguida si el proceso no fue lanzado como servicio (consola).
// Como servicio no hay consola: stderr (los avisos del agente y de sysinfo, y un panic) va
// a agent.log en la carpeta de estado, que se vacía al arrancar si pasa de 1 MB.
func runAsService(run func(context.Context)) bool {
	if is, err := svc.IsWindowsService(); err != nil || !is {
		return false
	}
	if dir := stateDir(); dir != "" {
		name := filepath.Join(dir, "agent.log")
		flag := os.O_CREATE | os.O_WRONLY | os.O_APPEND
		if st, err := os.Stat(name); err == nil && st.Size() > 1<<20 {
			flag |= os.O_TRUNC
		}
		if f, err := os.OpenFile(name, flag, 0o600); err == nil {
			os.Stderr = f
			windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd()))
		}
	}
	if err := svc.Run(serviceName, service{run}); err != nil {
		logf("servicio: %v", err)
	}
	return true
}

// stateDir es la carpeta del marcador del Event Log y del log del servicio:
// %ProgramData%\Sentinel (la crea el instalador, solo SYSTEM y Administradores) o, si no se
// puede escribir ahí (el agente corrido a mano sin ser administrador), la de configuración
// del usuario.
func stateDir() string {
	if d := os.Getenv("STATE_DIRECTORY"); d != "" {
		return d
	}
	var dirs []string
	if pd := os.Getenv("ProgramData"); pd != "" {
		dirs = append(dirs, filepath.Join(pd, "Sentinel"))
	}
	if cd, err := os.UserConfigDir(); err == nil {
		dirs = append(dirs, filepath.Join(cd, "Sentinel"))
	}
	for _, d := range dirs {
		if os.MkdirAll(d, 0o700) != nil {
			continue
		}
		if f, err := os.CreateTemp(d, "probe-*"); err == nil {
			f.Close()
			os.Remove(f.Name())
			return d
		}
	}
	return ""
}
