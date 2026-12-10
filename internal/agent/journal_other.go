//go:build !linux && !windows

package agent

import (
	"errors"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// logTail fuera de Linux y Windows (macOS, BSD) no lee nada.
type logTail struct{}

func newLogTail(string) *logTail                                { return &logTail{} }
func (*logTail) running() bool                                  { return true }
func (*logTail) full() <-chan struct{}                          { return nil }
func (*logTail) start() error                                   { return errors.New("logs: todavía no implementado en este sistema") }
func (*logTail) stop()                                          {}
func (*logTail) drain(dst []core.LogLine, _ int) []core.LogLine { return dst }
func (*logTail) commit()                                        {}
func (*logTail) save(bool)                                      {}
