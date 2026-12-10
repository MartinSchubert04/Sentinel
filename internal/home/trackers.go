package home

import (
	"sort"
	"strings"
)

// TopicTrackers lleva los device_tracker de HA que tienen IP o MAC (los de la integración del
// router: los clientes conectados). Lo escucha el módulo net para su inventario. Se publica
// solo si alguien escucha y solo cuando cambia algún device_tracker: como home ya tiene los
// estados en memoria, no le agrega trabajo a HA ni a la conexión.
const TopicTrackers = "home.trackers"

// Tracker es un device_tracker con datos de red.
type Tracker struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	State      string         `json:"state"` // home | not_home | ...
	IP         string         `json:"ip,omitempty"`
	MAC        string         `json:"mac,omitempty"`
	HostName   string         `json:"host_name,omitempty"`
	SourceType string         `json:"source_type,omitempty"`
	Attrs      map[string]any `json:"attrs,omitempty"`
	Changed    int64          `json:"changed"` // ms
}

// trackerAttrs son los atributos de red que se pasan tal cual (los nombres varían según la
// integración del router).
var trackerAttrs = []string{
	"connection", "connection_type", "band", "signal", "signal_strength", "rssi", "up_speed", "down_speed",
	"tx_rate", "rx_rate", "online_time", "traffic_usage", "ssid", "is_wired", "is_guest", "vendor", "manufacturer",
}

// trackersLocked arma la lista (con m.mu tomado).
func (m *Module) trackersLocked() []Tracker {
	out := []Tracker{}
	for id, s := range m.states {
		if domainOf(id) != "device_tracker" {
			continue
		}
		ip := firstAttr(s.A, "ip", "ip_address", "ip_addr")
		mac := firstAttr(s.A, "mac", "mac_address")
		if ip == "" && mac == "" {
			continue
		}
		t := Tracker{
			ID: id, Name: attrStr(s.A, "friendly_name"), State: s.S, IP: ip, MAC: strings.ToLower(mac),
			HostName: firstAttr(s.A, "host_name", "hostname"), SourceType: attrStr(s.A, "source_type"),
			Changed: ms(s.LC),
		}
		for _, k := range trackerAttrs {
			if v, ok := s.A[k]; ok && v != nil {
				if t.Attrs == nil {
					t.Attrs = map[string]any{}
				}
				t.Attrs[k] = v
			}
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func firstAttr(a map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(attrStr(a, k)); v != "" {
			return v
		}
	}
	return ""
}

// publishTrackers publica la lista si alguien escucha y alguno de los ids es un device_tracker
// (all: después de reconectar o borrar el token).
func (m *Module) publishTrackers(ids map[string]bool, all bool) {
	bus := m.env.Bus
	if bus == nil || bus.Subscribers(TopicTrackers) == 0 {
		return
	}
	if !all {
		found := false
		for id := range ids {
			if strings.HasPrefix(id, "device_tracker.") {
				found = true
				break
			}
		}
		if !found {
			return
		}
	}
	m.mu.RLock()
	list := m.trackersLocked()
	m.mu.RUnlock()
	bus.Publish(TopicTrackers, list)
}
