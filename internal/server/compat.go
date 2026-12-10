package server

import (
	"cmp"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// liveCompat sirve GET /api/live con el formato de consumo-pc: lo leen los sensores REST de
// Home Assistant (CPU, núcleos, potencia CPU/GPU/resto, GPU, VRAM, RAM, red, discos, procesos).
//
// Arma la respuesta con los últimos eventos del bus (hosts.live.server, hosts.detail.server y
// power.live). Mientras alguien pide /api/live (HA cada 15 s) mantiene una suscripción a
// hosts.detail.server, así el agente local manda el detalle (núcleos, procesos, discos); un
// minuto después del último pedido la suelta y el agente vuelve a medir barato.
type liveCompat struct {
	bus *core.Bus

	mu      sync.Mutex
	active  bool
	lastReq time.Time
	summary json.RawMessage
	detail  json.RawMessage
	power   json.RawMessage
}

const compatHost = "server"

var compatLease = time.Minute

func newLiveCompat(bus *core.Bus) *liveCompat { return &liveCompat{bus: bus} }

func (c *liveCompat) store(e core.Event) {
	raw, err := json.Marshal(e.Data)
	if err != nil {
		return
	}
	switch e.Topic {
	case "hosts.live." + compatHost:
		c.summary = raw
	case "hosts.detail." + compatHost:
		c.detail = raw
	case "power.live":
		c.power = raw
	}
}

// lease abre la suscripción si no está abierta y carga lo último conocido de cada topic.
func (c *liveCompat) lease() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastReq = time.Now()
	if c.active {
		return
	}
	c.active = true
	ch, unsub := c.bus.Subscribe("hosts.live."+compatHost, "hosts.detail."+compatHost, "power.live")
	for drained := false; !drained; {
		select {
		case e := <-ch:
			c.store(e)
		default:
			drained = true
		}
	}
	go func() {
		defer unsub()
		t := time.NewTicker(compatLease / 4)
		defer t.Stop()
		for {
			select {
			case e := <-ch:
				c.mu.Lock()
				c.store(e)
				c.mu.Unlock()
			case <-t.C:
				c.mu.Lock()
				if time.Since(c.lastReq) > compatLease {
					c.active = false
					c.mu.Unlock()
					return
				}
				c.mu.Unlock()
			}
		}
	}()
}

type compatSummary struct {
	Hostname string           `json:"hostname"`
	Interval int              `json:"interval"`
	LastSeen int64            `json:"last_seen"`
	Metrics  core.HostMetrics `json:"metrics"`
}

type compatPower struct {
	Devices []struct {
		ID     string   `json:"id"`
		Name   string   `json:"name"`
		HostID string   `json:"host_id"`
		W      float64  `json:"w"`
		CPUW   *float64 `json:"cpu_w"`
		GPUW   *float64 `json:"gpu_w"`
		State  string   `json:"state"`
	} `json:"devices"`
}

func r1(f float64) float64 { return math.Round(f*10) / 10 }

// estados de power → los de consumo-pc
var compatState = map[string]string{"ok": "ok", "off": "apagado", "no_response": "sin_respuesta", "unconfigured": "sin_configurar"}

func (c *liveCompat) handle(w http.ResponseWriter, r *http.Request) {
	c.lease()
	c.mu.Lock()
	var sum compatSummary
	var det core.HostDetail
	var pw compatPower
	json.Unmarshal(c.summary, &sum)
	json.Unmarshal(c.detail, &det)
	json.Unmarshal(c.power, &pw)
	c.mu.Unlock()
	writeJSON(w, http.StatusOK, buildLive(r.URL.Query().Get("equipo"), sum, det, pw))
}

func buildLive(equipo string, sum compatSummary, det core.HostDetail, pw compatPower) map[string]any {
	m := sum.Metrics
	if sum.Hostname == "" {
		sum.Hostname = compatHost
	}
	equipos := []map[string]string{{"id": "", "nombre": sum.Hostname}}
	plug := -1
	for i, d := range pw.Devices {
		if d.HostID == compatHost && equipo == "" || equipo != "" && d.ID == equipo {
			plug = i
		}
		if d.HostID != compatHost {
			equipos = append(equipos, map[string]string{"id": d.ID, "nombre": d.Name})
		}
	}
	estado, total := "sin_configurar", 0.0
	if plug >= 0 {
		d := pw.Devices[plug]
		estado, total = compatState[d.State], d.W
	}
	v := map[string]any{
		"ts": sum.LastSeen, "intervalo": sum.Interval, "host": sum.Hostname, "equipo": equipo,
		"equipos": equipos, "estado": estado,
		"serie": map[string]any{"t": []int64{}, "total": []float64{}, "cpu": []float64{}, "gpu": []float64{}},
	}
	if equipo != "" {
		v["tipo"] = "enchufe"
		v["w"] = map[string]any{"total": r1(total)}
		if plug >= 0 {
			v["host"] = pw.Devices[plug].Name
		}
		return v
	}

	cpuW, gpuW := 0.0, 0.0
	if m.CPUW != nil {
		cpuW = *m.CPUW
	}
	if m.GPU != nil {
		gpuW = m.GPU.PowerW
	}
	v["tipo"] = "pc"
	v["w"] = map[string]any{"total": r1(total), "cpu": r1(cpuW), "gpu": r1(gpuW), "resto": r1(max(total-cpuW-gpuW, 0))}

	nucleos := make([]float64, len(det.Cores))
	for i, x := range det.Cores {
		nucleos[i] = r1(x)
	}
	var temp any
	if m.TempC != nil {
		temp = math.Round(*m.TempC)
	}
	var fan any
	if m.FanRPM != nil {
		fan = math.Round(*m.FanRPM)
	}
	v["cpu"] = map[string]any{
		"pct": r1(m.CPU), "nucleos": nucleos, "nombre": det.CPUName, "w": r1(cpuW), "w_medida": m.CPUW != nil,
		"temp": temp, "fan_rpm": fan, "fan_pct": nil,
	}
	v["ram"] = map[string]any{"usado": m.RAMUsed, "total": m.RAMTotal}
	gpu := map[string]any{"ok": m.GPU != nil, "nombre": "", "pct": 0.0, "temp": 0.0, "w": 0.0, "vram_usado": 0, "vram_total": 0, "fan_rpm": nil, "fan_pct": nil}
	if g := m.GPU; g != nil {
		gpu["nombre"], gpu["pct"], gpu["temp"], gpu["w"], gpu["vram_usado"], gpu["vram_total"] = g.Name, g.Util, g.TempC, r1(g.PowerW), g.MemUsed, g.MemTotal
		if g.FanPct != nil {
			gpu["fan_pct"] = math.Round(*g.FanPct)
		}
	}
	v["gpu"] = gpu
	v["red"] = map[string]any{"rx": math.Round(m.NetRX), "tx": math.Round(m.NetTX)}

	// discos: "letra" es el punto de montaje en Linux; HA busca el de "/".
	type disco struct {
		Letra string `json:"letra"`
		Total uint64 `json:"total"`
		Libre uint64 `json:"libre"`
	}
	discos := []disco{}
	for _, d := range det.Disks {
		if d.Total > 0 {
			discos = append(discos, disco{d.Mount, d.Total, d.Total - min(d.Used, d.Total)})
		}
	}
	if !slices.ContainsFunc(discos, func(d disco) bool { return d.Letra == "/" }) && m.DiskTotal > 0 {
		discos = append([]disco{{"/", m.DiskTotal, m.DiskTotal - min(m.DiskUsed, m.DiskTotal)}}, discos...)
	}
	v["discos"] = discos

	// procs: agrupados por nombre, con el % sobre el total de la CPU (como consumo-pc).
	type proc struct {
		Nombre string  `json:"nombre"`
		CPU    float64 `json:"cpu"`
		Mem    uint64  `json:"mem"`
		N      int     `json:"n"`
	}
	ncpu := float64(max(len(det.Cores), 1))
	byName := map[string]*proc{}
	var procs []*proc
	for _, p := range det.Procs {
		q := byName[p.Name]
		if q == nil {
			q = &proc{Nombre: p.Name}
			byName[p.Name] = q
			procs = append(procs, q)
		}
		q.CPU += p.CPU / ncpu
		q.Mem += p.RSS
		q.N++
	}
	slices.SortStableFunc(procs, func(a, b *proc) int { return cmp.Compare(b.CPU, a.CPU) })
	if len(procs) > 8 {
		procs = procs[:8]
	}
	for _, p := range procs {
		p.CPU = r1(p.CPU)
	}
	if procs == nil {
		procs = []*proc{}
	}
	v["procs"] = procs
	return v
}
