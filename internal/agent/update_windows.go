package agent

import (
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// openNoFollow: en Windows el pedido por archivo no se usa (el agente se actualiza solo);
// readRequest ya comprobó con Lstat que es un archivo común.
func openNoFollow(path string) (*os.File, error) { return os.Open(path) }

// replaceBinary pone tmp en lugar de exe. Windows no deja pisar un .exe que está corriendo
// (el servicio, o este mismo proceso) pero sí renombrarlo: el viejo queda como .old y se
// borra en la próxima actualización.
func replaceBinary(exe, tmp string) error {
	old := exe + ".old"
	os.Remove(old) // si sigue en uso no se puede: entonces falla el Rename de abajo
	if err := os.Rename(exe, old); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(tmp, exe); err != nil {
		os.Rename(old, exe) // volver atrás
		return err
	}
	return nil
}

// restartService reinicia SentinelAgent si está instalado (hace falta ser administrador).
func restartService() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("administrador de servicios (¿consola como administrador?): %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		fmt.Printf("El servicio %s no está instalado: no se reinicia nada.\n", serviceName)
		return nil
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return err
	}
	if st.State != svc.Stopped {
		if _, err := s.Control(svc.Stop); err != nil {
			return fmt.Errorf("parar %s: %w", serviceName, err)
		}
		for deadline := time.Now().Add(30 * time.Second); st.State != svc.Stopped; time.Sleep(300 * time.Millisecond) {
			if time.Now().After(deadline) {
				return fmt.Errorf("%s no se detuvo en 30 s", serviceName)
			}
			if st, err = s.Query(); err != nil {
				return err
			}
		}
	}
	if err := s.Start(); err != nil {
		return fmt.Errorf("arrancar %s: %w", serviceName, err)
	}
	fmt.Printf("Servicio %s reiniciado.\n", serviceName)
	return nil
}
