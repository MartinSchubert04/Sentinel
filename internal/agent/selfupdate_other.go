//go:build !linux && !windows

package agent

import (
	"errors"
	"io"
	"time"
)

// Fuera de Linux y Windows (macOS, BSD) no hay auto-update: se actualiza a mano.

func ensureUpdateUnits(io.Writer) (bool, error)     { return false, nil }
func selfUpdateCapable() bool                       { return false }
func platformUpdateResult(string, time.Time) string { return "" }
func platformSelfUpdate(string) error {
	return errors.New("auto-update no disponible en este sistema")
}

const manualUpdateHint = "sudo sentinel agent update"
