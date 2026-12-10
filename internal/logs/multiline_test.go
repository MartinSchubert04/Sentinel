package logs

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

func TestMultiline(t *testing.T) {
	m := testModule(t, map[string]any{"logs.dedupe": 0})
	now := time.Now().UnixMilli() - 60_000
	d := func(dt int64, unit, msg string) core.LogLine {
		return core.LogLine{TS: now + dt, Host: "server", Source: "docker", Unit: unit, Level: "info", Msg: msg,
			Fields: map[string]string{"stream": "stderr"}}
	}
	m.Ingest([]core.LogLine{
		// JSON con sangría: la primera abre, las demás siguen (sangría, "}", "]").
		d(0, "postulador", "err: {"),
		d(0, "postulador", `  "message": "fetch failed",`),
		d(1, "postulador", `  "stack": [`),
		d(1, "postulador", `    "TypeError: fetch failed"`),
		d(1, "postulador", "  ]"),
		d(2, "postulador", "}"),
		// Stack trace de JS: "Error:" es error y los "at" se pegan.
		d(500, "postulador", "Error: connect ECONNREFUSED 192.0.2.5:5432"),
		d(500, "postulador", "    at TCPConnectWrap.afterConnect [as oncomplete] (node:net:1555:16)"),
		d(501, "postulador", "at next (/app/index.js:10:3)"),
		// Otro container en el medio no corta nada ni se pega.
		d(502, "alquileres", "listo"),
		d(503, "postulador", "    at main (/app/index.js:20:1)"),
		// Lejos en el tiempo: línea aparte aunque tenga sangría.
		d(5000, "postulador", "  después"),
		// Pegada en el tiempo pero sin nada abierto: aparte.
		d(5001, "postulador", "otra línea"),
		// Una línea nueva con fecha no se pega aunque la anterior quede abierta.
		d(6000, "postulador", "config:"),
		d(6001, "postulador", "2026-12-10 10:00:00 arrancó"),
		d(7000, "postulador", "ERROR al guardar"),
	})
	if n := len(m.queue); n != 8 {
		t.Fatalf("en la cola %d entradas, quería 8: %+v", n, m.queue)
	}
	m.flush(context.Background())

	var res struct{ Lines []Line }
	get(t, m, "/api/logs/search", url.Values{"q": {"unit:postulador"}, "limit": {"50"}}, &res)
	byMsg := map[string]Line{}
	for _, l := range res.Lines {
		byMsg[strings.SplitN(l.Msg, "\n", 2)[0]] = l
	}
	if l := byMsg["err: {"]; strings.Count(l.Msg, "\n") != 5 || !strings.HasSuffix(l.Msg, "\n  ]\n}") || l.Level != "info" {
		t.Errorf("JSON: %q (%s)", l.Msg, l.Level)
	}
	if l := byMsg["Error: connect ECONNREFUSED 192.0.2.5:5432"]; strings.Count(l.Msg, "\n") != 3 || l.Level != "error" {
		t.Errorf("stack trace: %q (%s)", l.Msg, l.Level)
	}
	for _, s := range []string{"  después", "otra línea", "config:", "2026-12-10 10:00:00 arrancó"} {
		if l, ok := byMsg[s]; !ok || strings.Contains(l.Msg, "\n") {
			t.Errorf("%q tenía que ir aparte: %+v", s, l)
		}
	}
	if l := byMsg["ERROR al guardar"]; l.Level != "error" {
		t.Errorf("ERROR al principio: %+v", l)
	}
	// La búsqueda encuentra los renglones de adentro.
	get(t, m, "/api/logs/search", url.Values{"q": {"TCPConnectWrap"}}, &res)
	if len(res.Lines) != 1 {
		t.Errorf("buscar dentro de una multilínea: %+v", res.Lines)
	}
}

func TestMultilineLimit(t *testing.T) {
	m := testModule(t, nil)
	now := time.Now().UnixMilli()
	lines := []core.LogLine{{TS: now, Host: "server", Source: "docker", Unit: "x", Msg: "Error: boom"}}
	for range joinMaxLines + 10 {
		lines = append(lines, core.LogLine{TS: now, Host: "server", Source: "docker", Unit: "x", Msg: "    at f (/app.js:1:1)"})
	}
	m.Ingest(lines)
	if len(m.queue) != 2 || strings.Count(m.queue[0].Msg, "\n") != joinMaxLines-1 {
		t.Fatalf("tope de renglones: %d entradas, %d renglones", len(m.queue), strings.Count(m.queue[0].Msg, "\n")+1)
	}
	// Tope de bytes.
	m2 := testModule(t, nil)
	big := strings.Repeat("x", 3000)
	m2.Ingest([]core.LogLine{
		{TS: now, Host: "h", Source: "docker", Unit: "x", Msg: "{"},
		{TS: now, Host: "h", Source: "docker", Unit: "x", Msg: " " + big},
		{TS: now, Host: "h", Source: "docker", Unit: "x", Msg: " " + big},
		{TS: now, Host: "h", Source: "docker", Unit: "x", Msg: " " + big},
	})
	for _, l := range m2.queue {
		if len(l.Msg) > maxMsg {
			t.Errorf("entrada de %d bytes", len(l.Msg))
		}
	}
	if len(m2.queue) != 2 {
		t.Errorf("tope de bytes: %d entradas", len(m2.queue))
	}
	// journald no se junta.
	m3 := testModule(t, nil)
	m3.Ingest([]core.LogLine{
		{TS: now, Host: "h", Source: "journald", Unit: "x", Msg: "a {"},
		{TS: now, Host: "h", Source: "journald", Unit: "x", Msg: "  b"},
	})
	if len(m3.queue) != 2 {
		t.Errorf("journald: %+v", m3.queue)
	}
}

func TestHeadLevel(t *testing.T) {
	for msg, want := range map[string]string{
		"Error: boom":                        "error",
		"TypeError: x is not a function":     "error",
		"Uncaught Error: nope":               "error",
		"java.lang.IllegalStateException: x": "", // con puntos no es una palabra sola
		"IllegalStateException: x":           "error",
		"ERROR al guardar":                   "error",
		"  ERROR: algo":                      "error",
		"\x1b[31mError: rojo\x1b[0m":         "error",
		"Errores: 0":                         "",
		"Error en la línea 3":                "",
		"listo":                              "",
	} {
		if got := headLevel(msg); got != want {
			t.Errorf("headLevel(%q) = %q, quería %q", msg, got, want)
		}
	}
}
