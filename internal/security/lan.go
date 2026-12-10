package security

import (
	"context"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Escaneo de puertos de toda la LAN, solo a pedido: nmap -F de a un equipo (el mismo escaneo
// del botón de Red, que corre uno por vez), con una pausa entre equipos para no cargar la red.
// Al terminar, Red publica la lista con los puertos nuevos y ahí se analiza la red de nuevo.

var lanPause = 2 * time.Second

// StartLAN pide el escaneo de la LAN (POST /api/security/scan con lan_ports).
func (m *Module) StartLAN() error {
	if core.Hooks.NetScanPorts == nil {
		return errNoNmap
	}
	if _, err := m.lookPath("nmap"); err != nil {
		return errNoNmap
	}
	select {
	case m.lanCh <- struct{}{}:
	default:
	}
	return nil
}

func (m *Module) lanScan(ctx context.Context) {
	scanPorts := core.Hooks.NetScanPorts
	m.mu.Lock()
	if m.lan.Running || scanPorts == nil {
		m.mu.Unlock()
		return
	}
	var ids []string
	for _, d := range m.devices {
		if d.Net == "lan" && d.Online && d.IP != "" && !d.Self {
			ids = append(ids, d.ID)
		}
	}
	m.lan = LANScan{Running: true, Total: len(ids), Started: m.now().UnixMilli()}
	m.mu.Unlock()
	m.publish(true)
	m.log("info", "escaneo de puertos de la LAN", "equipos", len(ids))
	var firstErr string
	for i, id := range ids {
		if ctx.Err() != nil {
			break
		}
		// Si alguien está escaneando un equipo desde Red, se espera a que termine.
		var err error
		for try := 0; try < 30; try++ {
			c, cancel := context.WithTimeout(ctx, 3*time.Minute)
			err = scanPorts(c, id)
			cancel()
			if err == nil || !strings.Contains(err.Error(), "ya hay un escaneo") {
				break
			}
			sleep(ctx, 5*time.Second)
		}
		if err != nil {
			if firstErr == "" {
				firstErr = err.Error()
			}
			if strings.Contains(err.Error(), "nmap no está") {
				break
			}
		}
		m.mu.Lock()
		m.lan.Done = i + 1
		m.mu.Unlock()
		m.publish(false)
		sleep(ctx, lanPause)
	}
	m.mu.Lock()
	m.lan.Running, m.lan.Ended, m.lan.Error = false, m.now().UnixMilli(), firstErr
	m.netDirty = true // con la próxima lista de Red (cada 30 s) se analiza la red
	m.mu.Unlock()
	m.publish(true)
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
