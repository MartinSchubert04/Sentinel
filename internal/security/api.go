package security

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// Routes registra las rutas del módulo.
func (m *Module) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/security/summary", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.Summary())
	})
	mux.HandleFunc("GET /api/security/findings", m.handleFindings)
	mux.HandleFunc("GET /api/security/checks", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.Checks())
	})
	mux.HandleFunc("POST /api/security/scan", m.handleScan)
	mux.HandleFunc("POST /api/security/findings/{id}/accept", m.handleAccept)
	mux.HandleFunc("POST /api/security/findings/{id}/unaccept", m.handleUnaccept)
}

var validSev = map[string]bool{"": true, sevOK: true, sevInfo: true, sevWarn: true, sevCrit: true}
var validState = map[string]bool{"": true, stOpen: true, stResolved: true, stAccepted: true}

// GET /api/security/findings?severity=&category=&host=&state=: severity es mínima.
func (m *Module) handleFindings(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fl := Filter{Severity: q.Get("severity"), Category: q.Get("category"), Host: q.Get("host"), State: q.Get("state")}
	if fl.State == "all" {
		fl.State = ""
	}
	if !validSev[fl.Severity] {
		writeErr(w, http.StatusBadRequest, "severity inválida (ok, info, warn o crit)")
		return
	}
	if !validState[fl.State] {
		writeErr(w, http.StatusBadRequest, "state inválido (open, resolved o accepted)")
		return
	}
	writeJSON(w, http.StatusOK, m.Findings(fl))
}

// POST /api/security/scan {lan_ports?, cves?}: escanear ya (202 con el resumen).
func (m *Module) handleScan(w http.ResponseWriter, r *http.Request) {
	var body struct {
		LANPorts bool `json:"lan_ports"`
		CVEs     bool `json:"cves"`
	}
	if b, _ := io.ReadAll(io.LimitReader(r.Body, 4096)); len(strings.TrimSpace(string(b))) > 0 {
		if err := json.Unmarshal(b, &body); err != nil {
			writeErr(w, http.StatusBadRequest, "JSON inválido")
			return
		}
	}
	switch {
	case body.LANPorts:
		if err := m.StartLAN(); err != nil {
			writeAPIErr(w, err)
			return
		}
	case body.CVEs:
		if err := m.StartCVE(); err != nil {
			writeAPIErr(w, err)
			return
		}
	default:
		m.Scan()
	}
	s := m.Summary()
	switch {
	case body.LANPorts:
		s.LANScan.Running = true
	case body.CVEs:
		s.CVE.Running = true
	default:
		s.Running = true
	}
	writeJSON(w, http.StatusAccepted, s)
}

func (m *Module) handleAccept(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido: mandá {\"reason\": \"...\"}")
		return
	}
	f, err := m.Accept(r.PathValue("id"), body.Reason)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (m *Module) handleUnaccept(w http.ResponseWriter, r *http.Request) {
	f, err := m.Unaccept(r.PathValue("id"))
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func writeAPIErr(w http.ResponseWriter, err error) {
	var ae *apiErr
	if errors.As(err, &ae) {
		writeErr(w, ae.status, ae.msg)
		return
	}
	writeErr(w, http.StatusInternalServerError, err.Error())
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
