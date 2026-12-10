//go:build !linux && !windows

package secfacts

import (
	"context"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// collectOS: en otros sistemas no se mira nada (Sentinel corre en Linux y Windows).
func collectOS(ctx context.Context, f *core.SecurityFacts) {
	f.Errors["os"] = "este sistema no tiene chequeos de seguridad"
}
