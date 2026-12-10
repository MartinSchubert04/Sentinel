package logs

import (
	"strings"
	"testing"
	"time"
)

func TestParseQuery(t *testing.T) {
	q, err := ParseQuery(`disco "no space left" -timeout conex* host:hub host:server|nas source:docker|journald -unit:cron* unit:frigate level:>=warn since:7d`)
	if err != nil {
		t.Fatal(err)
	}
	want := []Term{{Text: "disco"}, {Text: "no space left", Phrase: true}, {Text: "timeout", Neg: true}, {Text: "conex", Prefix: true}}
	if len(q.Terms) != len(want) {
		t.Fatalf("terms %+v", q.Terms)
	}
	for i := range want {
		if q.Terms[i] != want[i] {
			t.Errorf("term %d: %+v, quería %+v", i, q.Terms[i], want[i])
		}
	}
	if strings.Join(q.Hosts.In, ",") != "hub,server,nas" || strings.Join(q.Sources.In, ",") != "docker,journald" {
		t.Errorf("hosts %v sources %v", q.Hosts, q.Sources)
	}
	if strings.Join(q.Units.In, ",") != "frigate" || strings.Join(q.Units.Out, ",") != "cron*" {
		t.Errorf("units %+v", q.Units)
	}
	if q.Levels != 1<<lvWarn|1<<lvError|1<<lvCrit {
		t.Errorf("levels %b", q.Levels)
	}
	if q.Since != 7*24*time.Hour {
		t.Errorf("since %v", q.Since)
	}
	pos, neg := q.ftsMatch()
	if pos != `"disco" AND "no space left" AND "conex"* NOT "timeout"` || neg != "" {
		t.Errorf("fts %q %q", pos, neg)
	}
}

func TestParseQueryCases(t *testing.T) {
	cases := []struct {
		in     string
		levels uint8
		terms  int
		since  time.Duration
	}{
		{"", 0, 0, 0},
		{"   ", 0, 0, 0},
		{"level:error", 1 << lvError, 0, 0},
		{"level:ERROR", 1 << lvError, 0, 0},
		{"level:warning", 1 << lvWarn, 0, 0},
		{"level:>info", allLevels &^ (1<<lvDebug | 1<<lvInfo), 0, 0},
		{"level:<=info", 1<<lvDebug | 1<<lvInfo, 0, 0},
		{"level:<warn", 1<<lvDebug | 1<<lvInfo | 1<<lvNotice, 0, 0},
		{"level:error|crit", 1<<lvError | 1<<lvCrit, 0, 0},
		{"-level:debug", allLevels &^ 1, 0, 0},
		{"level:>=info -level:notice", 1<<lvInfo | 1<<lvWarn | 1<<lvError | 1<<lvCrit, 0, 0},
		{"since:15m", 0, 0, 15 * time.Minute},
		{"since:1.5h", 0, 0, 90 * time.Minute},
		{"since:2w", 0, 0, 14 * 24 * time.Hour},
		{"error: algo", 0, 2, 0},                        // "error:" sin valor es texto
		{"http://192.0.2.10/api", 0, 1, 0},              // una URL es texto
		{"12:30", 0, 1, 0},                              // una hora es texto
		{`"host:hub"`, 0, 1, 0},                         // entre comillas es texto
		{"- -- ::", 0, 0, 0},                            // sin letras ni números no busca nada
		{`unit:"mi unidad" host:Hub`, 0, 0, 0},          // valor con espacios
		{"-\"una frase\"", 0, 1, 0},                     // frase excluida
		{"Ñandú", 0, 1, 0},                              // tildes
		{"HOST:hub", 0, 0, 0},                           // la clave no distingue mayúsculas
		{"conexión rechazada desde 192.0.2.7", 0, 4, 0}, // varias palabras
	}
	for _, c := range cases {
		q, err := ParseQuery(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if q.Levels != c.levels || len(q.Terms) != c.terms || q.Since != c.since {
			t.Errorf("%q: levels %b terms %+v since %v", c.in, q.Levels, q.Terms, q.Since)
		}
	}
	q, _ := ParseQuery(`unit:"mi unidad" host:Hub`)
	if q.Units.In[0] != "mi unidad" || q.Hosts.In[0] != "hub" {
		t.Errorf("valores: %+v %+v", q.Units, q.Hosts)
	}
}

func TestParseQueryErrors(t *testing.T) {
	cases := map[string]string{
		`"sin cerrar`:              "faltan cerrar las comillas",
		`host:`:                    `falta el valor después de "host:"`,
		`level:mucho`:              `nivel desconocido "mucho"`,
		`level:>crit`:              "pasar ningún nivel",
		`level:error -level:error`: "pasar ningún nivel",
		`since:ayer`:               "since:ayer no es una duración",
		`since:10x`:                "no es una duración",
		`-since:1h`:                "since: no se puede excluir",
		`servicio:nginx`:           `filtro desconocido "servicio:"`,
		`co*nex`:                   "el comodín * va solo al final",
		`unit:[abc`:                "no es un patrón válido",
		`host:hub|`:                "valor vacío",
		`ab"cd"`:                   "comillas en medio",
	}
	for in, want := range cases {
		_, err := ParseQuery(in)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, quería %q", in, err, want)
		}
		if _, ok := err.(*SyntaxError); err != nil && !ok {
			t.Errorf("%q: el error no es SyntaxError", in)
		}
	}
}

func TestMatchInGo(t *testing.T) {
	q, _ := ParseQuery(`"No space" conex* -timeout unit:ssh host:hub level:>=warn`)
	if !q.matchMeta("hub", "journald", "ssh.service", lvError) {
		t.Error("unit:ssh tiene que encontrar ssh.service")
	}
	if q.matchMeta("hub", "journald", "sshd.service", lvError) || q.matchMeta("server", "journald", "ssh", lvError) || q.matchMeta("hub", "journald", "ssh", lvInfo) {
		t.Error("filtros")
	}
	if !q.matchText("Conexión fallida: no space left on device", "ssh") {
		t.Error("texto: frase, prefijo y tildes")
	}
	if q.matchText("conexión: no space (timeout)", "ssh") {
		t.Error("texto excluido")
	}
	if q.matchText("space no conexion", "ssh") {
		t.Error("la frase tiene que ir en orden")
	}
	u, _ := ParseQuery("unit:frigate* -unit:frigate-old")
	if !u.matchMeta("h", "docker", "frigate-cam", lvInfo) || u.matchMeta("h", "docker", "frigate-old", lvInfo) {
		t.Error("comodín y exclusión")
	}
}

func TestTailTopic(t *testing.T) {
	a, b := TailTopic(""), TailTopic("host:hub")
	if strings.HasPrefix(b, a) || strings.HasPrefix(a, b) {
		t.Errorf("un topic no puede ser prefijo de otro: %q %q", a, b)
	}
	if strings.ContainsAny(b, ", ") {
		t.Errorf("el topic va en ?topics= separado por comas: %q", b)
	}
	q := parseTopic(TailTopic("host:hub since:1h error"))
	if q == nil || q.Hosts.In[0] != "hub" || q.Since != 0 || len(q.Terms) != 1 {
		t.Errorf("parseTopic: %+v", q)
	}
	if parseTopic(TailPrefix+"!!.") != nil || parseTopic(TailTopic(`"roto`)) != nil {
		t.Error("topics rotos no tienen filtro")
	}
}
