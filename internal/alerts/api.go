package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (m *Module) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/alerts/active", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.activeList())
	})
	mux.HandleFunc("GET /api/alerts/history", m.handleHistory)
	mux.HandleFunc("GET /api/alerts/rules", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.rulesDoc())
	})
	mux.HandleFunc("PUT /api/alerts/rules", m.handlePutRules)
	mux.HandleFunc("POST /api/alerts/{id}/silence", m.handleSilence)
	mux.HandleFunc("POST /api/alerts/{id}/ack", m.handleAck)
	mux.HandleFunc("GET /api/alerts/channels", m.handleChannels)
	mux.HandleFunc("POST /api/alerts/test", m.handleTest)
}

func (m *Module) handleHistory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := historyFilter{Severity: q.Get("severity"), Rule: q.Get("rule"), State: q.Get("state"), Q: q.Get("q"), Limit: 100}
	if _, ok := sevRank[f.Severity]; f.Severity != "" && !ok {
		writeErr(w, http.StatusBadRequest, "severidad inválida (info, warn o crit)")
		return
	}
	if f.State != "" && f.State != "open" && f.State != "resolved" {
		writeErr(w, http.StatusBadRequest, "estado inválido (open o resolved)")
		return
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, "limit inválido")
			return
		}
		f.Limit = min(n, 500)
	}
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "before inválido")
			return
		}
		f.Before = n
	}
	items, err := m.history(r.Context(), f)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var next *int64
	if len(items) == f.Limit {
		id := items[len(items)-1].ID
		next = &id
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next": next})
}

// RuleView es una regla con lo que la UI necesita para editarla.
type RuleView struct {
	Rule
	Title  string  `json:"title"`
	Meta   kindDef `json:"meta"`
	Active int     `json:"active"` // alertas abiertas de la regla
}

func (m *Module) rulesDoc() map[string]any {
	m.mu.Lock()
	open := map[string]int{}
	for _, a := range m.active {
		open[a.Rule]++
	}
	out := make([]RuleView, 0, len(m.rules))
	for _, r := range m.rules {
		out = append(out, RuleView{Rule: r, Title: r.title(), Meta: *kindOf(r.Kind), Active: open[r.ID]})
	}
	m.mu.Unlock()
	return map[string]any{
		"rules":     out,
		"logs_rule": kindOf(logsKind).defaultRule,
		"temp_warn": store.Float(m.env.Settings, "hosts.temp_warn", 80),
	}
}

// handlePutRules recibe la lista entera (las de logs que no vengan se borran; las
// incorporadas no se pueden borrar).
func (m *Module) handlePutRules(w http.ResponseWriter, r *http.Request) {
	var in []Rule
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "el cuerpo tiene que ser la lista de reglas en JSON")
		return
	}
	m.mu.Lock()
	prev := m.rules
	m.mu.Unlock()
	rules, errs := normalizeRules(in, prev)
	if len(errs) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Hay reglas con errores. No se guardó nada.", "errors": errs})
		return
	}
	if err := m.saveRules(rules); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	m.mu.Lock()
	m.rules = rules
	m.mu.Unlock()
	select {
	case m.rulesCh <- struct{}{}:
	default:
	}
	m.log("info", "reglas guardadas", "reglas", len(rules))
	m.poke()
	writeJSON(w, http.StatusOK, m.rulesDoc())
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("id inválido")
	}
	return id, nil
}

func (m *Module) handleSilence(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var in struct {
		Minutes       int  `json:"minutes"`
		UntilResolved bool `json:"until_resolved"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Minutes < 0 || in.Minutes > 30*24*60 {
		writeErr(w, http.StatusBadRequest, `el cuerpo es {"minutes": 60} o {"until_resolved": true}; {"minutes": 0} quita el silencio`)
		return
	}
	a, err := m.Silence(id, in.Minutes, in.UntilResolved)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (m *Module) handleAck(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in := struct {
		Ack *bool `json:"ack"`
	}{}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeErr(w, http.StatusBadRequest, `el cuerpo es {"ack": true} o {"ack": false}`)
			return
		}
	}
	on := in.Ack == nil || *in.Ack
	a, err := m.Ack(id, on)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (m *Module) handleChannels(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"channels": m.notify.status(), "base_url": m.baseURL(), "ha_services": nil}
	if core.Hooks.HomeNotifyServices != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if s, err := core.Hooks.HomeNotifyServices(ctx); err == nil {
			out["ha_services"] = s
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleTest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Channel string `json:"channel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Channel == "" {
		writeErr(w, http.StatusBadRequest, `el cuerpo es {"channel": "ntfy"}`)
		return
	}
	if channelByID(in.Channel) == nil {
		writeErr(w, http.StatusBadRequest, "canal desconocido")
		return
	}
	if err := m.notify.test(r.Context(), in.Channel); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
