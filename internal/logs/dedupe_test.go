package logs

import "testing"

// Ejemplos inventados (IPs de documentación, fechas y ids al azar).
func TestDedupShapeSame(t *testing.T) {
	same := [][]string{
		{ // haproxy (como un socket proxy de Docker): IP:puerto, fecha, tiempos, bytes, ids
			`192.0.2.10:51234 [10/Dec/2026:14:03:22.123] dockerfrontend dockerbackend/dockersocket 0/0/0/1/1 200 4567 - - ---- 3/3/0/0/0 0/0 "GET /v1.47/containers/4f3e2a9b1c0d/json HTTP/1.1"`,
			`192.0.2.11:6000 [9/Jan/2027:03:04:05.9] dockerfrontend dockerbackend/dockersocket 0/0/12/104/116 200 98 - - ---- 12/12/1/1/0 0/0 "GET /v1.47/containers/9a8b7c6d5e4f/json HTTP/1.1"`,
			`::ffff:192.0.2.12:41000 [11/Dec/2026:00:00:00.000] dockerfrontend dockerbackend/dockersocket 0/0/0/0/0 200 1 - - ---- 1/1/0/0/0 0/0 "GET /v1.47/containers/ab12cd34ef56/json HTTP/1.1"`,
		},
		{ // nginx con la fecha adentro
			`192.0.2.7 - - [10/Dec/2026:14:03:22 +0000] "GET /api/health HTTP/1.1" 200 15 "-" "curl/8.5.0"`,
			`198.51.100.23 - - [01/Mar/2027:09:59:01 -0300] "GET /api/health HTTP/1.1" 200 1532 "-" "curl/8.11.1"`,
		},
		{ // ISO 8601 con y sin fracción, duraciones con distinta unidad
			`2026-12-10T14:03:22.123456Z level=info msg="sync done" took=850µs`,
			`2027-01-02T03:04:05Z level=info msg="sync done" took=1.25s`,
			`2026-12-10T14:03:22+00:00 level=info msg="sync done" took=12ms`,
		},
		{ // syslog: mes y día con espacios
			`Dec 10 14:03:22 hub kernel: usb 1-1: reset high-speed USB device number 3`,
			`Jan  2 03:04:05 hub kernel: usb 1-1.4: reset high-speed USB device number 12`,
		},
		{ // IPv6 con puerto
			`connection from [2001:db8::1]:443 closed`,
			`connection from [2001:db8:0:1::5]:8443 closed`,
			`connection from [fe80::abcd:12]:22 closed`,
			`connection from [::1]:22 closed`,
		},
		{ // ids y números sueltos
			`container 4f3e2a1b9c0d started in 3 s`,
			`container 9a8b7c6d5e4f started in 12 s`,
			`Container DB8 started in 1.5 s`,
		},
		{ // mayúsculas y espacios
			`Retry  3 after 800 ms`,
			`retry 1 after 200 ms`,
		},
	}
	for _, g := range same {
		want := string(dedupShape(nil, g[0]))
		for _, m := range g[1:] {
			if got := string(dedupShape(nil, m)); got != want {
				t.Errorf("tendrían que ser la misma línea:\n  %q → %q\n  %q → %q", g[0], want, m, got)
			}
		}
	}
}

func TestDedupShapeDifferent(t *testing.T) {
	diff := [][2]string{
		{`GET /api/health 200`, `GET /api/status 200`},
		{`disk full`, `disk ok`},
		{`connect via http2`, `connect via ipv6`},
		{`user may retry`, `user 5 retry`},          // "may" sin número al lado es una palabra
		{`decade bad`, `decade 3`},                  // letras hex sin número pegado quedan
		{`status 200 for web`, `status 500 for db`}, // las palabras siguen contando
	}
	for _, d := range diff {
		a, b := string(dedupShape(nil, d[0])), string(dedupShape(nil, d[1]))
		if a == b {
			t.Errorf("tendrían que ser distintas: %q y %q → %q", d[0], d[1], a)
		}
	}
}

func TestDedupShapeExamples(t *testing.T) {
	for in, want := range map[string]string{
		`192.0.2.7:51234 accepted`:                       `# accepted`,
		`[10/Dec/2026:14:03:22 +0000] "GET /x HTTP/1.1"`: `[# #] "get /x http/#"`,
		`took 1.2ms`:             `took #`,
		`using http2 on x86_64`:  `using http# on x#_#`,
		`Dec 10 14:03:22 hub`:    `# # # hub`,
		`::ffff:192.0.2.7:80 up`: `# up`,
		`[::1]:8443 up`:          `[#]:# up`,
		`offset -0300`:           `offset #`,
		`v1.43 ready`:            `v#.# ready`,
		`año 2026, mes ñandú`:    `año #, mes ñandú`,
	} {
		if got := string(dedupShape(nil, in)); got != want {
			t.Errorf("%q → %q, quería %q", in, got, want)
		}
	}
}

// La clave depende del equipo y la unidad, no solo del mensaje.
func TestDedupKeyHostUnit(t *testing.T) {
	a := Line{Host: "hub", Unit: "proxy", Msg: "192.0.2.1:1000 ok"}
	b := Line{Host: "hub", Unit: "proxy", Msg: "192.0.2.2:2000 ok"}
	c := Line{Host: "hub", Unit: "otro", Msg: "192.0.2.1:1000 ok"}
	if dedupKey(&a) != dedupKey(&b) {
		t.Error("misma unidad, mismo mensaje sin IPs: tendría que ser la misma clave")
	}
	if dedupKey(&a) == dedupKey(&c) {
		t.Error("otra unidad: otra clave")
	}
}

func BenchmarkDedupKey(b *testing.B) {
	l := Line{Host: "hub", Unit: "proxy", Msg: `192.0.2.10:51234 [10/Dec/2026:14:03:22.123] front back/sock 0/0/0/1/1 200 4567 - - ---- 3/3/0/0/0 0/0 "GET /v1.47/containers/4f3e2a9b1c0d/json HTTP/1.1"`}
	b.ReportAllocs()
	for b.Loop() {
		dedupKey(&l)
	}
}
