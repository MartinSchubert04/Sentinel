package server

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// tailscale lee en runtime el nombre MagicDNS y las IPs de este equipo, para aceptarlos en el
// chequeo de Host sin escribirlos en ningún lado (el nombre del tailnet no va al repo).
type tailscale struct {
	mu  sync.RWMutex
	st  tsState
	run func(ctx context.Context) ([]byte, error) // para tests
}

type tsState struct {
	Host   string   // nombre completo, sin punto final: equipo.example.ts.net
	Short  string   // equipo
	Suffix string   // example.ts.net
	IPs    []string // 100.x.y.z, fd7a:...
}

func (t *tailscale) loop(ctx context.Context) {
	for {
		t.refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Minute):
		}
	}
}

func (t *tailscale) refresh(ctx context.Context) {
	run := t.run
	if run == nil {
		run = func(ctx context.Context) ([]byte, error) {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			return exec.CommandContext(ctx, "tailscale", "status", "--json", "--peers=false").Output()
		}
	}
	out, err := run(ctx)
	if err != nil {
		return // sin tailscale: queda lo último que se supo (o nada)
	}
	var v struct {
		MagicDNSSuffix string
		Self           struct {
			DNSName      string
			HostName     string
			TailscaleIPs []string
		}
	}
	if json.Unmarshal(out, &v) != nil {
		return
	}
	st := tsState{Host: strings.TrimSuffix(strings.ToLower(v.Self.DNSName), "."), Suffix: strings.ToLower(v.MagicDNSSuffix), IPs: v.Self.TailscaleIPs}
	st.Short, _, _ = strings.Cut(st.Host, ".")
	t.mu.Lock()
	t.st = st
	t.mu.Unlock()
}

func (t *tailscale) get() tsState {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.st
}

// allows acepta el nombre corto, el MagicDNS, las IPs de Tailscale y cualquier nombre dentro
// del tailnet (los servicios de `tailscale serve --service` quedan como svc.example.ts.net).
func (t *tailscale) allows(name string) bool {
	st := t.get()
	if st.Host == "" {
		return false
	}
	if name == st.Host || name == st.Short {
		return true
	}
	if st.Suffix != "" && strings.HasSuffix(name, "."+st.Suffix) {
		return true
	}
	for _, ip := range st.IPs {
		if strings.EqualFold(ip, name) {
			return true
		}
	}
	return false
}
