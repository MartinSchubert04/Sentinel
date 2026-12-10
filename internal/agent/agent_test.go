package agent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/sysinfo"
)

// fill pone un valor distinto de cero en cada campo (también en los punteros), así un campo
// nuevo en el contrato que appendMetrics no escriba hace fallar la comparación.
func fill(v reflect.Value, n *float64) {
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), n)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			fill(v.Field(i), n)
		}
	case reflect.Float64:
		*n += 1.25
		v.SetFloat(*n)
	case reflect.Uint64:
		*n++
		v.SetUint(uint64(*n) << 20)
	case reflect.Int, reflect.Int64:
		*n++
		v.SetInt(int64(*n))
	case reflect.String:
		v.SetString("GPU \"x\"\t1")
	}
}

func TestEncodeMatchesStd(t *testing.T) {
	var p core.AgentPayload
	n := 0.0
	fill(reflect.ValueOf(&p).Elem(), &n)
	p.Detail = &core.HostDetail{CPUName: "x", Cores: []float64{1.5}, RAM: map[string]uint64{"kernel": 1}}
	p.Logs = []core.LogLine{{TS: 1, Host: "hub", Source: "journald", Level: "info", Msg: "hola"}}
	for _, withOptional := range []bool{true, false} {
		if !withOptional {
			p.Metrics.TempC, p.Metrics.CPUW, p.Metrics.GPU, p.Metrics.FanRPM, p.Detail, p.Logs, p.Security = nil, nil, nil, nil, nil, nil, nil
		}
		mine, err := appendPayload(nil, &p)
		if err != nil {
			t.Fatal(err)
		}
		std, _ := json.Marshal(&p)
		var a, b any
		if err := json.Unmarshal(mine, &a); err != nil {
			t.Fatalf("JSON inválido: %v\n%s", err, mine)
		}
		json.Unmarshal(std, &b)
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("difiere de encoding/json:\n mío %s\n std %s", mine, std)
		}
	}
}

func TestEncodeAllocs(t *testing.T) {
	var p core.AgentPayload
	n := 0.0
	fill(reflect.ValueOf(&p).Elem(), &n)
	p.Detail, p.Logs, p.Security = nil, nil, nil
	buf := make([]byte, 0, 4096)
	if a := testing.AllocsPerRun(100, func() { buf, _ = appendPayload(buf[:0], &p) }); a != 0 {
		t.Fatalf("appendPayload asigna %v veces", a)
	}
}

func BenchmarkEncodeHand(b *testing.B) {
	var p core.AgentPayload
	n := 0.0
	fill(reflect.ValueOf(&p).Elem(), &n)
	p.Detail, p.Logs, p.Security = nil, nil, nil
	buf := make([]byte, 0, 4096)
	b.ReportAllocs()
	for b.Loop() {
		buf, _ = appendPayload(buf[:0], &p)
	}
}

func BenchmarkEncodeStd(b *testing.B) {
	var p core.AgentPayload
	n := 0.0
	fill(reflect.ValueOf(&p).Elem(), &n)
	p.Detail, p.Logs, p.Security = nil, nil, nil
	b.ReportAllocs()
	for b.Loop() {
		json.Marshal(&p)
	}
}

func TestParseJournalLine(t *testing.T) {
	line := `{"__CURSOR":"s=a;i=1","__REALTIME_TIMESTAMP":"1765000000123456","PRIORITY":"3","_SYSTEMD_UNIT":"docker.service","SYSLOG_IDENTIFIER":"dockerd","_PID":"812","MESSAGE":"falló algo"}` + "\n"
	it, ok := parseJournalLine([]byte(line), "hub")
	want := core.LogLine{TS: 1765000000123, Host: "hub", Source: "journald", Unit: "docker.service", Level: "error",
		Msg: "falló algo", Fields: map[string]string{"pid": "812", "identifier": "dockerd"}}
	if !ok || it.cursor != "s=a;i=1" || !reflect.DeepEqual(it.line, want) {
		t.Fatalf("línea = %+v %q", it.line, it.cursor)
	}
	// MESSAGE como bytes (no UTF-8), unidad de usuario y contenedor
	line = `{"__CURSOR":"c","__REALTIME_TIMESTAMP":"1000","PRIORITY":"6","_SYSTEMD_UNIT":"user@1000.service","_SYSTEMD_USER_UNIT":"touchkio.service","MESSAGE":[104,111,108,97,255]}`
	it, ok = parseJournalLine([]byte(line), "hub")
	if !ok || it.line.Unit != "touchkio.service" || it.line.Msg != "hola�" || it.line.Level != "info" {
		t.Fatalf("línea = %+v", it.line)
	}
	line = `{"__CURSOR":"c","PRIORITY":"4","CONTAINER_NAME":"web","_SYSTEMD_UNIT":"docker.service","MESSAGE":"` + strings.Repeat("x", maxMsgBytes+10) + `"}`
	it, _ = parseJournalLine([]byte(line), "hub")
	if it.line.Unit != "web" || it.line.Source != "docker" || it.line.Level != "warn" || len(it.line.Msg) > maxMsgBytes+4 {
		t.Fatalf("contenedor o corte: unit %q level %q largo %d", it.line.Unit, it.line.Level, len(it.line.Msg))
	}
	if _, ok := parseJournalLine([]byte(`{"MESSAGE":"sin cursor"}`), "hub"); ok {
		t.Fatal("aceptó una línea sin cursor")
	}
}

func TestPrioLevel(t *testing.T) {
	want := []string{"crit", "crit", "crit", "error", "warn", "notice", "info", "debug"}
	for i, w := range want {
		if got := prioLevel(string(rune('0' + i))); got != w {
			t.Errorf("prioridad %d = %s, quería %s", i, got, w)
		}
	}
}

// receptor de prueba: cuenta conexiones y pushes, valida el payload.
func testServer(t *testing.T, h func(w http.ResponseWriter, p core.AgentPayload)) (*httptest.Server, *atomic.Int32) {
	var conns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/base/api/hosts/push" || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		var p core.AgentPayload
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&p); err != nil {
			t.Errorf("payload: %v", err)
		}
		h(w, p)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	return srv, &conns
}

func TestClientKeepAliveAndChunked(t *testing.T) {
	srv, conns := testServer(t, func(w http.ResponseWriter, p core.AgentPayload) {
		if p.ID == "chunked" {
			w.Write([]byte(`{"interval":`))
			w.(http.Flusher).Flush() // fuerza Transfer-Encoding: chunked
			w.Write([]byte(`30,"detail":true}`))
			return
		}
		io.WriteString(w, `{"interval":10,"detail":false,"logs":true}`)
	})
	srv.Start()
	defer srv.Close()
	c, err := newClient(srv.URL+"/base/", "tok", "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	p := &core.AgentPayload{ID: "hub"}
	for i := 0; i < 3; i++ {
		r, err := c.push(p)
		if err != nil || r != (core.AgentResponse{Interval: 10, Logs: true}) {
			t.Fatalf("push %d: %+v %v", i, r, err)
		}
	}
	p.ID = "chunked"
	if r, err := c.push(p); err != nil || r != (core.AgentResponse{Interval: 30, Detail: true}) {
		t.Fatalf("chunked: %+v %v", r, err)
	}
	if n := conns.Load(); n != 1 {
		t.Fatalf("%d conexiones; con keep-alive tendría que ser 1", n)
	}
	// El server cierra las conexiones ociosas: el cliente reconecta solo.
	srv.CloseClientConnections()
	p.ID = "hub"
	if _, err := c.push(p); err != nil {
		t.Fatalf("después de cerrar: %v", err)
	}
}

func TestClientAuthAndTLS(t *testing.T) {
	srv, _ := testServer(t, func(w http.ResponseWriter, p core.AgentPayload) { io.WriteString(w, `{"interval":5}`) })
	srv.StartTLS()
	defer srv.Close()
	// Sin la CA del server de prueba, el certificado no valida.
	c, _ := newClient(srv.URL+"/base", "tok", "")
	if _, err := c.push(&core.AgentPayload{}); err == nil {
		t.Fatal("aceptó un certificado sin CA")
	}
	c.tls.RootCAs = srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	if r, err := c.push(&core.AgentPayload{}); err != nil || r.Interval != 5 {
		t.Fatalf("https: %+v %v", r, err)
	}
	c2, _ := newClient(srv.URL+"/base", "malo", "")
	c2.tls.RootCAs = c.tls.RootCAs
	if _, err := c2.push(&core.AgentPayload{}); err != errAuth {
		t.Fatalf("token malo: %v", err)
	}
}

func TestParseTarget(t *testing.T) {
	tg, err := parseTarget("https://sentinel.example.ts.net", "x", "")
	if err != nil || tg.hostport != "sentinel.example.ts.net:443" || tg.path != "/api/hosts/push" || tg.tls == nil {
		t.Fatalf("%+v %v", tg, err)
	}
	tg, err = parseTarget("http://192.0.2.10:8080/sentinel/", "x", "")
	if err != nil || tg.hostport != "192.0.2.10:8080" || tg.path != "/sentinel/api/hosts/push" || tg.tls != nil {
		t.Fatalf("%+v %v", tg, err)
	}
	for _, bad := range []string{"", "sentinel.local", "ftp://x"} {
		if _, err := parseTarget(bad, "x", ""); err == nil {
			t.Errorf("aceptó %q", bad)
		}
	}
}

// RunLocal sigue lo que pide el server: detalle solo cuando lo pide.
func TestRunLocal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var got []bool
	RunLocal(ctx, "server", func(p core.AgentPayload) core.AgentResponse {
		got = append(got, p.Detail != nil)
		if p.ID != "server" || p.Metrics.RAMTotal == 0 && (runtime.GOOS == "linux" || runtime.GOOS == "windows") {
			t.Errorf("payload: %+v", p)
		}
		if len(got) == 3 {
			cancel()
		}
		// pide el detalle solo en la segunda respuesta, con el intervalo mínimo
		return core.AgentResponse{Interval: 1, Detail: len(got) == 1}
	})
	if !reflect.DeepEqual(got, []bool{false, true, false}) {
		t.Fatalf("detalle por push = %v", got)
	}
}

func TestBackoffOnFailure(t *testing.T) {
	l := newLoop("x", 2*time.Second, sysinfo.Options{})
	defer l.close()
	l.detail = true
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	calls := 0
	l.run(ctx, func(p *core.AgentPayload) (core.AgentResponse, error) {
		calls++
		return core.AgentResponse{}, io.ErrUnexpectedEOF
	}, false)
	// primer intento al segundo (más medio de la primera muestra del detalle), el segundo 2 s
	// después y el tercero 4 s después (afuera)
	if calls != 2 || l.detail {
		t.Fatalf("intentos = %d, detalle = %v", calls, l.detail)
	}
}

// Costo de un tick de RunLocal (lo que hace el server para medirse a sí mismo): armar el
// payload, sin y con detalle. Entre muestras pasan microsegundos en vez de 10 s: los ritmos
// no significan nada, pero el trabajo es el mismo.
func BenchmarkTick(b *testing.B) {
	for _, detail := range []bool{false, true} {
		name := "resumen"
		if detail {
			name = "con_detalle"
		}
		b.Run(name, func(b *testing.B) {
			l := newLoop("server", defaultInterval, sysinfo.Options{})
			defer l.close()
			l.detail = detail
			l.build()
			b.ReportAllocs()
			for b.Loop() {
				l.build()
			}
		})
	}
}

func TestClonePayload(t *testing.T) {
	var p core.AgentPayload
	n := 0.0
	fill(reflect.ValueOf(&p).Elem(), &n)
	p.Logs = []core.LogLine{{Msg: "a"}}
	c := clonePayload(&p)
	if !reflect.DeepEqual(c, p) {
		t.Fatal("la copia difiere")
	}
	*p.Metrics.TempC, p.Metrics.GPU.Name, *p.Metrics.GPU.FanPct, p.Logs[0].Msg = -1, "otra", -1, "b"
	if *c.Metrics.TempC == -1 || c.Metrics.GPU.Name == "otra" || *c.Metrics.GPU.FanPct == -1 || c.Logs[0].Msg == "b" {
		t.Fatal("la copia comparte memoria con el payload del loop")
	}
}

func TestParseDockerLogs(t *testing.T) {
	frame := func(kind byte, s string) []byte {
		h := []byte{kind, 0, 0, 0, 0, 0, 0, 0}
		binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
		return append(h, s...)
	}
	body := append(frame(1, "2026-12-10T10:00:00.000000001Z hola\n"), frame(2, "2026-12-10T10:00:01.5Z 2026-12-10 10:00:01 ERROR (MainThread) [homeassistant] falló\r\n2026-12-10T10:00:02Z \n")...)
	var got []string
	parseDockerLogs(body, false, func(ts int64, stderr bool, msg string) {
		got = append(got, fmt.Sprintf("%d %v %s %s", ts, stderr, msg, guessLevel(msg)))
	})
	want := []string{"1796896800000000001 false hola info", "1796896801500000000 true 2026-12-10 10:00:01 ERROR (MainThread) [homeassistant] falló error"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("multiplexado: %q", got)
	}
	got = nil
	parseDockerLogs([]byte("2026-12-10T10:00:00Z con tty\nbasura sin hora\n"), true, func(ts int64, stderr bool, msg string) {
		got = append(got, msg)
	})
	if !reflect.DeepEqual(got, []string{"con tty"}) {
		t.Errorf("tty: %q", got)
	}
	l := dockerLine("server", "frigate", "img", 1796896800000000001, true, "x")
	if l.TS != 1796896800000 || l.Source != "docker" || l.Unit != "frigate" || l.Fields["stream"] != "stderr" {
		t.Errorf("línea: %+v", l)
	}
}

func TestGuessLevel(t *testing.T) {
	for msg, want := range map[string]string{
		`time="2026-12-10T10:00:00Z" level=warning msg="algo"`: "warn",
		`{"level":"error","msg":"x"}`:                          "error",
		"2026-12-10 10:00:01.123 WARNING (MainThread) [x] y":   "warn",
		"[2026-12-10 10:00:01] [error] upstream timed out":     "error",
		"[INFO] listo":                    "info",
		"FATAL: no se pudo abrir la base": "crit",
		"todo bien, sin errores":          "info",
		"Error al leer":                   "info", // "Error" con mayúscula inicial es texto, no nivel
		"DEBUG mqtt conectado":            "debug",
		"Error: connect ECONNREFUSED":     "error",
		"TypeError: x is not a function":  "error",
		"Uncaught Error: nope":            "error",
		"ERROR al guardar":                "error",
	} {
		if got := guessLevel(msg); got != want {
			t.Errorf("%q: %s, quería %s", msg, got, want)
		}
	}
}

// El server pide la seguridad: el agente la junta aparte, la manda una vez y, si el push falla,
// la vuelve a mandar en el siguiente.
func TestSecurityFacts(t *testing.T) {
	l := newLoop("hub", 2*time.Second, sysinfo.Options{})
	defer l.close()
	release := make(chan struct{})
	l.sec.collect = func(ctx context.Context) *core.SecurityFacts {
		<-release
		return &core.SecurityFacts{OS: "linux", SSH: &core.SSHFacts{PasswordAuth: "no"}}
	}
	if p := l.build(); p.Security != nil {
		t.Fatal("mandó seguridad sin que la pidan")
	}
	l.apply(core.AgentResponse{Interval: 10, Security: true})
	if p := l.build(); p.Security != nil {
		t.Fatal("no esperó a que termine de juntar")
	}
	close(release)
	var p *core.AgentPayload
	for i := 0; i < 100; i++ {
		if p = l.build(); p.Security != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if p.Security == nil || p.Security.SSH.PasswordAuth != "no" {
		t.Fatalf("no llegó la seguridad: %+v", p.Security)
	}
	// push fallido: se reintenta lo mismo
	if p = l.build(); p.Security == nil {
		t.Fatal("se perdió la seguridad después de un push fallido")
	}
	b, err := appendPayload(nil, p)
	if err != nil || !strings.Contains(string(b), `"security":{`) {
		t.Fatalf("JSON sin security: %s %v", b, err)
	}
	l.delivered()
	l.apply(core.AgentResponse{Interval: 10})
	if p = l.build(); p.Security != nil {
		t.Fatal("la volvió a mandar después de entregarla")
	}
}
