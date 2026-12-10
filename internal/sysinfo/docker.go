package sysinfo

import (
	"bytes"
	"encoding/json"
	"strings"
)

// dockerInfo es lo que se usa de GET /containers/json.
type dockerInfo struct {
	ID, Name, Image, State, Health string
	HostNet                        bool // red del host: su /proc/<pid>/net/dev es el del equipo
}

// parseDockerList lee la respuesta de GET /containers/json.
func parseDockerList(body []byte) ([]dockerInfo, bool) {
	var raw []struct {
		ID         string `json:"Id"`
		Names      []string
		Image      string
		State      string
		Status     string
		HostConfig struct{ NetworkMode string }
	}
	if json.Unmarshal(body, &raw) != nil {
		return nil, false
	}
	out := make([]dockerInfo, 0, len(raw))
	for _, c := range raw {
		name := c.ID
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		out = append(out, dockerInfo{
			ID: c.ID, Name: name, Image: c.Image, State: c.State,
			Health: healthFromStatus(c.Status), HostNet: c.HostConfig.NetworkMode == "host",
		})
	}
	return out, true
}

// splitHTTP separa una respuesta HTTP/1.0 (sin chunked) en código y cuerpo.
func splitHTTP(resp []byte) (code int, body []byte) {
	i := bytes.Index(resp, []byte("\r\n\r\n"))
	if i < 0 || len(resp) < 12 || !bytes.HasPrefix(resp, []byte("HTTP/1.")) {
		return 0, nil
	}
	return int(atou(resp[9:12])), resp[i+4:]
}
