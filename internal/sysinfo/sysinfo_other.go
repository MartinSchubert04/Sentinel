//go:build !linux && !windows

package sysinfo

import "github.com/MartinSchubert04/sentinel/internal/core"

// Reader vacío para los sistemas sin implementación (macOS, BSD): compila pero no mide.
type Reader struct{}

func New(Options) *Reader                   { return &Reader{} }
func (*Reader) Metrics(m *core.HostMetrics) { *m = core.HostMetrics{} }
func (*Reader) Detail() *core.HostDetail    { return &core.HostDetail{} }
func (*Reader) Close()                      {}
