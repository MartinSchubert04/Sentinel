//go:build !linux

package agent

import (
	"errors"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// logTail fuera de Linux todavía no existe.
// TODO(windows): leer el Event Log (EvtSubscribe/EvtNext de wevtapi.dll, canales System y
// Application, nivel ≤ advertencia) con un bookmark para seguir desde donde quedó.
type logTail struct{}

func newLogTail(string) *logTail                                { return &logTail{} }
func (*logTail) running() bool                                  { return false }
func (*logTail) full() <-chan struct{}                          { return nil }
func (*logTail) start() error                                   { return errors.New("logs: todavía no implementado en este sistema") }
func (*logTail) stop()                                          {}
func (*logTail) drain(dst []core.LogLine, _ int) []core.LogLine { return dst }
func (*logTail) commit()                                        {}
func (*logTail) save(bool)                                      {}
