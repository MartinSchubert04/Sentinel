package hosts

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

func (m *Module) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/hosts", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.list())
	})
	mux.HandleFunc("GET /api/hosts/agents", func(w http.ResponseWriter, r *http.Request) {
		a, err := m.agents()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, a)
	})
	mux.HandleFunc("POST /api/hosts/agents", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ ID, Name, Kind string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil {
			writeErr(w, http.StatusBadRequest, "hace falta {id, name}")
			return
		}
		a, err := m.createAgent(in.ID, in.Name, in.Kind)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, a)
	})
	mux.HandleFunc("DELETE /api/hosts/agents/{id}", func(w http.ResponseWriter, r *http.Request) {
		ok, err := m.deleteAgent(r.PathValue("id"))
		switch {
		case err != nil:
			writeErr(w, http.StatusInternalServerError, err.Error())
		case !ok:
			writeErr(w, http.StatusNotFound, "no existe ese agente")
		default:
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}
	})
	mux.HandleFunc("GET /api/hosts/{id}", m.handleHost)
	mux.HandleFunc("GET /api/hosts/{id}/ha", m.handleHA)
	mux.HandleFunc("GET /api/hosts/{id}/ha-package.yaml", m.handleHAPackage)
	mux.HandleFunc("GET /api/hosts/{id}/history", func(w http.ResponseWriter, r *http.Request) {
		rng := r.URL.Query().Get("range")
		pts, err := m.history(r.Context(), r.PathValue("id"), rng)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if rng == "" {
			rng = "24h"
		}
		writeJSON(w, http.StatusOK, map[string]any{"range": rng, "points": pts})
	})
	mux.HandleFunc("POST /api/hosts/push", m.handlePush)
	m.firmwareRoutes(mux)
	mux.HandleFunc("POST /api/hosts/{id}/agent-update", func(w http.ResponseWriter, r *http.Request) {
		s, err := m.requestUpdate(r.PathValue("id"))
		var eu errUpdate
		switch {
		case errors.As(err, &eu):
			writeErr(w, eu.code, eu.msg)
		case err != nil:
			writeErr(w, http.StatusInternalServerError, err.Error())
		default:
			writeJSON(w, http.StatusAccepted, s)
		}
	})
}

func (m *Module) handleHost(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	now := m.now()
	m.mu.Lock()
	h := m.hosts[id]
	if h == nil {
		m.mu.Unlock()
		writeErr(w, http.StatusNotFound, "host desconocido")
		return
	}
	s, det, dts := m.summaryLocked(h, now), h.detail, h.detailTS
	m.mu.Unlock()
	// El detalle puede ser viejo: la UI se suscribe a hosts.detail.<id> para tenerlo al día.
	writeJSON(w, http.StatusOK, map[string]any{"host": s, "detail": det, "detail_ts": dts,
		"temp_warn": store.Int(m.env.Settings, "hosts.temp_warn", 80)})
}

// handlePush recibe a un agente remoto: el token dice qué equipo es.
func (m *Module) handlePush(w http.ResponseWriter, r *http.Request) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	id, found := m.tokenFor(strings.TrimSpace(tok), kindAgent)
	if !ok || !found {
		writeErr(w, http.StatusUnauthorized, "token inválido")
		return
	}
	var body io.Reader = http.MaxBytesReader(w, r.Body, 8<<20)
	if r.Header.Get("Content-Encoding") == "gzip" {
		gz, err := gzip.NewReader(body)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "gzip inválido")
			return
		}
		defer gz.Close()
		body = io.LimitReader(gz, 32<<20)
	}
	var p core.AgentPayload
	if err := json.NewDecoder(body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	p.ID = id // el id es el del token, diga lo que diga el cuerpo
	writeJSON(w, http.StatusOK, m.acceptFrom(p, remoteIP(r)))
}

// remoteIP es la IP del agente. Si el push entró por un proxy local (tailscale serve), la
// real viene en X-Forwarded-For; de otro origen ese header no se cree.
func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.IsLoopback() {
		if f := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0]); net.ParseIP(f) != nil {
			return net.ParseIP(f).String()
		}
		return ""
	}
	if ip == nil {
		return ""
	}
	return ip.String()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
