package home

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeHA es un Home Assistant de mentira que habla el protocolo del WebSocket: auth,
// resultados, eventos de subscribe_entities (comprimidos) y de state_changed, registros,
// historia y ping. Los datos son inventados.
type fakeHA struct {
	srv     *httptest.Server
	token   string
	version string

	mu       sync.Mutex
	states   map[string]haState
	areas    []map[string]any
	floors   []map[string]any
	devices  []map[string]any
	entities []map[string]any
	sources  map[string]string
	entries  []map[string]any
	history  map[string][]map[string]any
	denied   map[string]bool // comandos que contestan unauthorized
	noSubEnt bool            // sin subscribe_entities (HA viejo)
	conns    map[*fakeConn]bool
	connects atomic.Int32
	commands []string
	calls    []map[string]any // call_service recibidos
}

type fakeConn struct {
	ws        *websocket.Conn
	wmu       sync.Mutex
	entSubs   []int64
	stateSubs []int64
}

func (c *fakeConn) send(v any) {
	b, _ := json.Marshal(v)
	c.wmu.Lock()
	defer c.wmu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c.ws.Write(ctx, websocket.MessageText, b)
}

func strp(s string) *string { return &s }

func newFakeHA(tb testing.TB) *fakeHA {
	f := &fakeHA{token: "token-de-prueba", version: "2026.11.0", denied: map[string]bool{}, conns: map[*fakeConn]bool{},
		history: map[string][]map[string]any{}}
	f.seed()
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	if tb != nil {
		tb.Cleanup(f.srv.Close)
	}
	return f
}

func (f *fakeHA) url() string { return f.srv.URL }

// seed carga una casa inventada: living y cocina, un sensor ESPHome con batería baja, luces,
// una heladera, una puerta, un sensor REST sin registro y una integración de cámaras caída.
func (f *fakeHA) seed() {
	now := float64(time.Now().Unix())
	st := func(s string, a map[string]any) haState { return haState{S: s, A: a, LC: now - 600, LU: now - 60} }
	f.states = map[string]haState{
		"sensor.living_temp":    st("22.5", map[string]any{"friendly_name": "Sensor living Temperatura", "unit_of_measurement": "°C", "device_class": "temperature", "state_class": "measurement"}),
		"sensor.living_humedad": st("55", map[string]any{"friendly_name": "Sensor living Humedad", "unit_of_measurement": "%", "device_class": "humidity", "state_class": "measurement"}),
		"sensor.living_bateria": st("15", map[string]any{"friendly_name": "Sensor living Batería", "unit_of_measurement": "%", "device_class": "battery", "state_class": "measurement"}),
		"light.living":          st("on", map[string]any{"friendly_name": "Lámpara living", "brightness": 180.0}),
		"light.cocina":          st("off", map[string]any{"friendly_name": "Luz cocina"}),
		"sensor.heladera_temp":  st("9.1", map[string]any{"friendly_name": "Heladera Temperatura", "unit_of_measurement": "°C", "device_class": "temperature", "state_class": "measurement"}),
		"binary_sensor.puerta":  st("off", map[string]any{"friendly_name": "Puerta de entrada", "device_class": "door"}),
		"camera.patio":          st("unavailable", map[string]any{"friendly_name": "Cámara patio", "restored": true}),
		"sensor.patio_fps":      st("unavailable", map[string]any{"friendly_name": "Cámara patio FPS", "restored": true}),
		"button.reiniciar":      st("unknown", map[string]any{"friendly_name": "Reiniciar"}),
		"sensor.consumo_rest":   st("143", map[string]any{"friendly_name": "Consumo REST", "unit_of_measurement": "W", "device_class": "power"}),
	}
	f.areas = []map[string]any{
		{"area_id": "living", "name": "Living", "floor_id": "pb"},
		{"area_id": "cocina", "name": "Cocina", "floor_id": "pb"},
	}
	f.floors = []map[string]any{{"floor_id": "pb", "name": "Planta baja"}}
	f.devices = []map[string]any{
		{"id": "dev_living", "name": "Sensor living", "manufacturer": "Espressif", "model": "ESP32", "area_id": "living", "config_entries": []string{"e_esphome"}, "primary_config_entry": "e_esphome"},
		{"id": "dev_heladera", "name": "Heladera", "name_by_user": nil, "area_id": "cocina", "config_entries": []string{"e_zha"}},
		{"id": "dev_nvr", "name": "NVR", "manufacturer": "Genérico", "area_id": nil, "config_entries": []string{"e_cam"}},
	}
	reg := func(id, platform, device string, area any) map[string]any {
		return map[string]any{"entity_id": id, "platform": platform, "device_id": device, "area_id": area, "name": nil, "original_name": nil}
	}
	f.entities = []map[string]any{
		reg("sensor.living_temp", "esphome", "dev_living", nil),
		reg("sensor.living_humedad", "esphome", "dev_living", nil),
		reg("sensor.living_bateria", "esphome", "dev_living", nil),
		reg("light.living", "hue", "", "living"),
		reg("light.cocina", "hue", "", "cocina"),
		reg("sensor.heladera_temp", "zha", "dev_heladera", nil),
		reg("binary_sensor.puerta", "zha", "", "living"),
		reg("camera.patio", "camaras", "dev_nvr", nil),
		reg("sensor.patio_fps", "camaras", "dev_nvr", nil),
		reg("button.reiniciar", "esphome", "dev_living", nil),
	}
	f.sources = map[string]string{"sensor.consumo_rest": "rest"}
	f.entries = []map[string]any{
		{"entry_id": "e_esphome", "domain": "esphome", "title": "Sensor living", "state": "loaded"},
		{"entry_id": "e_zha", "domain": "zha", "title": "Zigbee", "state": "loaded"},
		{"entry_id": "e_cam", "domain": "camaras", "title": "NVR", "state": "setup_retry", "reason": "sin respuesta"},
	}
}

func (f *fakeHA) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/websocket" {
		http.NotFound(w, r)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(1 << 20)
	c := &fakeConn{ws: ws}
	ctx := r.Context()
	c.send(map[string]any{"type": "auth_required", "ha_version": f.version})
	_, b, err := ws.Read(ctx)
	if err != nil {
		return
	}
	var auth struct {
		Type        string `json:"type"`
		AccessToken string `json:"access_token"`
	}
	json.Unmarshal(b, &auth)
	if auth.Type != "auth" || auth.AccessToken != f.token {
		c.send(map[string]any{"type": "auth_invalid", "message": "Invalid access token or password"})
		ws.Close(websocket.StatusPolicyViolation, "")
		return
	}
	c.send(map[string]any{"type": "auth_ok", "ha_version": f.version})
	f.connects.Add(1)
	f.mu.Lock()
	f.conns[c] = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.conns, c)
		f.mu.Unlock()
		ws.CloseNow()
	}()
	for {
		_, b, err := ws.Read(ctx)
		if err != nil {
			return
		}
		var msg map[string]any
		if json.Unmarshal(b, &msg) != nil {
			continue
		}
		f.command(c, msg)
	}
}

func (f *fakeHA) command(c *fakeConn, msg map[string]any) {
	id := int64(msg["id"].(float64))
	typ, _ := msg["type"].(string)
	ok := func(res any) { c.send(map[string]any{"id": id, "type": "result", "success": true, "result": res}) }
	fail := func(code, text string) {
		c.send(map[string]any{"id": id, "type": "result", "success": false, "error": map[string]string{"code": code, "message": text}})
	}
	f.mu.Lock()
	f.commands = append(f.commands, typ)
	denied := f.denied[typ]
	f.mu.Unlock()
	if denied {
		fail("unauthorized", "Unauthorized")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch typ {
	case "ping":
		c.send(map[string]any{"id": id, "type": "pong"})
	case "get_config":
		ok(map[string]any{"location_name": "Casa de prueba", "version": f.version})
	case "auth/current_user":
		ok(map[string]any{"id": "u1", "name": "sentinel", "is_owner": false, "is_admin": false})
	case "config/area_registry/list":
		ok(f.areas)
	case "config/floor_registry/list":
		ok(f.floors)
	case "config/device_registry/list":
		ok(f.devices)
	case "config/entity_registry/list":
		ok(f.entities)
	case "entity/source":
		out := map[string]any{}
		for k, v := range f.sources {
			out[k] = map[string]string{"domain": v}
		}
		ok(out)
	case "config_entries/get":
		ok(f.entries)
	case "manifest/list":
		ok([]map[string]any{{"domain": "esphome", "name": "ESPHome"}, {"domain": "zha", "name": "Zigbee Home Automation"}})
	case "subscribe_entities":
		if f.noSubEnt {
			fail("unknown_command", "Unknown command.")
			return
		}
		ok(nil)
		c.entSubs = append(c.entSubs, id)
		c.send(map[string]any{"id": id, "type": "event", "event": map[string]any{"a": f.states}})
	case "subscribe_events":
		et, _ := msg["event_type"].(string)
		if et == "" {
			fail("unauthorized", "Unauthorized") // todos los eventos: solo admin
			return
		}
		if et == "state_changed" {
			c.stateSubs = append(c.stateSubs, id)
		}
		ok(nil)
	case "get_states":
		ok(f.fullStates())
	case "call_service":
		if msg["domain"] != "notify" || msg["service"] != "mobile_app_prueba" {
			fail("not_found", "Service not found.")
			return
		}
		f.calls = append(f.calls, msg)
		ok(map[string]any{"context": map[string]string{"id": "c1"}})
	case "get_services":
		ok(map[string]any{"notify": map[string]any{"mobile_app_prueba": map[string]any{}, "persistent_notification": map[string]any{}}, "light": map[string]any{"turn_on": map[string]any{}}})
	case "history/history_during_period":
		ids, _ := msg["entity_ids"].([]any)
		out := map[string]any{}
		for _, x := range ids {
			if h, okk := f.history[x.(string)]; okk {
				out[x.(string)] = h
			}
		}
		ok(out)
	default:
		fail("unknown_command", "Unknown command.")
	}
}

func isoOf(sec float64) string {
	return time.Unix(0, int64(sec*1e9)).UTC().Format(time.RFC3339Nano)
}

func (f *fakeHA) fullOne(id string, s haState) map[string]any {
	return map[string]any{"entity_id": id, "state": s.S, "attributes": s.A, "last_changed": isoOf(s.LC), "last_updated": isoOf(s.LU)}
}

func (f *fakeHA) fullStates() []map[string]any {
	out := []map[string]any{}
	for id, s := range f.states {
		out = append(out, f.fullOne(id, s))
	}
	return out
}

// setState cambia una entidad y avisa a las suscripciones (comprimido y state_changed).
func (f *fakeHA) setState(id, state string, attrs map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := float64(time.Now().UnixMilli()) / 1000
	old, existed := f.states[id]
	n := haState{S: state, A: maps.Clone(old.A), LC: old.LC, LU: now}
	if n.A == nil {
		n.A = map[string]any{}
	}
	for k, v := range attrs {
		n.A[k] = v
	}
	add := map[string]any{}
	if state != old.S {
		n.LC = now
		add["s"] = state
		add["lc"] = now
	} else {
		add["lu"] = now
	}
	if len(attrs) > 0 {
		add["a"] = attrs
	}
	f.states[id] = n
	for c := range f.conns {
		for _, sid := range c.entSubs {
			if existed {
				c.send(map[string]any{"id": sid, "type": "event", "event": map[string]any{"c": map[string]any{id: map[string]any{"+": add}}}})
			} else {
				c.send(map[string]any{"id": sid, "type": "event", "event": map[string]any{"a": map[string]any{id: n}}})
			}
		}
		for _, sid := range c.stateSubs {
			c.send(map[string]any{"id": sid, "type": "event", "event": map[string]any{
				"event_type": "state_changed", "data": map[string]any{"entity_id": id, "old_state": f.fullOne(id, old), "new_state": f.fullOne(id, n)},
			}})
		}
	}
}

func (f *fakeHA) remove(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.states, id)
	for c := range f.conns {
		for _, sid := range c.entSubs {
			c.send(map[string]any{"id": sid, "type": "event", "event": map[string]any{"r": []string{id}}})
		}
		for _, sid := range c.stateSubs {
			c.send(map[string]any{"id": sid, "type": "event", "event": map[string]any{
				"event_type": "state_changed", "data": map[string]any{"entity_id": id, "new_state": nil},
			}})
		}
	}
}

// dropAll corta todas las conexiones (como un reinicio de HA).
func (f *fakeHA) dropAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for c := range f.conns {
		c.ws.CloseNow()
	}
}

func (f *fakeHA) deny(cmds ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range cmds {
		f.denied[c] = true
	}
}

func (f *fakeHA) sent(cmd string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.commands {
		if c == cmd {
			n++
		}
	}
	return n
}

// TestServeFakeHA levanta el HA falso para probar Sentinel de punta a punta a mano. Solo
// corre con SENTINEL_FAKEHA_URLFILE (ahí escribe su URL); SENTINEL_FAKEHA_DENY son comandos
// sin permiso separados por coma y SENTINEL_FAKEHA_FOR cuánto tiempo queda andando (10m).
func TestServeFakeHA(t *testing.T) {
	file := os.Getenv("SENTINEL_FAKEHA_URLFILE")
	if file == "" {
		t.Skip("solo para pruebas a mano: SENTINEL_FAKEHA_URLFILE=<archivo>")
	}
	f := newFakeHA(t)
	for _, c := range strings.Split(os.Getenv("SENTINEL_FAKEHA_DENY"), ",") {
		if c = strings.TrimSpace(c); c != "" {
			f.deny(c)
		}
	}
	now := float64(time.Now().Unix())
	for id, s := range f.states {
		var h []map[string]any
		if v, ok := parseNum(s.S); ok {
			for i := 0; i <= 7*24*12; i++ {
				t := now - 7*86400 + float64(i)*300
				h = append(h, map[string]any{"s": strconv.FormatFloat(v+2*math.Sin(t/86400*2*math.Pi), 'f', 1, 64), "lu": t})
			}
		} else {
			for i := 0; i < 40; i++ {
				st := []string{"off", "on"}[i%2]
				if s.S == "unavailable" {
					st = "unavailable"
				}
				h = append(h, map[string]any{"s": st, "lu": now - 7*86400 + float64(i)*4.2*3600})
			}
		}
		f.history[id] = h
	}
	if err := os.WriteFile(file, []byte(f.url()), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := time.ParseDuration(os.Getenv("SENTINEL_FAKEHA_FOR"))
	if err != nil {
		d = 10 * time.Minute
	}
	end := time.Now().Add(d)
	for i := 0; time.Now().Before(end); i++ {
		time.Sleep(2 * time.Second)
		f.setState("sensor.living_temp", strconv.FormatFloat(22+float64(i%10)/10, 'f', 1, 64), nil)
		if i%5 == 0 {
			f.setState("light.cocina", []string{"on", "off"}[i/5%2], nil)
		}
	}
}
