package secfacts

import (
	"context"
	"encoding/json"
	"os"
	"testing"
)

// TestCollectLocal junta los hechos de este equipo de verdad (solo lectura). Se saltea salvo
// con SENTINEL_TEST_SECFACTS=1: depende del sistema y tarda unos segundos.
func TestCollectLocal(t *testing.T) {
	if os.Getenv("SENTINEL_TEST_SECFACTS") == "" {
		t.Skip("SENTINEL_TEST_SECFACTS no está")
	}
	f := Collect(context.Background(), Options{})
	b, _ := json.MarshalIndent(f, "", "  ")
	t.Logf("%s", b)
}
