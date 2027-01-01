package hosts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// fakeFirmware arma una imagen como la de esptool: encabezado, esp_app_desc_t y SHA-256 al final.
func fakeFirmware(chip uint16, seed byte, mark string) []byte {
	b := make([]byte, 600)
	b[0], b[23] = 0xE9, 1
	binary.LittleEndian.PutUint16(b[12:], chip)
	binary.LittleEndian.PutUint32(b[32:], 0xABCD5432)
	for i := range 32 {
		b[32+144+i] = seed
	}
	copy(b[400:], mark)
	sum := sha256.Sum256(b)
	return append(b, sum[:]...)
}

type devTest struct {
	t      *testing.T
	m      *Module
	ui     *http.ServeMux
	device http.Handler
	now    time.Time
	token  string
	logs   *[]core.LogLine
}

func devSetup(t *testing.T) *devTest {
	t.Helper()
	env, logs := testEnv(t)
	env.DataDir = t.TempDir()
	env.Settings.Set("hosts.device_listen", []byte(`"192.0.2.10:8790"`))
	d := &devTest{t: t, m: New(env).(*Module), ui: http.NewServeMux(), now: time.Unix(1_765_000_000, 0), logs: logs}
	d.m.now = func() time.Time { return d.now }
	d.m.Routes(d.ui)
	d.device = d.m.deviceHandler()
	w := req(d.ui, "POST", "/api/hosts/agents", "", []byte(`{"id":"eink","name":"E-ink","kind":"device"}`), false)
	var a agentInfo
	json.Unmarshal(w.Body.Bytes(), &a)
	if w.Code != 201 || a.DeviceURL != "http://192.0.2.10:8790" || a.Kind != kindDevice {
		t.Fatalf("alta: %d %s", w.Code, w.Body)
	}
	d.token = a.Token
	return d
}

func (d *devTest) push(p core.DevicePush) core.DeviceResponse {
	d.t.Helper()
	p.Chip = 5
	body, _ := json.Marshal(p)
	w := req(d.device, "POST", "/device/push", d.token, body, false)
	if w.Code != 200 {
		d.t.Fatalf("push: %d %s", w.Code, w.Body)
	}
	var r core.DeviceResponse
	json.Unmarshal(w.Body.Bytes(), &r)
	return r
}

func (d *devTest) summary() Summary {
	d.t.Helper()
	for _, s := range d.m.list() {
		if s.ID == "eink" {
			return s
		}
	}
	d.t.Fatal("no está la placa")
	return Summary{}
}

func (d *devTest) upload(b []byte, query string) (Firmware, *httptest.ResponseRecorder) {
	w := req(d.ui, "POST", "/api/hosts/eink/firmware"+query, "", b, false)
	var f Firmware
	json.Unmarshal(w.Body.Bytes(), &f)
	return f, w
}

func TestDevicePush(t *testing.T) {
	d := devSetup(t)
	temp := 41.5
	r := d.push(core.DevicePush{Firmware: "aaaa", Version: "v1", UptimeMS: 10_000, HeapTotal: 300, HeapFree: 200, TempC: &temp, RSSI: -60,
		Info: []core.DeviceField{{Name: "Imágenes", Value: "4"}},
		Logs: []core.DeviceLog{{MS: 4_000, Level: "warn", Msg: "hola"}, {MS: 5_000, Level: "raro", Msg: "x"}}, Dropped: 2})
	if r.Interval != 30 || r.Update != nil {
		t.Errorf("respuesta %+v", r)
	}
	s := d.summary()
	if s.Kind != kindDevice || !s.Online || s.Arch != "esp32-c3" || s.Device == nil || s.Device.RSSI != -60 || s.Metrics.RAMUsed != 100 || s.Latest != "" {
		t.Errorf("resumen %+v", s)
	}
	l := *d.logs
	if len(l) != 3 || l[0].TS != d.now.UnixMilli()-6_000 || l[0].Level != "warn" || l[0].Host != "eink" || l[1].Level != "info" || !strings.Contains(l[2].Msg, "2 líneas") {
		t.Errorf("logs %+v", l)
	}
	// Offline después de 3 intervalos de placa.
	d.now = d.now.Add(80 * time.Second)
	if !d.summary().Online {
		t.Error("todavía tiene que estar online")
	}
	d.now = d.now.Add(20 * time.Second)
	if d.summary().Online {
		t.Error("tiene que estar offline")
	}
}

func TestDeviceTokensAndSurface(t *testing.T) {
	d := devSetup(t)
	w := req(d.ui, "POST", "/api/hosts/agents", "", []byte(`{"id":"hub"}`), false)
	var agent agentInfo
	json.Unmarshal(w.Body.Bytes(), &agent)
	if c := req(d.device, "POST", "/device/push", agent.Token, []byte(`{}`), false).Code; c != 401 {
		t.Errorf("token de agente en el puerto de placas: %d", c)
	}
	if c := req(d.ui, "POST", "/api/hosts/push", d.token, []byte(`{}`), false).Code; c != 401 {
		t.Errorf("token de placa como agente: %d", c)
	}
	for _, p := range []string{"/", "/api/hosts", "/api/core/settings", "/api/hosts/eink/firmware"} {
		if c := req(d.device, "GET", p, d.token, nil, false).Code; c != 404 {
			t.Errorf("%s no tiene que estar en el puerto de las placas: %d", p, c)
		}
	}
	// Otra página abierta en el navegador no puede instalar nada.
	r := httptest.NewRequest("POST", "/api/hosts/eink/firmware?install=1", bytes.NewReader(fakeFirmware(5, 1, libraryMark)))
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	d.ui.ServeHTTP(rec, r)
	if rec.Code != 403 {
		t.Errorf("otro origen: %d", rec.Code)
	}
}

func TestDeviceNeedsAddress(t *testing.T) {
	env, _ := testEnv(t)
	m := New(env).(*Module)
	if _, err := m.createAgent("eink", "", kindDevice); err == nil {
		t.Error("sin hosts.device_listen no se puede dar de alta una placa")
	}
}

func TestFirmwareChecks(t *testing.T) {
	d := devSetup(t)
	d.push(core.DevicePush{Firmware: "aaaa", AppMax: 1000})
	broken := fakeFirmware(5, 1, libraryMark)
	broken[300] ^= 1
	big := fakeFirmware(5, 1, libraryMark)
	big = append(big[:600:600], make([]byte, 600)...)
	sum := sha256.Sum256(big)
	big = append(big, sum[:]...)
	for name, c := range map[string]struct {
		b    []byte
		want string
	}{
		"basura":       {[]byte("hola"), "no es un firmware.bin"},
		"dañado":       {broken, "dañado"},
		"otro chip":    {fakeFirmware(0, 1, libraryMark), "esp32-c3"},
		"sin librería": {fakeFirmware(5, 1, "nada"), "no incluye sentinel-esp"},
		"no entra":     {big, "no entra"},
	} {
		if _, w := d.upload(c.b, ""); w.Code != 400 || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	// Quedan los últimos; el que corre no se borra.
	running := fakeFirmware(5, 100, libraryMark)
	f, _ := d.upload(running, "")
	d.push(core.DevicePush{Firmware: f.ID})
	for i := range 8 {
		d.now = d.now.Add(time.Second)
		if _, w := d.upload(fakeFirmware(5, byte(i+1), libraryMark), ""); w.Code != 201 {
			t.Fatalf("subida: %s", w.Body)
		}
	}
	list, _ := d.m.firmwares("eink")
	if len(list) != keepFirmware+1 || list[len(list)-1].ID != f.ID {
		t.Errorf("quedaron %+v", list)
	}
	files, _ := os.ReadDir(d.m.env.DataDir + "/firmware/eink")
	if len(files) != keepFirmware+1 {
		t.Errorf("quedaron %d archivos", len(files))
	}
}

func TestFirmwareInstall(t *testing.T) {
	d := devSetup(t)
	bin := fakeFirmware(5, 0xAB, libraryMark)
	fw, w := d.upload(bin, "?install=1")
	if w.Code != 409 { // guardado, pero la placa nunca se conectó
		t.Fatalf("offline: %d %s", w.Code, w.Body)
	}
	fw.ID = strings.Repeat("ab", 8)
	path := "/device/firmware/" + fw.ID
	old := core.DevicePush{Firmware: "aaaa", UptimeMS: 600_000}
	d.push(old)
	if c := req(d.device, "GET", path, d.token, nil, false).Code; c != 404 {
		t.Errorf("no se pidió instalar y se bajó: %d", c)
	}
	install := func() {
		t.Helper()
		if w := req(d.ui, "POST", "/api/hosts/eink/firmware/"+fw.ID+"/install", "", nil, false); w.Code != 202 {
			t.Fatalf("instalar: %d %s", w.Code, w.Body)
		}
	}
	state := func(want, text string) {
		t.Helper()
		if u := d.summary().Update; u == nil || u.State != want || !strings.Contains(u.Error, text) {
			t.Fatalf("esperaba %s (%s): %+v", want, text, u)
		}
	}

	// Bien: baja el archivo entero y vuelve con el nuevo.
	install()
	r := d.push(old)
	if r.Update == nil || r.Update.ID != fw.ID || r.Interval != deviceWatch || r.Update.Size != int64(len(bin)) {
		t.Fatalf("oferta %+v", r)
	}
	if w := req(d.device, "GET", path, d.token, nil, false); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), bin) || w.Header().Get("Content-Length") != fmt.Sprint(len(bin)) {
		t.Fatalf("descarga: %d", w.Code)
	}
	if c := req(d.device, "GET", path, "snt_malo", nil, false).Code; c != 401 {
		t.Errorf("descarga con token malo: %d", c)
	}
	if r := d.push(core.DevicePush{Firmware: fw.ID, UptimeMS: 5_000}); r.Update != nil {
		t.Error("ya está instalado: no se ofrece más")
	}
	state(updDone, "")
	// El paso a paso: lo que cuenta el server y los logs de la placa, en orden y solo los de esta vez.
	d.now = d.now.Add(5 * time.Second)
	d.push(core.DevicePush{Firmware: fw.ID, UptimeMS: 10_000, Logs: []core.DeviceLog{{MS: 9_000, Level: "info", Msg: "firmware nuevo confirmado"}, {MS: -60_000, Level: "info", Msg: "vieja"}}})
	d.now = d.now.Add(time.Minute)
	d.push(core.DevicePush{Firmware: fw.ID, UptimeMS: 70_000, Logs: []core.DeviceLog{{MS: 69_000, Level: "info", Msg: "tarde"}}})
	var list struct{ Install *Install }
	json.Unmarshal(req(d.ui, "GET", "/api/hosts/eink/firmware", "", nil, false).Body.Bytes(), &list)
	if list.Install == nil || list.Install.State != updDone {
		t.Fatalf("instalación: %+v", list.Install)
	}
	var got []string
	for _, l := range list.Install.Log {
		got = append(got, l.Msg)
	}
	for i, want := range []string{"pedido: instalar", "ahora corre", "recibió el pedido", "empezó a bajar", "descarga completa", "instalado", "nuevo confirmado"} {
		if i >= len(got) || !strings.Contains(got[i], want) {
			t.Fatalf("paso %d, esperaba %q: %q", i, want, got)
		}
	}
	if len(got) != 7 || !list.Install.Log[6].Device {
		t.Errorf("líneas de más: %q", got)
	}

	// Error al bajar.
	d.push(old)
	install()
	bad := old
	bad.UpdateError = "se cortó"
	if r := d.push(bad); r.Update != nil {
		t.Error("después de un error no se reintenta solo")
	}
	state(updFailed, "se cortó")
	if in := d.m.installOf("eink"); in.State != updFailed || in.Log[len(in.Log)-1].Level != "error" {
		t.Errorf("la falla no quedó en el paso a paso: %+v", in)
	}

	// Vuelta atrás. Rejected queda del intento anterior: solo cuenta si reinició después del pedido.
	back := old
	back.Rejected = fw.ID
	install()
	if r := d.push(back); r.Update == nil {
		t.Fatal("un rechazo viejo no cancela el pedido nuevo")
	}
	d.now = d.now.Add(5 * time.Minute)
	back.UptimeMS = 3_000
	d.push(back)
	state(updFailed, "volvió al anterior")

	// Se apaga y no vuelve.
	install()
	d.now = d.now.Add(updateTimeout + time.Minute)
	d.m.expireUpdates()
	state(updFailed, "a tiempo")
}

func TestDevicesListen(t *testing.T) {
	env, _ := testEnv(t)
	var changed func(string)
	env.Settings.OnChange = func(_ string, fn func(string)) { changed = fn }
	m := New(env).(*Module)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.serveDevices(ctx)
	srv := httptest.NewServer(nil) // para conseguir un puerto libre
	addr := srv.Listener.Addr().String()
	srv.Close()
	env.Settings.Set("hosts.device_listen", []byte(`"`+addr+`"`))
	changed("hosts.device_listen")
	up := func() bool {
		r, err := http.Post("http://"+addr+"/device/push", "application/json", strings.NewReader("{}"))
		if err != nil {
			return false
		}
		r.Body.Close()
		return r.StatusCode == 401
	}
	wait := func(want bool) {
		t.Helper()
		for range 100 {
			if up() == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("esperaba escuchando=%v", want)
	}
	wait(true)
	env.Settings.Set("hosts.device_listen", []byte(`""`))
	changed("hosts.device_listen")
	wait(false)
}

func TestRepoCheck(t *testing.T) {
	ok := Repo{URL: " https://github.com/alguien/algo.git/", Dir: "/Home Projects/luz/", Branch: "main", Env: "c3"}
	if err := ok.check(); err != nil || ok.URL != "https://github.com/alguien/algo" || ok.Dir != "Home Projects/luz" {
		t.Errorf("%+v %v", ok, err)
	}
	u := "https://github.com/a/b"
	for _, r := range []Repo{{URL: "https://example.com/a/b"}, {URL: "--upload-pack=x"}, {URL: u + ";id"}, {URL: u, Branch: "--x"}, {URL: u, Dir: "../.."}, {URL: u, Env: "-t"}} {
		if r.check() == nil {
			t.Errorf("tiene que fallar: %+v", r)
		}
	}
}
