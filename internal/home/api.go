package home

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// Routes registra las rutas del módulo. Todas son de solo lectura.
func (m *Module) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/home/status", m.handleStatus)
	mux.HandleFunc("GET /api/home/areas", m.handleAreas)
	mux.HandleFunc("GET /api/home/devices", m.handleDevices)
	mux.HandleFunc("GET /api/home/entities", m.handleEntities)
	mux.HandleFunc("GET /api/home/entity/{id}", m.handleEntity)
	mux.HandleFunc("GET /api/home/summary", m.handleSummary)
}

func (m *Module) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, m.Status())
}

func (m *Module) handleAreas(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, m.Areas())
}

// GET /api/home/devices?area=&q=
func (m *Module) handleDevices(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, http.StatusOK, m.Devices(q.Get("area"), q.Get("q")))
}

// GET /api/home/entities?area=&domain=&device_class=&device=&q=&hidden=1
func (m *Module) handleEntities(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, http.StatusOK, m.Entities(Filter{
		Area: q.Get("area"), Domain: q.Get("domain"), DeviceClass: q.Get("device_class"),
		Device: q.Get("device"), Q: q.Get("q"), Hidden: q.Get("hidden") == "1" || strings.EqualFold(q.Get("hidden"), "true"),
	}))
}

// EntityDetail es /api/home/entity/{id}.
type EntityDetail struct {
	Entity  Entity   `json:"entity"`
	Device  *Device  `json:"device"`
	Area    *Area    `json:"area"`
	History *History `json:"history"`
}

// GET /api/home/entity/{id}?range=24h|7d (history=0 para no pedir historia).
func (m *Module) handleEntity(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	e, ok := m.Entity(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "Home Assistant no tiene ninguna entidad con ese id.")
		return
	}
	rng := r.URL.Query().Get("range")
	if rng == "" {
		rng = "24h"
	}
	if _, _, ok := rangeSpan(rng); !ok {
		writeErr(w, http.StatusBadRequest, "Rango inválido (24h o 7d).")
		return
	}
	out := EntityDetail{Entity: e}
	if e.DeviceID != "" {
		for _, d := range m.Devices("", "") {
			if d.ID == e.DeviceID {
				out.Device = &d
				break
			}
		}
	}
	if e.AreaID != "" {
		for _, a := range m.Areas() {
			if a.ID == e.AreaID {
				out.Area = &a
				break
			}
		}
	}
	if r.URL.Query().Get("history") != "0" {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		h := m.History(ctx, e, rng)
		out.History = &h
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleSummary(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, m.Summary())
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
