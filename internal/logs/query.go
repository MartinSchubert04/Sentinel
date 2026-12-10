package logs

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Sintaxis de búsqueda (la misma en /api/logs/search, histogram, facets y el tail):
//
//	disco lleno          palabras sueltas: tienen que estar todas (en el mensaje o la unidad)
//	conex*               prefijo
//	"frase exacta"       las palabras juntas y en ese orden
//	-timeout             excluir una palabra (o -"una frase")
//	host:hub             equipo; se repite para sumar otro (host:hub host:server) o con |
//	source:docker|journald|sentinel
//	unit:frigate         unidad o contenedor; unit:ssh también encuentra ssh.service; * comodín
//	level:error          nivel exacto; level:>=warn, level:>info, level:<=info, level:<warn
//	since:1h             solo lo último (s, m, h, d, w): since:15m, since:7d
//
// Los filtros también se excluyen con - (-host:hub, -unit:cron*). Valores con espacios van
// entre comillas: unit:"mi unidad".

// Niveles, de menor a mayor. Se guardan como número para poder pedir level:>=warn.
var levelNames = []string{"debug", "info", "notice", "warn", "error", "crit"}

const (
	lvDebug = iota
	lvInfo
	lvNotice
	lvWarn
	lvError
	lvCrit
)

// levelNum normaliza el nivel que manda cada fuente; ok=false si no se reconoce.
func levelNum(s string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug", "trace", "dbg", "verbose":
		return lvDebug, true
	case "info", "information", "informational", "inf", "":
		return lvInfo, true
	case "notice":
		return lvNotice, true
	case "warn", "warning", "wrn":
		return lvWarn, true
	case "error", "err", "eror":
		return lvError, true
	case "crit", "critical", "fatal", "alert", "emerg", "emergency", "panic":
		return lvCrit, true
	}
	return lvInfo, false
}

func levelName(n int) string {
	if n < 0 || n >= len(levelNames) {
		return "info"
	}
	return levelNames[n]
}

// Term es una palabra, prefijo o frase para el índice de texto.
type Term struct {
	Text   string
	Phrase bool // entre comillas
	Prefix bool // terminaba en *
	Neg    bool
}

// set es un filtro por valor: alguno de In (si hay) y ninguno de Out.
type set struct{ In, Out []string }

func (s set) empty() bool { return len(s.In) == 0 && len(s.Out) == 0 }

// Query es una búsqueda ya interpretada.
type Query struct {
	Terms   []Term
	Hosts   set
	Sources set
	Units   set // con comodín *
	// Levels: bit i prendido = el nivel i entra. 0 = sin filtro de nivel.
	Levels uint8
	Since  time.Duration
}

// SyntaxError es un error de la búsqueda, con un mensaje para mostrar tal cual.
type SyntaxError struct{ Msg string }

func (e *SyntaxError) Error() string { return e.Msg }

func synErr(format string, a ...any) error { return &SyntaxError{fmt.Sprintf(format, a...)} }

const allLevels = uint8(1<<6 - 1) // los 6 niveles

// ParseQuery interpreta la sintaxis de búsqueda.
func ParseQuery(q string) (*Query, error) {
	out := &Query{}
	var negLevels uint8
	rs := []rune(q)
	i := 0
	for i < len(rs) {
		if unicode.IsSpace(rs[i]) {
			i++
			continue
		}
		neg := false
		if rs[i] == '-' {
			neg = true
			i++
			if i >= len(rs) || unicode.IsSpace(rs[i]) {
				continue // un guion suelto no significa nada
			}
		}
		if rs[i] == '"' {
			s, n, err := readQuoted(rs, i)
			if err != nil {
				return nil, err
			}
			i = n
			if t := strings.TrimSpace(s); t != "" {
				out.Terms = append(out.Terms, Term{Text: t, Phrase: true, Neg: neg})
			}
			continue
		}
		// Una palabra hasta el próximo espacio; si es clave:valor, el valor puede ir entre comillas.
		start := i
		for i < len(rs) && !unicode.IsSpace(rs[i]) && rs[i] != ':' && rs[i] != '"' {
			i++
		}
		word := string(rs[start:i])
		if i < len(rs) && rs[i] == ':' && isKey(word) {
			key := strings.ToLower(word)
			i++
			var val string
			if i < len(rs) && rs[i] == '"' {
				s, n, err := readQuoted(rs, i)
				if err != nil {
					return nil, err
				}
				val, i = s, n
			} else {
				vs := i
				for i < len(rs) && !unicode.IsSpace(rs[i]) {
					i++
				}
				val = string(rs[vs:i])
			}
			if strings.TrimSpace(val) == "" {
				return nil, synErr("falta el valor después de %q (por ejemplo %s)", key+":", example(key))
			}
			if err := out.addFilter(key, val, neg, &negLevels); err != nil {
				return nil, err
			}
			continue
		}
		// Texto suelto: sigue hasta el espacio (los : y " del medio son parte de la palabra).
		for i < len(rs) && !unicode.IsSpace(rs[i]) {
			if rs[i] == '"' {
				return nil, synErr("hay comillas en medio de %q: para buscar una frase, poné toda la frase entre comillas", string(rs[start:i+1]))
			}
			i++
		}
		word = string(rs[start:i])
		if strings.Contains(word, ":") && !strings.Contains(word, "://") {
			c := strings.Index(word, ":")
			if k := word[:c]; k != "" && isWord(k) && c < len(word)-1 {
				return nil, synErr("filtro desconocido %q: los filtros son host, source, unit, level y since. Para buscar el texto, ponelo entre comillas", k+":")
			}
		}
		prefix := strings.HasSuffix(word, "*")
		word = strings.TrimRight(word, "*")
		if strings.Contains(word, "*") {
			return nil, synErr("el comodín * va solo al final de una palabra (conex*), o en unit:")
		}
		if hasToken(word) {
			out.Terms = append(out.Terms, Term{Text: word, Prefix: prefix, Neg: neg})
		}
	}
	if negLevels != 0 {
		if out.Levels == 0 {
			out.Levels = allLevels
		}
		out.Levels &^= negLevels
		if out.Levels == 0 {
			return nil, synErr("los filtros de nivel no dejan pasar ningún nivel")
		}
	}
	return out, nil
}

func readQuoted(rs []rune, i int) (string, int, error) {
	end := i + 1
	for end < len(rs) && rs[end] != '"' {
		end++
	}
	if end >= len(rs) {
		return "", 0, synErr("faltan cerrar las comillas que abren en «%s»", string(rs[i:min(len(rs), i+20)]))
	}
	return string(rs[i+1 : end]), end + 1, nil
}

var keys = map[string]bool{"host": true, "source": true, "unit": true, "level": true, "since": true}

func isKey(w string) bool { return keys[strings.ToLower(w)] }

func isWord(w string) bool {
	for _, r := range w {
		if !unicode.IsLetter(r) && r != '_' {
			return false
		}
	}
	return true
}

func example(key string) string {
	switch key {
	case "host":
		return "host:hub"
	case "source":
		return "source:docker"
	case "unit":
		return "unit:frigate"
	case "level":
		return "level:error o level:>=warn"
	}
	return "since:1h"
}

func (q *Query) addFilter(key, val string, neg bool, negLevels *uint8) error {
	switch key {
	case "host", "source", "unit":
		var vals []string
		for _, v := range strings.Split(val, "|") {
			if v = strings.TrimSpace(v); v == "" {
				return synErr("%q tiene un valor vacío entre las |", key+":"+val)
			}
			if key != "unit" {
				v = strings.ToLower(v)
			} else if _, err := path.Match(v, ""); err != nil {
				return synErr("unit:%s no es un patrón válido (usá * como comodín)", v)
			}
			vals = append(vals, v)
		}
		s := map[string]*set{"host": &q.Hosts, "source": &q.Sources, "unit": &q.Units}[key]
		if neg {
			s.Out = append(s.Out, vals...)
		} else {
			s.In = append(s.In, vals...)
		}
	case "level":
		mask := uint8(0)
		for _, v := range strings.Split(val, "|") {
			m, err := levelMask(strings.TrimSpace(v))
			if err != nil {
				return err
			}
			mask |= m
		}
		if neg {
			*negLevels |= mask
		} else {
			q.Levels |= mask
		}
	case "since":
		if neg {
			return synErr("since: no se puede excluir")
		}
		d, err := parseSince(val)
		if err != nil {
			return err
		}
		q.Since = d
	}
	return nil
}

// levelMask: "error", ">=warn", ">info", "<=info", "<warn".
func levelMask(v string) (uint8, error) {
	op := ""
	for _, p := range []string{">=", "<=", ">", "<", "="} {
		if strings.HasPrefix(v, p) {
			op, v = p, strings.TrimSpace(v[len(p):])
			break
		}
	}
	n, ok := levelNum(v)
	if !ok || v == "" {
		return 0, synErr("nivel desconocido %q: usá debug, info, notice, warn, error o crit", v)
	}
	var m uint8
	for i := range levelNames {
		in := false
		switch op {
		case ">=":
			in = i >= n
		case ">":
			in = i > n
		case "<=":
			in = i <= n
		case "<":
			in = i < n
		default:
			in = i == n
		}
		if in {
			m |= 1 << i
		}
	}
	if m == 0 {
		return 0, synErr("level:%s%s no deja pasar ningún nivel", op, v)
	}
	return m, nil
}

func parseSince(v string) (time.Duration, error) {
	bad := synErr("since:%s no es una duración: usá un número y s, m, h, d o w (since:15m, since:1h, since:7d)", v)
	v = strings.ToLower(strings.TrimSpace(v))
	if len(v) < 2 {
		return 0, bad
	}
	n, err := strconv.ParseFloat(v[:len(v)-1], 64)
	if err != nil || n <= 0 {
		return 0, bad
	}
	unit := map[byte]time.Duration{'s': time.Second, 'm': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour}[v[len(v)-1]]
	if unit == 0 {
		return 0, bad
	}
	return time.Duration(n * float64(unit)), nil
}

// hasToken: la palabra tiene al menos una letra o número (el índice ignora la puntuación).
func hasToken(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// HasText dice si la búsqueda usa el índice de texto.
func (q *Query) HasText() bool { return len(q.Terms) > 0 }

// ftsMatch arma las expresiones de FTS5: pos (todas las palabras positivas, con NOT para las
// negativas) y neg (las negativas con OR, para cuando no hay ninguna positiva).
func (q *Query) ftsMatch() (pos, neg string) {
	var p, n []string
	for _, t := range q.Terms {
		s := `"` + strings.ReplaceAll(t.Text, `"`, `""`) + `"`
		if t.Prefix {
			s += "*"
		}
		if t.Neg {
			n = append(n, s)
		} else {
			p = append(p, s)
		}
	}
	if len(p) > 0 {
		pos = strings.Join(p, " AND ")
		for _, x := range n {
			pos += " NOT " + x
		}
		return pos, ""
	}
	return "", strings.Join(n, " OR ")
}

// ftsPos es la expresión con las palabras positivas (y NOT para las negativas).
func (q *Query) ftsPos() string { p, _ := q.ftsMatch(); return p }

// ---------- el mismo filtro en Go (facetas y tail) ----------

func (s set) match(v string, glob bool) bool {
	eq := func(p string) bool {
		if !glob {
			return p == v
		}
		return unitMatch(p, v)
	}
	for _, p := range s.Out {
		if eq(p) {
			return false
		}
	}
	if len(s.In) == 0 {
		return true
	}
	for _, p := range s.In {
		if eq(p) {
			return true
		}
	}
	return false
}

// unitMatch: patrón con *, y sin comodín ni punto también vale con ".service" (unit:ssh).
func unitMatch(p, unit string) bool {
	if ok, _ := path.Match(p, unit); ok {
		return true
	}
	return !strings.ContainsAny(p, "*.?[") && unit == p+".service"
}

func (q *Query) levelOK(lv int) bool { return q.Levels == 0 || q.Levels&(1<<lv) != 0 }

// matchMeta aplica los filtros de equipo, fuente, unidad y nivel (no el texto).
func (q *Query) matchMeta(host, source, unit string, lv int) bool {
	return q.Hosts.match(host, false) && q.Sources.match(source, false) && q.Units.match(unit, true) && q.levelOK(lv)
}

// matchText aplica las palabras en Go, como lo haría FTS5 con el tokenizer unicode61
// (minúsculas, sin tildes, separando por lo que no es letra ni número).
func (q *Query) matchText(msg, unit string) bool {
	if len(q.Terms) == 0 {
		return true
	}
	toks := tokens(msg + " " + unit)
	for _, t := range q.Terms {
		if containsSeq(toks, tokens(t.Text), t.Prefix) == t.Neg {
			return false
		}
	}
	return true
}

func tokens(s string) []string {
	var out []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
		}
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(fold(r))
		} else {
			flush()
		}
	}
	flush()
	return out
}

// fold pasa a minúscula y saca la tilde de las letras latinas más comunes.
func fold(r rune) rune {
	r = unicode.ToLower(r)
	if r < 0xe0 || r > 0x17f {
		return r
	}
	const from, to = "àáâãäåçèéêëìíîïñòóôõöùúûüýÿ", "aaaaaaceeeeiiiinooooouuuuyy"
	fr, tr := []rune(from), []rune(to)
	for i, x := range fr {
		if x == r {
			return tr[i]
		}
	}
	return r
}

func containsSeq(toks, seq []string, prefix bool) bool {
	if len(seq) == 0 {
		return true
	}
	for i := 0; i+len(seq) <= len(toks); i++ {
		ok := true
		for j, s := range seq {
			last := j == len(seq)-1
			if !(toks[i+j] == s || last && prefix && strings.HasPrefix(toks[i+j], s)) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}
