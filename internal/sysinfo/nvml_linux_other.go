//go:build linux && !amd64

package sysinfo

import "github.com/MartinSchubert04/sentinel/internal/core"

// Sin NVML fuera de amd64 (ver nvml_linux_amd64.go).
type gpuDev struct{}

func gpuOpen() *gpuDev                     { return nil }
func (*gpuDev) read(*core.GPUMetrics) bool { return false }
func (*gpuDev) close()                     {}
