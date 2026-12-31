package hosts

// Puente hacia Home Assistant: GET /api/hosts/{id}/ha es un JSON chato con lo que un panel de
// HA suele mostrar de un equipo (lo que antes daba la integración Glances) y
// GET /api/hosts/{id}/ha-package.yaml arma un package de HA con sensores REST que lo leen.
//
// Discos por montaje, interfaces y sensores salen del detalle, que es caro y se mide solo si
// alguien mira. Cada pedido de HA deja al equipo "mirado por HA" por hosts.ha_hold segundos:
// mientras tanto se le pide el detalle al agente cada haRefresh (no en cada push ni cada 3 s
// como con una pestaña abierta) y el endpoint devuelve el último que llegó.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

// haRefresh: con HA mirando, el detalle se pide si el último tiene esto o más.
const haRefresh = 25 * time.Second

// haWait: cuánto espera el package al detalle si todavía no llegó ninguno (lo necesita para
// saber qué discos, interfaces y sensores tiene el equipo).
var haWait = 15 * time.Second

func (m *Module) haHold() time.Duration {
	return time.Duration(max(store.Int(m.env.Settings, "hosts.ha_hold", 120), 10)) * time.Second
}

// haLease marca al equipo como mirado por HA hasta dentro de hosts.ha_hold.
func (m *Module) haLease(id string) {
	until := m.now().Add(m.haHold())
	m.mu.Lock()
	m.haUntil[id] = until
	m.mu.Unlock()
}

// haWants: HA miró el equipo hace poco y el detalle que hay ya tiene haRefresh o más.
func (m *Module) haWants(id string) bool {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	until, ok := m.haUntil[id]
	if !ok {
		return false
	}
	if !now.Before(until) {
		delete(m.haUntil, id)
		return false
	}
	h := m.hosts[id]
	return h == nil || h.detail == nil || now.Unix()-h.detailTS >= int64(haRefresh/time.Second)
}

// ---------- GET /api/hosts/{id}/ha ----------

type haGPU struct {
	Name string  `json:"name"`
	Util float64 `json:"util"` // %
	Mem  float64 `json:"mem"`  // % de la VRAM
	Temp float64 `json:"temp"` // °C
	W    float64 `json:"w"`
}

type haIface struct {
	RX float64 `json:"rx"` // Mbit/s, como los muestra la integración Glances
	TX float64 `json:"tx"`
}

// haView es la respuesta de GET /api/hosts/{id}/ha. Un dato que el equipo no tiene (o todos,
// si está desconectado) va como null, para que HA lo deje sin valor y no en 0.
type haView struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	OS          string             `json:"os"`
	Online      bool               `json:"online"`
	TS          int64              `json:"ts"`        // último push, epoch en segundos
	DetailTS    int64              `json:"detail_ts"` // del detalle usado (0 = ninguno)
	CPU         *float64           `json:"cpu"`       // %
	Load1       *float64           `json:"load1"`
	RAM         *float64           `json:"ram"`  // %
	Swap        *float64           `json:"swap"` // %
	UptimeSince *string            `json:"uptime_since"`
	CPUTemp     *float64           `json:"cpu_temp"`
	FanRPM      *float64           `json:"fan_rpm"`
	GPU         *haGPU             `json:"gpu"`
	Disks       map[string]float64 `json:"disks"`   // montaje -> % usado
	Ifaces      map[string]haIface `json:"ifaces"`  // nombre -> Mbit/s
	Sensors     map[string]float64 `json:"sensors"` // temperaturas, °C
	Fans        map[string]float64 `json:"fans"`    // ventiladores, rpm
}

func round(f float64, dec int) float64 {
	p := math.Pow(10, float64(dec))
	return math.Round(f*p) / p
}

func pf(f float64) *float64 { return &f }

func pct(used, total uint64) *float64 {
	if total == 0 {
		return nil
	}
	return pf(round(float64(used)/float64(total)*100, 1))
}

func mbit(bps float64) float64 { return round(bps*8/1e6, 3) }

// buildHA arma la vista. boot es la hora de arranque ya estabilizada (ver Module.bootOf);
// det es el detalle, o nil si no hay uno al día. fan elige un ventilador por nombre.
func buildHA(s Summary, det *core.HostDetail, detTS, boot int64, fan string) haView {
	v := haView{ID: s.ID, Name: s.Name, OS: s.OS, Online: s.Online, TS: s.LastSeen,
		Disks: map[string]float64{}, Ifaces: map[string]haIface{}, Sensors: map[string]float64{}, Fans: map[string]float64{}}
	if !s.Online {
		return v
	}
	mt := s.Metrics
	if s.Kind != kindDevice {
		v.CPU = pf(round(mt.CPU, 1))
	}
	if s.OS != "windows" && s.Kind != kindDevice { // Windows no tiene carga promedio: null y no 0
		v.Load1 = pf(round(mt.Load1, 2))
	}
	v.RAM, v.Swap = pct(mt.RAMUsed, mt.RAMTotal), pct(mt.SwapUsed, mt.SwapTotal)
	if boot > 0 {
		t := time.Unix(boot, 0).UTC().Format(time.RFC3339)
		v.UptimeSince = &t
	}
	if mt.TempC != nil {
		v.CPUTemp = pf(round(*mt.TempC, 1))
	}
	if mt.FanRPM != nil {
		v.FanRPM = pf(math.Round(*mt.FanRPM))
	}
	if g := mt.GPU; g != nil {
		v.GPU = &haGPU{Name: g.Name, Util: round(g.Util, 1), Temp: round(g.TempC, 1), W: round(g.PowerW, 1)}
		if p := pct(g.MemUsed, g.MemTotal); p != nil {
			v.GPU.Mem = *p
		}
	}
	if det != nil {
		v.DetailTS = detTS
		for _, d := range det.Disks {
			if p := pct(d.Used, d.Total); p != nil {
				v.Disks[d.Mount] = *p
			}
		}
		for _, it := range det.Ifaces {
			v.Ifaces[it.Name] = haIface{RX: mbit(it.RX), TX: mbit(it.TX)}
		}
		for _, x := range det.Sensors {
			switch x.Kind {
			case "temp":
				v.Sensors[x.Name] = x.Value
			case "fan":
				v.Fans[x.Name] = x.Value
				if fan != "" && x.Name == fan {
					v.FanRPM = pf(math.Round(x.Value))
				}
			}
		}
	}
	// El disco raíz sale también del resumen, que llega en cada push.
	if _, ok := v.Disks["/"]; !ok && s.OS != "windows" {
		if p := pct(mt.DiskUsed, mt.DiskTotal); p != nil {
			v.Disks["/"] = *p
		}
	}
	return v
}

// bootOf devuelve la hora de arranque del equipo. Sale de último push - uptime, que baila un
// segundo de un push a otro: se mantiene la anterior salvo que cambie más de un minuto (se
// reinició), así el sensor de HA no cambia en cada lectura. Con m.mu tomado.
func (m *Module) bootOf(h *host) int64 {
	if h.Metrics.Uptime <= 0 || h.LastSeen == 0 {
		return 0
	}
	b := h.LastSeen - h.Metrics.Uptime
	if h.boot == 0 || b-h.boot > 60 || h.boot-b > 60 {
		h.boot = b
	}
	return h.boot
}

// haSnapshot toma lo necesario de un equipo. El detalle va solo si tiene hasta hosts.ha_hold
// de antigüedad (si es más viejo, nadie lo pidió en ese tiempo y ya no dice nada).
func (m *Module) haSnapshot(id, fan string) (haView, *core.HostDetail, bool) {
	now := m.now()
	hold := int64(m.haHold() / time.Second)
	m.mu.Lock()
	h := m.hosts[id]
	if h == nil {
		m.mu.Unlock()
		return haView{}, nil, false
	}
	s := m.summaryLocked(h, now)
	det, dts := h.detail, h.detailTS
	if det != nil && now.Unix()-dts > hold {
		det = nil
	}
	boot := m.bootOf(h)
	m.mu.Unlock()
	return buildHA(s, det, dts, boot, fan), det, true
}

func (m *Module) handleHA(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	m.mu.Lock()
	_, ok := m.hosts[id]
	m.mu.Unlock()
	if !ok {
		writeErr(w, http.StatusNotFound, "host desconocido")
		return
	}
	m.haLease(id)
	v, _, _ := m.haSnapshot(id, r.URL.Query().Get("fan"))
	writeJSON(w, http.StatusOK, v)
}

// ---------- GET /api/hosts/{id}/ha-package.yaml ----------

func (m *Module) handleHAPackage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	q := r.URL.Query()
	m.mu.Lock()
	_, ok := m.hosts[id]
	m.mu.Unlock()
	if !ok {
		writeErr(w, http.StatusNotFound, "host desconocido")
		return
	}
	scan := 30
	if s := q.Get("scan"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 10 || n > 3600 {
			writeErr(w, http.StatusBadRequest, "scan: segundos entre 10 y 3600")
			return
		}
		scan = n
	}
	base := strings.TrimRight(q.Get("url"), "/")
	if base == "" {
		scheme := "http"
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		writeErr(w, http.StatusBadRequest, "url: tiene que empezar con http:// o https://")
		return
	}

	// Sin detalle no se sabe qué discos, interfaces y sensores hay: se pide y se espera un poco.
	m.haLease(id)
	v, det, _ := m.haSnapshot(id, "")
	for deadline := time.Now().Add(haWait); det == nil && v.Online && time.Now().Before(deadline); {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
		v, det, _ = m.haSnapshot(id, "")
	}

	prefix := strings.TrimSpace(q.Get("prefix"))
	if prefix == "" {
		prefix = v.Name
	}
	blocks := []core.HARest{{
		Path:         "/api/hosts/" + id + "/ha",
		ScanInterval: scan,
		Sensors:      haHostSensors(v, det, prefix),
	}}
	if q.Get("tariff") != "0" && core.Hooks.HAExtra != nil {
		blocks = append(blocks, core.Hooks.HAExtra()...)
	}
	note := ""
	if det == nil {
		note = "El host no mandó el detalle a tiempo: faltan discos, interfaces y sensores. Generalo de nuevo en un rato."
	}
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(renderHAPackage(fmt.Sprintf("%s (%s)", v.Name, id), base, blocks, note))
}

// Plantillas de value_template. `default({}, true)` también cubre un null (equipo sin GPU,
// respuesta de error); `default(none)` deja el sensor sin valor en vez de 0.
func tplTop(key string) string { return "{{ value_json." + key + " | default(none) }}" }

func tplIn(obj, key string) string {
	return "{{ (value_json." + obj + " | default({}, true))[" + jinjaStr(key) + "] | default(none) }}"
}

func tplField(obj, field string) string {
	return "{{ (value_json." + obj + " | default({}, true))." + field + " | default(none) }}"
}

func tplIface(name, field string) string {
	return "{{ ((value_json.ifaces | default({}, true))[" + jinjaStr(name) + "] | default({}, true))." + field + " | default(none) }}"
}

func jinjaStr(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// Interfaces que no van al package: las de los contenedores y los puentes de Docker cambian
// con cada contenedor o red. Siguen estando en el endpoint.
var haSkipIfaces = []string{"veth", "br-", "docker", "lo"}

// haHostSensors arma los sensores de un equipo con los nombres de la integración Glances de
// HA ("<equipo> CPU usage", "<equipo> <montaje> disk usage", "<equipo> <interfaz> RX"...), así,
// con prefix igual al host que tenía Glances, los entity_id quedan iguales a los de antes.
// Unidades, device_class y state_class son los de Glances (homeassistant/components/glances).
func haHostSensors(v haView, det *core.HostDetail, prefix string) []core.HASensor {
	uid := "sentinel_" + slug(v.ID) + "_"
	var out []core.HASensor
	seen := map[string]bool{}
	add := func(s core.HASensor) {
		s.Name = prefix + " " + s.Name
		if seen[s.Name] {
			return
		}
		seen[s.Name] = true
		s.UniqueID = uid + s.UniqueID
		out = append(out, s)
	}
	const pctU, meas = "%", "measurement"
	add(core.HASensor{Name: "CPU usage", UniqueID: "cpu", Value: tplTop("cpu"), Unit: pctU, StateClass: meas, Icon: "mdi:cpu-64-bit"})
	add(core.HASensor{Name: "CPU load", UniqueID: "load1", Value: tplTop("load1"), StateClass: meas, Icon: "mdi:cpu-64-bit"})
	add(core.HASensor{Name: "Memory usage", UniqueID: "ram", Value: tplTop("ram"), Unit: pctU, StateClass: meas})
	add(core.HASensor{Name: "Swap usage", UniqueID: "swap", Value: tplTop("swap"), Unit: pctU, StateClass: meas})
	add(core.HASensor{Name: "Uptime", UniqueID: "uptime", Value: tplTop("uptime_since"), DeviceClass: "timestamp"})

	if g := v.GPU; g != nil {
		// Glances nombra la GPU "<modelo> (GPU nvidia0)"; Sentinel lee una sola, por NVML.
		l := g.Name + " (GPU nvidia0)"
		add(core.HASensor{Name: l + " processor usage", UniqueID: "gpu_util", Value: tplField("gpu", "util"), Unit: pctU, StateClass: meas})
		add(core.HASensor{Name: l + " memory usage", UniqueID: "gpu_mem", Value: tplField("gpu", "mem"), Unit: pctU, StateClass: meas})
		add(core.HASensor{Name: l + " temperature", UniqueID: "gpu_temp", Value: tplField("gpu", "temp"), Unit: "°C", DeviceClass: "temperature", StateClass: meas})
		add(core.HASensor{Name: l + " power", UniqueID: "gpu_w", Value: tplField("gpu", "w"), Unit: "W", DeviceClass: "power", StateClass: meas})
	}

	for _, mnt := range sortedKeys(v.Disks) {
		add(core.HASensor{Name: mnt + " disk usage", UniqueID: "disk_" + slugOr(mnt, "root"), Value: tplIn("disks", mnt), Unit: pctU, StateClass: meas})
	}
	for _, name := range sortedKeys(v.Ifaces) {
		if slices.ContainsFunc(haSkipIfaces, func(p string) bool { return name == p || p != "lo" && strings.HasPrefix(name, p) }) {
			continue
		}
		for _, dir := range []string{"rx", "tx"} {
			add(core.HASensor{Name: name + " " + strings.ToUpper(dir), UniqueID: "net_" + slug(name) + "_" + dir, Value: tplIface(name, dir),
				Unit: "Mbit/s", DeviceClass: "data_rate", StateClass: meas})
		}
	}

	var temps, fans []core.Sensor
	if det != nil {
		for _, x := range det.Sensors {
			if v.GPU != nil && x.Name == v.GPU.Name { // Windows repite la GPU entre los sensores
				continue
			}
			switch x.Kind {
			case "temp":
				temps = append(temps, x)
			case "fan":
				fans = append(fans, x)
			}
		}
	}
	tl, fl := glancesLabels(v.OS, temps), glancesLabels(v.OS, fans)
	for _, x := range temps {
		add(core.HASensor{Name: tl[x.Name] + " temperature", UniqueID: "temp_" + slug(x.Name), Value: tplIn("sensors", x.Name),
			Unit: "°C", DeviceClass: "temperature", StateClass: meas})
	}
	for _, x := range fans {
		add(core.HASensor{Name: fl[x.Name] + " fan speed", UniqueID: "fan_" + slug(x.Name), Value: tplIn("fans", x.Name),
			Unit: "rpm", StateClass: meas, Icon: "mdi:fan"})
	}
	// Sin sensores en el detalle (o sin detalle), la temperatura de CPU y el ventilador del resumen.
	if len(temps) == 0 && v.CPUTemp != nil {
		add(core.HASensor{Name: "CPU temperature", UniqueID: "cpu_temp", Value: tplTop("cpu_temp"), Unit: "°C", DeviceClass: "temperature", StateClass: meas})
	}
	if len(fans) == 0 && v.FanRPM != nil {
		add(core.HASensor{Name: "Fan speed", UniqueID: "fan_rpm", Value: tplTop("fan_rpm"), Unit: "rpm", StateClass: meas, Icon: "mdi:fan"})
	}
	return out
}

var unlabeled = regexp.MustCompile(`^(temp|fan|in|power|curr)\d+$`)

// glancesLabels traduce los nombres de sensores de Sentinel a las etiquetas de Glances. En
// Linux, Sentinel los nombra "<chip> <etiqueta>" (hwmon); Glances usa la etiqueta sola, o
// "<chip> <n>" si el sensor no tiene etiqueta (n cuenta desde 0 dentro del chip), y a una
// etiqueta repetida le suma " <n>" (desde 1 por chip). En otros sistemas, el nombre tal cual.
func glancesLabels(os string, list []core.Sensor) map[string]string {
	out := map[string]string{}
	if os != "linux" {
		for _, x := range list {
			out[x.Name] = x.Name
		}
		return out
	}
	used := map[string]bool{}
	pos, dup := map[string]int{}, map[string]int{}
	for _, x := range list {
		chip, label, ok := strings.Cut(x.Name, " ")
		if !ok {
			out[x.Name] = x.Name
			continue
		}
		i := pos[chip]
		pos[chip]++
		switch {
		case unlabeled.MatchString(label):
			label = chip + " " + strconv.Itoa(i)
		case used[label]:
			dup[chip]++
			label += " " + strconv.Itoa(dup[chip])
		}
		used[label] = true
		out[x.Name] = label
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

var accents = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n", "ç", "c", "à", "a", "è", "e", "ì", "i", "ò", "o", "ù", "u")

// slug hace lo que util.slugify de HA (python-slugify con "_"): minúsculas, sin tildes ni
// apóstrofos, y todo lo que no es letra o número pasa a un "_", sin repetir ni en los bordes.
// HA arma el entity_id de un sensor nuevo con sensor.<slug del nombre>.
func slug(s string) string {
	s = accents.Replace(strings.ToLower(s))
	var b strings.Builder
	sep := false
	for _, r := range s {
		switch {
		case r == '\'':
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if sep && b.Len() > 0 {
				b.WriteByte('_')
			}
			sep = false
			b.WriteRune(r)
		default:
			sep = true
		}
	}
	return b.String()
}

func slugOr(s, def string) string {
	if x := slug(s); x != "" {
		return x
	}
	return def
}

// EntityID es el entity_id que HA le da a un sensor nuevo con ese nombre.
func EntityID(name string) string { return "sensor." + slugOr(name, "unknown") }

// yamlStr: una cadena de JSON es una cadena entre comillas dobles válida en YAML.
func yamlStr(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// renderHAPackage escribe el package: un bloque `rest:` por recurso. Al lado de cada nombre va
// el entity_id que le va a dar HA, para compararlo con los que usan los paneles.
func renderHAPackage(title, base string, blocks []core.HARest, note string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "# Sentinel %s → Home Assistant: %s\n", core.Version, title)
	b.WriteString("# Copialo a config/packages/ (con `homeassistant: packages: !include_dir_named packages`\n")
	b.WriteString("# en configuration.yaml), quitá la integración Glances de ese equipo y reiniciá HA.\n")
	if note != "" {
		fmt.Fprintf(&b, "# Ojo: %s\n", note)
	}
	b.WriteString("rest:\n")
	for _, blk := range blocks {
		fmt.Fprintf(&b, "  - resource: %s\n", yamlStr(base+blk.Path))
		fmt.Fprintf(&b, "    scan_interval: %d\n", blk.ScanInterval)
		b.WriteString("    timeout: 10\n")
		b.WriteString("    sensor:\n")
		for _, s := range blk.Sensors {
			fmt.Fprintf(&b, "      - name: %s # %s\n", yamlStr(s.Name), EntityID(s.Name))
			fmt.Fprintf(&b, "        unique_id: %s\n", yamlStr(s.UniqueID))
			fmt.Fprintf(&b, "        value_template: %s\n", yamlStr(s.Value))
			for _, kv := range [][2]string{{"unit_of_measurement", s.Unit}, {"device_class", s.DeviceClass}, {"state_class", s.StateClass}, {"icon", s.Icon}} {
				if kv[1] != "" {
					fmt.Fprintf(&b, "        %s: %s\n", kv[0], yamlStr(kv[1]))
				}
			}
		}
	}
	return b.Bytes()
}
