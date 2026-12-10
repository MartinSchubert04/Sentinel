//go:build !windows

package agent

import "context"

// Fuera de Windows el servicio lo maneja systemd (deploy/sentinel-agent.service).
func runAsService(func(context.Context)) bool { return false }
