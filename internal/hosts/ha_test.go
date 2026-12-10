package hosts

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// fakeDetail es el detalle de un equipo Linux de ejemplo (nombres de sensores como los arma
// sysinfo: "<chip de hwmon> <etiqueta>").
func fakeDetail() *core.HostDetail {
	return &core.HostDetail{
		CPUName: "CPU de prueba",
		Disks: []core.Disk{
			{Mount: "/", Used: 25, Total: 100},
			{Mount: "/mnt/data", Used: 1, Total: 3},
		},
		Ifaces: []core.Iface{
			{Name: "eth0", Up: true, RX: 1_000_000, TX: 250_000},
			{Name: "wg0", Up: true, RX: 125_000, TX: 0},
			{Name: "veth1234", Up: true, RX: 10},
			{Name: "br-0123abcd", Up: true, RX: 10},
		},
		Sensors: []core.Sensor{
			{Name: "coretemp Core 0", Kind: "temp", Value: 48, Unit: "°C"},
			{Name: "coretemp Package id 0", Kind: "temp", Value: 51.5, Unit: "°C"},
			{Name: "nvme Composite", Kind: "temp", Value: 41, Unit: "°C"},
			{Name: "acpitz temp1", Kind: "temp", Value: 27.8, Unit: "°C"},
			{Name: "acpitz temp2", Kind: "temp", Value: 29.8, Unit: "°C"},
			{Name: "it8720 fan1", Kind: "fan", Value: 1100, Unit: "rpm"},
			{Name: "it8720 fan2", Kind: "fan", Value: 0, Unit: "rpm"},
			{Name: "it8720 in0", Kind: "voltage", Value: 1.2, Unit: "V"},
		},
	}
}

func fakeMetrics(uptime int64) core.HostMetrics {
	temp, fan := 50.0, 1100.0
	return core.HostMetrics{
		CPU: 12.345, Load1: 0.678, RAMUsed: 1 << 30, RAMTotal: 4 << 30, SwapUsed: 0, SwapTotal: 2 << 30,
		TempC: &temp, FanRPM: &fan, DiskUsed: 25, DiskTotal: 100, Uptime: uptime,
		GPU: &core.GPUMetrics{Name: "NVIDIA GeForce RTX 3060", Util: 7, TempC: 45, MemUsed: 3 << 30, MemTotal: 12 << 30, PowerW: 21.37},
	}
}

func haGet(t *testing.T, h http.Handler, url string) haView {
	t.Helper()
	w := req(h, "GET", url, "", nil, false)
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", url, w.Code, w.Body)
	}
	var v haView
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestHAEndpoint(t *testing.T) {
	env, _ := testEnv(t)
	m := New(env).(*Module)
	now := time.Unix(1_765_000_000, 0)
	m.now = func() time.Time { return now }
	mux := http.NewServeMux()
	m.Routes(mux)

	if c := req(mux, "GET", "/api/hosts/nada/ha", "", nil, false).Code; c != 404 {
		t.Errorf("equipo desconocido: %d", c)
	}
	m.Accept(core.AgentPayload{ID: "server", Hostname: "srv", OS: "linux", Metrics: fakeMetrics(3600), Detail: fakeDetail()})

	v := haGet(t, mux, "/api/hosts/server/ha")
	if !v.Online || *v.CPU != 12.3 || *v.Load1 != 0.68 || *v.RAM != 25 || *v.Swap != 0 || *v.CPUTemp != 50 || *v.FanRPM != 1100 {
		t.Errorf("resumen: %+v", v)
	}
	if want := time.Unix(now.Unix()-3600, 0).UTC().Format(time.RFC3339); v.UptimeSince == nil || *v.UptimeSince != want {
		t.Errorf("uptime_since %v, quiero %s", v.UptimeSince, want)
	}
	if v.GPU == nil || v.GPU.Mem != 25 || v.GPU.W != 21.4 {
		t.Errorf("gpu %+v", v.GPU)
	}
	if v.Disks["/"] != 25 || v.Disks["/mnt/data"] != 33.3 {
		t.Errorf("discos %v", v.Disks)
	}
	if v.Ifaces["eth0"] != (haIface{RX: 8, TX: 2}) || v.Ifaces["wg0"].RX != 1 {
		t.Errorf("interfaces (Mbit/s) %v", v.Ifaces)
	}
	if v.Sensors["nvme Composite"] != 41 || v.Fans["it8720 fan2"] != 0 || len(v.Sensors) != 5 || len(v.Fans) != 2 {
		t.Errorf("sensores %v ventiladores %v", v.Sensors, v.Fans)
	}
	if v := haGet(t, mux, "/api/hosts/server/ha?fan=it8720+fan2"); *v.FanRPM != 0 {
		t.Errorf("ventilador por nombre: %v", *v.FanRPM)
	}

	// La hora de arranque no baila con el segundo de diferencia entre pushes.
	now = now.Add(10 * time.Second)
	m.Accept(core.AgentPayload{ID: "server", OS: "linux", Metrics: fakeMetrics(3611)})
	if v2 := haGet(t, mux, "/api/hosts/server/ha"); *v2.UptimeSince != *v.UptimeSince {
		t.Errorf("uptime_since cambió: %s → %s", *v.UptimeSince, *v2.UptimeSince)
	}
	// Se reinició: cambia.
	now = now.Add(10 * time.Second)
	m.Accept(core.AgentPayload{ID: "server", OS: "linux", Metrics: fakeMetrics(5)})
	if v2 := haGet(t, mux, "/api/hosts/server/ha"); *v2.UptimeSince == *v.UptimeSince {
		t.Error("uptime_since tendría que cambiar al reiniciarse")
	}

	// Desconectado: todo null, nada en 0.
	now = now.Add(time.Hour)
	if v := haGet(t, mux, "/api/hosts/server/ha"); v.Online || v.CPU != nil || v.RAM != nil || len(v.Disks) != 0 || v.UptimeSince != nil {
		t.Errorf("desconectado: %+v", v)
	}
}

// TestHALease: un pedido de HA mantiene vivo el detalle (sin apurar al agente) hasta
// hosts.ha_hold después del último pedido; después se deja de pedir.
func TestHALease(t *testing.T) {
	env, _ := testEnv(t)
	m := New(env).(*Module)
	now := time.Unix(1_765_000_000, 0)
	m.now = func() time.Time { return now }
	mux := http.NewServeMux()
	m.Routes(mux)
	push := func(det *core.HostDetail) core.AgentResponse {
		return m.Accept(core.AgentPayload{ID: "hub", OS: "linux", Metrics: fakeMetrics(100), Detail: det})
	}

	if push(nil).Detail {
		t.Fatal("sin nadie mirando no se pide el detalle")
	}
	v := haGet(t, mux, "/api/hosts/hub/ha")
	if v.DetailTS != 0 || len(v.Sensors) != 0 || v.Disks["/"] != 25 {
		t.Errorf("sin detalle todavía: %+v", v) // el disco raíz sale del resumen
	}
	r := push(nil)
	if !r.Detail || r.Interval != 10 {
		t.Fatalf("con HA mirando: %+v (detalle sí, intervalo normal)", r)
	}
	now = now.Add(10 * time.Second)
	push(fakeDetail())
	if v := haGet(t, mux, "/api/hosts/hub/ha"); v.DetailTS != now.Unix() || len(v.Sensors) != 5 {
		t.Errorf("último detalle: %+v", v)
	}
	// El detalle recién llegado alcanza: no se vuelve a pedir hasta que tenga 25 s.
	now = now.Add(10 * time.Second)
	if push(nil).Detail {
		t.Error("detalle de 10 s: no hace falta otro")
	}
	now = now.Add(20 * time.Second)
	if !push(nil).Detail {
		t.Error("detalle de 30 s: hay que pedir otro")
	}
	// Sin pedidos de HA por más de hosts.ha_hold (120 s): se suelta.
	now = now.Add(2 * time.Minute)
	if push(nil).Detail {
		t.Error("pasó hosts.ha_hold: no se pide más")
	}
	if _, ok := m.haUntil["hub"]; ok {
		t.Error("el lease vencido tendría que borrarse")
	}
	// El detalle viejo ya no se devuelve.
	if v := haGet(t, mux, "/api/hosts/hub/ha"); v.DetailTS != 0 || len(v.Ifaces) != 0 {
		t.Errorf("detalle vencido: %+v", v)
	}
	// Con hosts.ha_hold más largo, el lease dura más.
	env.Settings.Set("hosts.ha_hold", []byte("600"))
	haGet(t, mux, "/api/hosts/hub/ha")
	now = now.Add(5 * time.Minute)
	if !push(nil).Detail {
		t.Error("hosts.ha_hold de 600 s: sigue vivo a los 5 minutos")
	}
}

type haPackage struct {
	Rest []struct {
		Resource     string `yaml:"resource"`
		ScanInterval int    `yaml:"scan_interval"`
		Timeout      int    `yaml:"timeout"`
		Sensor       []struct {
			Name          string `yaml:"name"`
			UniqueID      string `yaml:"unique_id"`
			ValueTemplate string `yaml:"value_template"`
			Unit          string `yaml:"unit_of_measurement"`
			DeviceClass   string `yaml:"device_class"`
			StateClass    string `yaml:"state_class"`
		} `yaml:"sensor"`
	} `yaml:"rest"`
}

func TestHAPackage(t *testing.T) {
	env, _ := testEnv(t)
	m := New(env).(*Module)
	now := time.Unix(1_765_000_000, 0)
	m.now = func() time.Time { return now }
	mux := http.NewServeMux()
	m.Routes(mux)
	old := core.Hooks.HAExtra
	t.Cleanup(func() { core.Hooks.HAExtra = old })
	core.Hooks.HAExtra = func() []core.HARest {
		return []core.HARest{{Path: "/api/billing/tariff", ScanInterval: 900, Sensors: []core.HASensor{
			{Name: "Sentinel precio del kWh", UniqueID: "sentinel_billing_kwh_price", Value: "{{ value_json.x | default(none) }}", Unit: "ARS/kWh", StateClass: "measurement"}}}}
	}
	m.Accept(core.AgentPayload{ID: "server", Hostname: "srv", OS: "linux", Metrics: fakeMetrics(3600), Detail: fakeDetail()})

	w := req(mux, "GET", "/api/hosts/server/ha-package.yaml?prefix=example.lan&url=http://192.0.2.10:8787/&scan=45", "", nil, false)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/yaml") {
		t.Fatalf("package: %d %s", w.Code, w.Body)
	}
	var pkg haPackage
	if err := yaml.Unmarshal(w.Body.Bytes(), &pkg); err != nil {
		t.Fatalf("YAML inválido: %v\n%s", err, w.Body)
	}
	if len(pkg.Rest) != 2 {
		t.Fatalf("bloques rest: %d", len(pkg.Rest))
	}
	host := pkg.Rest[0]
	if host.Resource != "http://192.0.2.10:8787/api/hosts/server/ha" || host.ScanInterval != 45 || host.Timeout != 10 {
		t.Errorf("recurso: %+v", host)
	}
	if pkg.Rest[1].Resource != "http://192.0.2.10:8787/api/billing/tariff" || pkg.Rest[1].Sensor[0].Unit != "ARS/kWh" {
		t.Errorf("tarifa: %+v", pkg.Rest[1])
	}

	type info struct{ unit, class, state string }
	got := map[string]info{}
	uids := map[string]bool{}
	for _, s := range host.Sensor {
		id := EntityID(s.Name)
		if _, dup := got[id]; dup {
			t.Errorf("entity_id repetido: %s", id)
		}
		got[id] = info{s.Unit, s.DeviceClass, s.StateClass}
		if uids[s.UniqueID] || !strings.HasPrefix(s.UniqueID, "sentinel_server_") {
			t.Errorf("unique_id %q", s.UniqueID)
		}
		uids[s.UniqueID] = true
		if !strings.HasSuffix(s.ValueTemplate, "| default(none) }}") {
			t.Errorf("%s: value_template sin default(none): %s", s.Name, s.ValueTemplate)
		}
		// El entity_id va comentado al lado del nombre.
		if !strings.Contains(w.Body.String(), "# "+id+"\n") {
			t.Errorf("falta el comentario con %s", id)
		}
	}
	// Los mismos entity_id que daba la integración Glances con host "example.lan".
	want := map[string]info{
		"sensor.example_lan_cpu_usage":                                           {"%", "", "measurement"},
		"sensor.example_lan_cpu_load":                                            {"", "", "measurement"},
		"sensor.example_lan_memory_usage":                                        {"%", "", "measurement"},
		"sensor.example_lan_swap_usage":                                          {"%", "", "measurement"},
		"sensor.example_lan_uptime":                                              {"", "timestamp", ""},
		"sensor.example_lan_disk_usage":                                          {"%", "", "measurement"},
		"sensor.example_lan_mnt_data_disk_usage":                                 {"%", "", "measurement"},
		"sensor.example_lan_eth0_rx":                                             {"Mbit/s", "data_rate", "measurement"},
		"sensor.example_lan_eth0_tx":                                             {"Mbit/s", "data_rate", "measurement"},
		"sensor.example_lan_wg0_rx":                                              {"Mbit/s", "data_rate", "measurement"},
		"sensor.example_lan_wg0_tx":                                              {"Mbit/s", "data_rate", "measurement"},
		"sensor.example_lan_composite_temperature":                               {"°C", "temperature", "measurement"},
		"sensor.example_lan_package_id_0_temperature":                            {"°C", "temperature", "measurement"},
		"sensor.example_lan_core_0_temperature":                                  {"°C", "temperature", "measurement"},
		"sensor.example_lan_acpitz_0_temperature":                                {"°C", "temperature", "measurement"},
		"sensor.example_lan_acpitz_1_temperature":                                {"°C", "temperature", "measurement"},
		"sensor.example_lan_it8720_0_fan_speed":                                  {"rpm", "", "measurement"},
		"sensor.example_lan_it8720_1_fan_speed":                                  {"rpm", "", "measurement"},
		"sensor.example_lan_nvidia_geforce_rtx_3060_gpu_nvidia0_processor_usage": {"%", "", "measurement"},
		"sensor.example_lan_nvidia_geforce_rtx_3060_gpu_nvidia0_memory_usage":    {"%", "", "measurement"},
		"sensor.example_lan_nvidia_geforce_rtx_3060_gpu_nvidia0_temperature":     {"°C", "temperature", "measurement"},
		"sensor.example_lan_nvidia_geforce_rtx_3060_gpu_nvidia0_power":           {"W", "power", "measurement"},
	}
	for id, wi := range want {
		if gi, ok := got[id]; !ok {
			t.Errorf("falta %s", id)
		} else if gi != wi {
			t.Errorf("%s: %+v, quiero %+v", id, gi, wi)
		}
	}
	for id := range got {
		if _, ok := want[id]; !ok {
			t.Errorf("sobra %s", id)
		}
	}

	// Sin prefix, el nombre del equipo; sin tarifa, un solo bloque.
	w = req(mux, "GET", "/api/hosts/server/ha-package.yaml?tariff=0", "", nil, false)
	pkg = haPackage{}
	if err := yaml.Unmarshal(w.Body.Bytes(), &pkg); err != nil || len(pkg.Rest) != 1 {
		t.Fatalf("sin tarifa: %v %d", err, len(pkg.Rest))
	}
	if pkg.Rest[0].Resource != "http://example.com/api/hosts/server/ha" || EntityID(pkg.Rest[0].Sensor[0].Name) != "sensor.srv_cpu_usage" {
		t.Errorf("por defecto: %+v", pkg.Rest[0])
	}
	if c := req(mux, "GET", "/api/hosts/server/ha-package.yaml?scan=2", "", nil, false).Code; c != 400 {
		t.Errorf("scan inválido: %d", c)
	}
	if c := req(mux, "GET", "/api/hosts/server/ha-package.yaml?url=ftp://x", "", nil, false).Code; c != 400 {
		t.Errorf("url inválida: %d", c)
	}
}

// TestHAPackageNoDetail: si el equipo no manda el detalle a tiempo, el package sale igual,
// con lo del resumen y un aviso.
func TestHAPackageNoDetail(t *testing.T) {
	env, _ := testEnv(t)
	m := New(env).(*Module)
	mux := http.NewServeMux()
	m.Routes(mux)
	old := haWait
	haWait = 0
	t.Cleanup(func() { haWait = old })
	m.Accept(core.AgentPayload{ID: "server", Hostname: "srv", OS: "windows", Metrics: fakeMetrics(60)})
	w := req(mux, "GET", "/api/hosts/server/ha-package.yaml?tariff=0", "", nil, false)
	var pkg haPackage
	if err := yaml.Unmarshal(w.Body.Bytes(), &pkg); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range pkg.Rest[0].Sensor {
		ids = append(ids, EntityID(s.Name))
	}
	for _, id := range []string{"sensor.srv_cpu_temperature", "sensor.srv_fan_speed"} {
		if !slices.Contains(ids, id) {
			t.Errorf("falta %s en %v", id, ids)
		}
	}
	if v := haGet(t, mux, "/api/hosts/server/ha"); v.Load1 != nil || v.Disks["/"] != 0 {
		t.Errorf("windows: sin carga promedio ni disco /: %+v", v)
	}
	if !strings.Contains(w.Body.String(), "# Ojo:") {
		t.Error("falta el aviso de que no llegó el detalle")
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"example.lan / disk usage":             "example_lan_disk_usage",
		"Ventilación del día":                  "ventilacion_del_dia",
		"  Model (GPU nvidia0) memory usage  ": "model_gpu_nvidia0_memory_usage",
		"it's":                                 "its",
		"/":                                    "",
		"example.lan NVIDIA GeForce RTX 3060 (GPU nvidia0) temperature": "example_lan_nvidia_geforce_rtx_3060_gpu_nvidia0_temperature",
	} {
		if got := slug(in); got != want {
			t.Errorf("slug(%q) = %q, quiero %q", in, got, want)
		}
	}
	if EntityID("/") != "sensor.unknown" {
		t.Error(`HA usa "unknown" si el slug queda vacío`)
	}
}

func TestGlancesLabels(t *testing.T) {
	l := glancesLabels("linux", []core.Sensor{
		{Name: "nvme Composite"}, {Name: "nvme Sensor 1"}, {Name: "nvme2 Composite"}, {Name: "acpitz temp1"}, {Name: "CPU"},
	})
	want := map[string]string{"nvme Composite": "Composite", "nvme Sensor 1": "Sensor 1", "nvme2 Composite": "Composite 1", "acpitz temp1": "acpitz 0", "CPU": "CPU"}
	for k, v := range want {
		if l[k] != v {
			t.Errorf("%q → %q, quiero %q", k, l[k], v)
		}
	}
	if l := glancesLabels("windows", []core.Sensor{{Name: "Ventilador CPU"}}); l["Ventilador CPU"] != "Ventilador CPU" {
		t.Errorf("windows: %v", l)
	}
}
