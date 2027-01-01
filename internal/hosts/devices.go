package hosts

// Placas (ESP32 con la librería sentinel-esp). Son equipos de tipo "device": se dan de alta como
// un agente, con su token, y mandan sus datos a una dirección aparte (setting
// hosts.device_listen), porque no pueden entrar a Tailscale. Ahí solo se atienden las dos rutas
// de abajo, siempre con token: la UI y el resto de la API no están.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

const (
	kindAgent  = "agent"
	kindDevice = "device"
	// deviceWatch: cada cuánto manda una placa mientras alguien la mira o hay un firmware para instalar.
	deviceWatch = 5
)

func (m *Module) deviceInterval() int {
	return max(store.Int(m.env.Settings, "hosts.device_interval", 30), 5)
}

func (m *Module) deviceListen() string {
	return strings.TrimSpace(store.String(m.env.Settings, "hosts.device_listen", ""))
}

func (m *Module) deviceHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /device/push", m.handleDevicePush)
	mux.HandleFunc("GET /device/firmware/{fw}", m.serveFirmware)
	return mux
}

// serveDevices escucha en hosts.device_listen y se muda cuando cambia el setting.
func (m *Module) serveDevices(ctx context.Context) {
	for ctx.Err() == nil {
		addr := m.deviceListen()
		var srv *http.Server
		var retry <-chan time.Time
		if addr != "" {
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				m.env.Log.Log("error", "hosts", "no se pudo escuchar para las placas", "addr", addr, "err", err)
				retry = time.After(time.Minute) // al arrancar, la red puede no estar lista
			} else {
				srv = &http.Server{Handler: m.deviceHandler(), ReadTimeout: 30 * time.Second, WriteTimeout: 5 * time.Minute, MaxHeaderBytes: 8 << 10,
					// Con un buffer grande, el avance de una descarga diría lo que salió de acá y no lo que llegó.
					ConnContext: func(ctx context.Context, c net.Conn) context.Context {
						if t, ok := c.(*net.TCPConn); ok {
							t.SetWriteBuffer(16 << 10)
						}
						return ctx
					}}
				go srv.Serve(ln)
				m.env.Log.Log("info", "hosts", "escuchando a las placas", "addr", addr)
			}
		}
		for wait := true; wait; {
			select {
			case <-ctx.Done():
				wait = false
			case <-retry:
				wait = false
			case <-m.deviceMoved:
				wait = m.deviceListen() == addr
			}
		}
		if srv != nil {
			srv.Close()
		}
	}
}

// deviceFor es la placa del token del pedido. El de un agente no sirve acá.
func (m *Module) deviceFor(r *http.Request) (string, bool) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return "", false
	}
	return m.tokenFor(strings.TrimSpace(tok), kindDevice)
}

func (m *Module) handleDevicePush(w http.ResponseWriter, r *http.Request) {
	id, ok := m.deviceFor(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "token inválido")
		return
	}
	var p core.DevicePush
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	// La respuesta va entera y con su largo: la placa no tiene que leer por partes.
	b, err := json.Marshal(m.acceptDevice(id, p, remoteIP(r)))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(b)
}

var deviceLevels = map[string]bool{"debug": true, "info": true, "warn": true, "error": true}

// acceptDevice pasa el envío de una placa por el mismo camino que el de un agente.
func (m *Module) acceptDevice(id string, p core.DevicePush, addr string) core.DeviceResponse {
	now := m.now()
	boot := now.UnixMilli() - p.UptimeMS
	in := core.AgentPayload{
		ID: id, Hostname: p.Hostname, OS: "esp32", Arch: chipName(p.Chip), Version: p.Version,
		Metrics: core.HostMetrics{RAMTotal: p.HeapTotal, TempC: p.TempC, Uptime: p.UptimeMS / 1000},
	}
	if p.HeapTotal > p.HeapFree {
		in.Metrics.RAMUsed = p.HeapTotal - p.HeapFree
	}
	line := func(ts int64, level, msg string) {
		in.Logs = append(in.Logs, core.LogLine{TS: min(ts, now.UnixMilli()), Host: id, Source: "device", Level: level, Msg: msg})
	}
	for _, l := range p.Logs {
		if !deviceLevels[l.Level] {
			l.Level = "info"
		}
		line(boot+l.MS, l.Level, l.Msg)
	}
	if p.Dropped > 0 {
		line(now.UnixMilli(), "warn", fmt.Sprintf("se perdieron %d líneas: no entraban en la memoria de la placa", p.Dropped))
	}
	resp := m.accept(in, addr, &p)

	out := core.DeviceResponse{Interval: m.deviceInterval()}
	if m.env.Bus.Subscribers(TopicDetail(id)) > 0 {
		out.Interval = deviceWatch
	}
	if resp.Update != "" {
		if fw, ok := m.firmware(id, resp.Update); ok {
			out.Update = &core.DeviceOffer{ID: fw.ID, MD5: fw.MD5, Size: fw.Size}
			out.Interval = deviceWatch
		}
	}
	m.installPush(id, in.Logs, out.Update != nil)
	return out
}

func deviceInfo(p *core.DevicePush) *core.DeviceInfo {
	info := p.Info
	if info == nil {
		info = []core.DeviceField{}
	}
	return &core.DeviceInfo{Library: p.Library, Firmware: p.Firmware, Reset: p.Reset, AppSize: p.AppSize, AppMax: p.AppMax,
		HeapMin: p.HeapMin, HeapBlock: p.HeapBlock, RSSI: p.RSSI, Info: info}
}

// stepDeviceLocked avanza la instalación pedida con lo que trajo un envío. Devuelve el id del
// firmware a ofrecerle ("" = nada) y el cambio de estado, si hubo.
func (m *Module) stepDeviceLocked(id string, p *core.DevicePush, now time.Time) (string, *updChange) {
	u := m.updates[id]
	if u == nil || u.State != updUpdating {
		return "", nil
	}
	finish := func(state, msg string) (string, *updChange) {
		u.State, u.Error, u.Finished = state, msg, now.Unix()
		return "", &updChange{id, m.nameLocked(id), *u}
	}
	booted := now.Add(-time.Duration(p.UptimeMS) * time.Millisecond).Unix()
	switch {
	case p.Firmware == u.Firmware:
		return finish(updDone, "")
	case p.UpdateError != "":
		return finish(updFailed, truncate(p.UpdateError, 500))
	case p.Rejected == u.Firmware && booted > u.Requested:
		return finish(updFailed, "el firmware nuevo no llegó a conectarse con Sentinel y la placa volvió al anterior")
	case now.After(time.Unix(u.Requested, 0).Add(updateTimeout)):
		return finish(updFailed, "la placa no volvió con el firmware nuevo a tiempo")
	}
	return u.Firmware, nil
}

// deviceURL es a dónde tiene que mandar sus datos una placa.
func (m *Module) deviceURL() (string, error) {
	addr := m.deviceListen()
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return "", errors.New("falta la dirección para las placas: cargala en Settings → Hosts")
	}
	return "http://" + addr, nil
}
