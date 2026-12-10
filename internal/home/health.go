package home

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

// Health es el topic home.health: lo que puede disparar una alerta de Hogar.
type Health struct {
	Configured  bool          `json:"configured"`
	State       string        `json:"state"` // como Status.State
	Since       int64         `json:"since"` // ms: desde cuándo está en ese estado
	Error       string        `json:"error,omitempty"`
	Unavailable []HealthRef   `json:"unavailable"` // estado "unavailable" (no "unknown"), sin las ocultas
	LowBattery  []HealthRef   `json:"low_battery"`
	Failed      []BrokenEntry `json:"integrations_failed"`
	BatteryLow  float64       `json:"battery_low"`
}

// HealthRef es una entidad en home.health.
type HealthRef struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Integration string   `json:"integration,omitempty"`
	Num         *float64 `json:"num,omitempty"`
	Since       int64    `json:"since,omitempty"` // ms: last_changed
}

// maxHealthRefs: tope de entidades por lista, para que el evento no crezca sin límite.
const maxHealthRefs = 500

// Health arma la salud de Hogar.
func (m *Module) Health() Health {
	sum := m.Summary()
	h := Health{
		Configured: sum.Status.Configured, State: sum.Status.State, Since: sum.Status.Since, Error: sum.Status.Error,
		Unavailable: []HealthRef{}, LowBattery: []HealthRef{}, Failed: sum.Broken, BatteryLow: sum.BatteryLow,
	}
	for _, r := range sum.LowBattery {
		h.LowBattery = append(h.LowBattery, HealthRef{ID: r.ID, Name: r.Name, Num: r.Num, Since: r.LastChanged})
	}
	cfg := m.config()
	m.mu.RLock()
	for id, st := range m.states {
		if st.S != "unavailable" {
			continue
		}
		e := m.entityLocked(&cfg, id, st, false)
		if e.Hidden {
			continue
		}
		h.Unavailable = append(h.Unavailable, HealthRef{ID: e.ID, Name: e.Name, Integration: m.integrationNameLocked(e.Integration), Since: e.LastChanged})
	}
	m.mu.RUnlock()
	sort.Slice(h.Unavailable, func(i, j int) bool { return h.Unavailable[i].ID < h.Unavailable[j].ID })
	if len(h.Unavailable) > maxHealthRefs {
		h.Unavailable = h.Unavailable[:maxHealthRefs]
	}
	if len(h.LowBattery) > maxHealthRefs {
		h.LowBattery = h.LowBattery[:maxHealthRefs]
	}
	return h
}

// healthEvery: cada cuánto se revisa la salud (los tests lo achican).
var healthEvery = 30 * time.Second

// healthLoop publica home.health cuando cambia, solo si alguien lo escucha.
func (m *Module) healthLoop(ctx context.Context) {
	if m.env.Bus == nil {
		return
	}
	last := ""
	t := time.NewTicker(healthEvery)
	defer t.Stop()
	for {
		if m.env.Bus.Subscribers("home.health") > 0 {
			h := m.Health()
			b, _ := json.Marshal(h)
			if string(b) != last {
				last = string(b)
				m.env.Bus.Publish("home.health", h)
			}
		} else {
			last = ""
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// errNoHA: no hay conexión con Home Assistant para mandar un aviso.
var errNoHA = errors.New("sin conexión con Home Assistant")

// Notify llama a notify.<service> (core.Hooks.HomeNotify). Las apps del celular
// (notify.mobile_app_*) reciben además el link para abrir al tocar la notificación; a los
// demás servicios no se les manda, porque algunos rechazan datos que no conocen.
func (m *Module) Notify(ctx context.Context, service, title, message, link string) error {
	m.mu.RLock()
	c := m.c
	m.mu.RUnlock()
	if c == nil || c.err() != nil {
		return errNoHA
	}
	service = strings.TrimPrefix(strings.TrimSpace(service), "notify.")
	if service == "" {
		return errors.New("falta el servicio de notify")
	}
	data := map[string]any{"message": message}
	if title != "" {
		data["title"] = title
	}
	if link != "" && strings.HasPrefix(service, "mobile_app_") {
		data["data"] = map[string]any{"url": link, "clickAction": link}
	}
	_, err := c.call(ctx, map[string]any{"type": "call_service", "domain": "notify", "service": service, "service_data": data})
	return err
}

// NotifyServices devuelve los servicios notify.* que ofrece HA (core.Hooks.HomeNotifyServices).
func (m *Module) NotifyServices(ctx context.Context) ([]string, error) {
	m.mu.RLock()
	c := m.c
	m.mu.RUnlock()
	if c == nil || c.err() != nil {
		return nil, errNoHA
	}
	raw, err := c.call(ctx, map[string]any{"type": "get_services"})
	if err != nil {
		return nil, err
	}
	var all map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	out := []string{}
	for s := range all["notify"] {
		out = append(out, s)
	}
	sort.Strings(out)
	return out, nil
}
