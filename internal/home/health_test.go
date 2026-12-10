package home

import (
	"context"
	"testing"
	"time"
)

func TestNotifyAndServices(t *testing.T) {
	f := newFakeHA(t)
	m, _ := start(t, f, f.token)
	waitFor(t, "conectar", connected(m))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := m.Notify(ctx, "notify.mobile_app_prueba", "Sentinel", "Equipo hub desconectado", "https://sentinel.example.ts.net/#/alertas"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	calls := f.calls
	f.mu.Unlock()
	if len(calls) != 1 {
		t.Fatalf("llamadas: %v", calls)
	}
	data, _ := calls[0]["service_data"].(map[string]any)
	if data["message"] != "Equipo hub desconectado" || data["title"] != "Sentinel" {
		t.Fatalf("service_data: %v", data)
	}
	if extra, _ := data["data"].(map[string]any); extra["url"] != "https://sentinel.example.ts.net/#/alertas" {
		t.Fatalf("a la app del celular le va el link: %v", data)
	}
	if err := m.Notify(ctx, "no_existe", "", "x", ""); err == nil {
		t.Fatal("un servicio que HA no tiene es un error")
	}
	svcs, err := m.NotifyServices(ctx)
	if err != nil || len(svcs) != 2 || svcs[0] != "mobile_app_prueba" {
		t.Fatalf("servicios: %v %v", svcs, err)
	}
}

func TestNotifyWithoutHA(t *testing.T) {
	m := New(testEnv(t)).(*Module)
	if err := m.Notify(context.Background(), "mobile_app_prueba", "", "x", ""); err != errNoHA {
		t.Fatalf("sin conexión: %v", err)
	}
}

func TestHealth(t *testing.T) {
	f := newFakeHA(t)
	m, _ := start(t, f, f.token)
	waitFor(t, "conectar", connected(m))
	h := m.Health()
	if h.State != "connected" || !h.Configured {
		t.Fatalf("estado: %+v", h)
	}
	ids := map[string]bool{}
	for _, r := range h.Unavailable {
		ids[r.ID] = true
	}
	if !ids["camera.patio"] || !ids["sensor.patio_fps"] {
		t.Fatalf("no disponibles: %+v", h.Unavailable)
	}
}
