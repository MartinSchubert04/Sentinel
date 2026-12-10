package power

import (
	"encoding/json"
	"errors"
	"net/http"
)

func (m *Module) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/power/devices", func(w http.ResponseWriter, r *http.Request) {
		type dev struct {
			ID     string  `json:"id"`
			Name   string  `json:"name"`
			Kind   string  `json:"kind"`
			HostID string  `json:"host_id,omitempty"`
			State  string  `json:"state"`
			W      float64 `json:"w"`
		}
		out := []dev{}
		for _, d := range m.live().Devices {
			out = append(out, dev{d.ID, d.Name, "plug", d.HostID, d.State, d.W})
		}
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("GET /api/power/history", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		rng := q.Get("range")
		var pts []Point
		var err error
		switch q.Get("view") {
		case "":
			pts, err = m.history(r.Context(), q.Get("device"), rng)
		case "power":
			pts, err = m.powerHistory(r.Context(), q.Get("device"), rng)
		default:
			err = errors.New("view inválido (vacío o power)")
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if pts == nil {
			pts = []Point{}
		}
		if rng == "" {
			rng = "24h"
		}
		out := map[string]any{"range": rng, "device": q.Get("device"), "points": pts}
		if v := q.Get("view"); v != "" {
			out["view"] = v
		}
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("GET /api/power/summary", func(w http.ResponseWriter, r *http.Request) {
		s, err := m.summary(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s)
	})

	mux.HandleFunc("GET /api/power/plugs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.plugViews())
	})
	mux.HandleFunc("POST /api/power/plugs", func(w http.ResponseWriter, r *http.Request) {
		var in PlugInput
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil {
			writeErr(w, http.StatusBadRequest, "JSON inválido")
			return
		}
		p, err := m.createPlug(in)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		m.env.Log.Log("info", "power", "enchufe agregado", "plug", p.ID)
		writeJSON(w, http.StatusCreated, m.plugView(p))
	})
	mux.HandleFunc("PUT /api/power/plugs/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in PlugInput
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil {
			writeErr(w, http.StatusBadRequest, "JSON inválido")
			return
		}
		p, err := m.updatePlug(r.PathValue("id"), in)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, errNotFound) {
				status = http.StatusNotFound
			}
			writeErr(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, m.plugView(p))
	})
	mux.HandleFunc("DELETE /api/power/plugs/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := m.deletePlug(r.PathValue("id")); err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, errNotFound) {
				status = http.StatusNotFound
			}
			writeErr(w, status, err.Error())
			return
		}
		m.env.Log.Log("info", "power", "enchufe borrado (el histórico queda)", "plug", r.PathValue("id"))
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
}

// PlugView es un enchufe para la UI: la config, si tiene la clave cargada (nunca la clave) y
// su última lectura.
type PlugView struct {
	Plug
	HasKey bool    `json:"has_key"`
	State  string  `json:"state"`
	W      float64 `json:"w"`
}

func (m *Module) plugView(p Plug) PlugView {
	_, has := m.env.Settings.Secret(keySecret(p.ID))
	v := PlugView{Plug: p, HasKey: has, State: "no_response"}
	m.mu.Lock()
	if ps := m.state[p.ID]; ps != nil {
		v.State, v.W = ps.state, round1(ps.w)
	}
	m.mu.Unlock()
	return v
}

func (m *Module) plugViews() []PlugView {
	out := []PlugView{}
	for _, p := range m.loadPlugs() {
		out = append(out, m.plugView(p))
	}
	return out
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
