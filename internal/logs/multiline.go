package logs

import (
	"strings"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Salidas multilínea de los containers. Docker guarda cada renglón como una línea aparte, así
// que un stack trace de JS o un JSON con sangría llegan como "err: {", "  \"stack\": ...",
// "  ]", "}" sueltas y en info. Al ingerirlas, cada renglón que continúa al anterior del mismo
// container (mismo equipo, unidad y stream) se pega a esa entrada, que queda multilínea:
//
//   - con marca de continuación: empieza con espacio o tab, "}", "]", ")", "at ", "... " o
//     "Caused by:", y llegó hasta joinGap después del renglón anterior;
//   - sin marca: llegó pegado (hasta joinTight) y la entrada quedó abierta (un "{" o "[" sin
//     cerrar, o el renglón anterior termina en "{", "[", "(", "," o ":"), o es un traceback de
//     Python; y no parece el principio de otra línea (fecha, hora o level en mayúsculas).
//
// Solo se juntan renglones que todavía están en la cola (la tanda del segundo en curso): lo
// que llega después de escribir la entrada queda como línea aparte. Una entrada no pasa de
// joinMaxLines renglones ni de maxMsg bytes; lo que sigue arranca otra.

const (
	joinGap      = 1000 // ms
	joinTight    = 5    // ms
	joinMaxLines = 200
)

// openEntry es la última entrada de un container en la cola, a la que se le pueden pegar
// renglones.
type openEntry struct {
	idx       int   // en m.queue
	last      int64 // ms del último renglón pegado
	lines     int
	depth     int // "{" y "[" sin cerrar
	traceback bool
}

func joinKey(l *core.LogLine) string {
	return strings.ToLower(strings.TrimSpace(l.Host)) + "\x00" + l.Unit + "\x00" + l.Fields["stream"]
}

func isDocker(l *core.LogLine) bool { return strings.EqualFold(strings.TrimSpace(l.Source), "docker") }

// join pega l a la entrada abierta de su container si es una continuación. Devuelve false si
// l va como línea aparte. Se llama con m.mu tomado.
func (m *Module) join(l *core.LogLine) bool {
	o := m.open[joinKey(l)]
	if o == nil || o.idx >= len(m.queue) || l.TS <= 0 {
		return false
	}
	prev := &m.queue[o.idx]
	dt := l.TS - o.last
	if dt < 0 || dt > joinGap {
		return false
	}
	msg := plain(l.Msg)
	if !continues(prev.Msg, msg, dt, o) {
		return false
	}
	if o.lines >= joinMaxLines || len(prev.Msg)+1+len(l.Msg) > maxMsg {
		delete(m.open, joinKey(l))
		return false
	}
	prev.Msg += "\n" + strings.TrimRight(l.Msg, "\r\n")
	a, _ := levelNum(prev.Level)
	if b, _ := levelNum(l.Level); b > a {
		prev.Level = l.Level
	}
	o.last = l.TS
	o.lines++
	o.depth = max(0, o.depth+depth(msg))
	return true
}

// opened anota l (recién encolada en idx) como la entrada abierta de su container.
func (m *Module) opened(l *core.LogLine, idx int) {
	if m.open == nil {
		m.open = map[string]*openEntry{}
	}
	msg := plain(l.Msg)
	m.open[joinKey(l)] = &openEntry{idx: idx, last: l.TS, lines: 1, depth: max(0, depth(msg)),
		traceback: strings.HasPrefix(msg, "Traceback (most recent call last)")}
}

// continues dice si cur (sin ANSI) sigue a la entrada prev.
func continues(prev, cur string, dt int64, o *openEntry) bool {
	if strings.TrimSpace(cur) == "" {
		return false
	}
	switch cur[0] {
	case ' ', '\t', '}', ']', ')':
		return true
	}
	for _, p := range []string{"at ", "... ", "Caused by:"} {
		if strings.HasPrefix(cur, p) {
			return true
		}
	}
	if dt > joinTight || looksNew(cur) {
		return false
	}
	if o.depth > 0 || o.traceback {
		return true
	}
	last := prev[strings.LastIndexByte(prev, '\n')+1:]
	last = strings.TrimRight(plain(last), " \t\r")
	return last != "" && strings.ContainsRune("{[(,:", rune(last[len(last)-1]))
}

// looksNew: el renglón parece el principio de otra línea de log (fecha u hora al principio,
// o un level en mayúsculas).
func looksNew(s string) bool {
	digits := func(s string, n int) bool {
		if len(s) < n {
			return false
		}
		for i := range n {
			if s[i] < '0' || s[i] > '9' {
				return false
			}
		}
		return true
	}
	if digits(s, 4) && len(s) > 4 && s[4] == '-' || digits(s, 2) && len(s) > 2 && s[2] == ':' {
		return true
	}
	w := s[:wordEnd(s)]
	if len(w) >= 3 && w == strings.ToUpper(w) {
		if _, ok := levelNum(w); ok {
			return true
		}
	}
	return false
}

func wordEnd(s string) int {
	n := 0
	for n < len(s) && (s[n] >= 'a' && s[n] <= 'z' || s[n] >= 'A' && s[n] <= 'Z') {
		n++
	}
	return n
}

// depth cuenta los "{" y "[" que abre un renglón menos los que cierra.
func depth(s string) int {
	d := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{', '[':
			d++
		case '}', ']':
			d--
		}
	}
	return d
}

func plain(s string) string {
	if strings.IndexByte(s, 0x1b) >= 0 {
		return stripANSI(s)
	}
	return s
}

// headLevel busca el level de un mensaje de container que llegó en info sin marca de level:
// los que empiezan con "ERROR", "Error:", "TypeError:", "Uncaught Error:" o
// "AlgoException:" son error. Devuelve "" si no reconoce nada.
func headLevel(msg string) string {
	s := strings.TrimLeft(plain(msg), " \t")
	if strings.HasPrefix(s, "ERROR") {
		return "error"
	}
	s = strings.TrimPrefix(s, "Uncaught ")
	w := s[:wordEnd(s)]
	if len(w) < len(s) && s[len(w)] == ':' && (strings.HasSuffix(w, "Error") || strings.HasSuffix(w, "Exception")) {
		return "error"
	}
	return ""
}
