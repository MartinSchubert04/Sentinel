package billing

import (
	"net/http"
	"strings"
	"testing"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// TestHASensors: los sensores de la tarifa que billing suma al package de Home Assistant
// apuntan a rutas que existen y usan la moneda configurada.
func TestHASensors(t *testing.T) {
	m := testModule(t)
	if core.Hooks.HAExtra == nil {
		t.Fatal("New tiene que registrar core.Hooks.HAExtra")
	}
	m.env.Settings.Set("billing.currency", []byte(`"USD"`))
	blocks := m.haSensors()
	mux := http.NewServeMux()
	m.Routes(mux)
	n := 0
	for _, b := range blocks {
		// Sin facturas las dos rutas responden 404 (los sensores quedan sin valor), no "no existe".
		if c := do(t, mux, "GET", b.Path, nil).Code; c != http.StatusNotFound {
			t.Errorf("%s: %d", b.Path, c)
		}
		for _, s := range b.Sensors {
			n++
			if !strings.HasPrefix(s.UniqueID, "sentinel_billing_") || !strings.HasSuffix(s.Value, "| default(none) }}") {
				t.Errorf("sensor %+v", s)
			}
			if s.DeviceClass == "monetary" && (s.Unit != "USD" || s.StateClass != "total") {
				t.Errorf("monetary: %+v", s)
			}
		}
	}
	if n != 3 || blocks[0].Sensors[0].Unit != "USD/kWh" {
		t.Errorf("sensores: %+v", blocks)
	}
}
