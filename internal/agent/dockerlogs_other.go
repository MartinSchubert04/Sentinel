//go:build !linux

package agent

import "github.com/MartinSchubert04/sentinel/internal/core"

// dockerLogs fuera de Linux no lee nada (Docker Desktop en Windows queda para más adelante).
type dockerLogs struct{}

func newDockerLogs(string) *dockerLogs                             { return &dockerLogs{} }
func (*dockerLogs) start()                                         {}
func (*dockerLogs) stop()                                          {}
func (*dockerLogs) available() bool                                { return false }
func (*dockerLogs) drain(dst []core.LogLine, _ int) []core.LogLine { return dst }
