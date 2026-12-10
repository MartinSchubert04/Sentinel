package logs

import (
	"hash/fnv"
	"unicode"
	"unicode/utf8"
)

// La clave del dedupe: dos líneas son "la misma" si coinciden equipo, unidad y la forma del
// mensaje. La forma es el mensaje en minúsculas, con los espacios juntos y lo que cambia de
// una línea a otra cambiado por #:
//   - números y palabras que empiezan con un número (200, 1.5, 850µs, 12ms, 10t14);
//   - ids en hexadecimal (4f3e2a9b, db8, el sha de una imagen);
//   - fechas y horas embebidas, IPs con puerto y versiones: los # pegados por . : / - + , _
//     quedan en uno solo, y el signo de adelante se va con el número (2026-12-10T14:03:22Z,
//     192.0.2.7:51234 y -0300 son #; [10/Dec/2026:14:03:22 +0000] es [# #];
//     [2001:db8::1]:443 y [::1]:22 son [#]:#, tengan las partes que tengan);
//   - los nombres de mes y de día pegados a un número (Dec 10, 10/Dec), y las palabras de
//     letras hexadecimales pegadas a uno (el ffff de ::ffff:192.0.2.7).
// Las palabras con letras y números quedan con los números como # (http2 → http#), así
// "http2" y "ipv6" siguen siendo distintas.

// Tipos de token del mensaje.
const (
	tkWord  = iota // palabra común
	tkNum          // número o algo que cambia: va como #
	tkMaybe        // mes, día o letras hexadecimales: # si está pegado a un número
	tkSep          // puntuación (una corrida)
	tkSpace        // espacios (una corrida)
)

type dtok struct {
	kind uint8
	s, e int // posición en el mensaje
}

// dedupKey: equipo + unidad + la forma del mensaje (ver arriba).
func dedupKey(l *Line) uint64 {
	h := fnv.New64a()
	h.Write([]byte(l.Host))
	h.Write([]byte{0})
	h.Write([]byte(l.Unit))
	h.Write([]byte{0})
	var buf [256]byte
	h.Write(dedupShape(buf[:0], l.Msg))
	return h.Sum64()
}

// dedupShape agrega a dst la forma del mensaje.
func dedupShape(dst []byte, msg string) []byte {
	var arr [96]dtok
	toks := arr[:0]
	for i := 0; i < len(msg); {
		r, n := utf8.DecodeRuneInString(msg[i:])
		j := i + n
		switch {
		case r == ' ' || r == '\t':
			for j < len(msg) && (msg[j] == ' ' || msg[j] == '\t') {
				j++
			}
			toks = append(toks, dtok{tkSpace, i, j})
		case isWordRune(r):
			for j < len(msg) {
				r2, n2 := utf8.DecodeRuneInString(msg[j:])
				if !isWordRune(r2) {
					break
				}
				j += n2
			}
			toks = append(toks, dtok{wordKind(msg[i:j]), i, j})
		case isGlueByte(r):
			for j < len(msg) && isGlueByte(rune(msg[j])) {
				j++
			}
			toks = append(toks, dtok{tkSep, i, j})
		default:
			// El resto de la puntuación va de a un carácter: así "[::1]" es [ :: 1 ].
			toks = append(toks, dtok{tkSep, i, j})
		}
		i = j
	}

	// Los "quizás" pegados a un número pasan a número. Dos pasadas (de izquierda a derecha y
	// al revés) para las cadenas: ffff:ffff:192.0.2.7.
	for i := range toks {
		if toks[i].kind == tkMaybe && gluedNum(msg, toks, i, i-1, i-2) {
			toks[i].kind = tkNum
		}
	}
	for i := len(toks) - 1; i >= 0; i-- {
		if toks[i].kind == tkMaybe && gluedNum(msg, toks, i, i+1, i+2) {
			toks[i].kind = tkNum
		}
	}

	// Al escribir, un # pegado al anterior por un separador corto se come el separador:
	// #.#.#.#:# queda #.
	lastNum := -1 // largo de dst justo después del último #
	glued := false
	for i, t := range toks {
		switch t.kind {
		case tkNum:
			if lastNum >= 0 && (len(dst) == lastNum || glued) {
				dst = dst[:lastNum]
			} else {
				dst = append(dst, '#')
				lastNum = len(dst)
			}
			glued = false
			continue
		case tkSpace:
			dst = append(dst, ' ')
		case tkSep:
			// Un signo o separador suelto antes de un número va con el número: -0300, +0000,
			// el :: de ::1.
			if isGlue(msg[t.s:t.e]) && i+1 < len(toks) && toks[i+1].kind == tkNum &&
				(i == 0 || toks[i-1].kind == tkSpace || toks[i-1].kind == tkSep && isOpen(msg[toks[i-1].s])) {
				continue
			}
			dst = appendLower(dst, msg[t.s:t.e])
			glued = i > 0 && toks[i-1].kind == tkNum && isGlue(msg[t.s:t.e])
			if glued {
				continue
			}
		default:
			dst = appendWord(dst, msg[t.s:t.e])
		}
		lastNum, glued = -1, false
	}
	return dst
}

func isWordRune(r rune) bool {
	return r < utf8.RuneSelf && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') ||
		r >= utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

// wordKind clasifica una palabra.
func wordKind(w string) uint8 {
	if w[0] >= '0' && w[0] <= '9' {
		return tkNum // 200, 850µs, 1h2m, 10t14, 4f3e…
	}
	hex, digit := true, false
	for i := 0; i < len(w); i++ {
		c := w[i] | 0x20 // minúscula (para letras ASCII)
		switch {
		case w[i] >= '0' && w[i] <= '9':
			digit = true
		case c >= 'a' && c <= 'f':
		default:
			hex = false
		}
	}
	switch {
	case hex && digit:
		return tkNum // db8, fe80, a1b2c3
	case hex && len(w) >= 4, isMonthDay(w):
		return tkMaybe
	}
	return tkWord
}

// gluedNum: el token i está pegado a un número en el sentido de sep (el vecino) y num
// (el de más allá). Los meses y días también valen separados por espacio (Dec 10).
func gluedNum(msg string, toks []dtok, i, sep, num int) bool {
	if sep < 0 || sep >= len(toks) {
		return false
	}
	if toks[sep].kind == tkNum {
		return true
	}
	if num < 0 || num >= len(toks) || toks[num].kind != tkNum {
		return false
	}
	switch toks[sep].kind {
	case tkSep:
		return isGlue(msg[toks[sep].s:toks[sep].e])
	case tkSpace:
		return isMonthDay(msg[toks[i].s:toks[i].e])
	}
	return false
}

// isOpen: lo que abre algo (o asigna) y puede ir justo antes de un número con signo.
func isOpen(c byte) bool {
	switch c {
	case '(', '[', '{', '<', '"', '\'', '=':
		return true
	}
	return false
}

func isGlueByte(r rune) bool {
	switch r {
	case '.', ':', '/', '-', '+', ',', '_':
		return true
	}
	return false
}

// isGlue: uno o dos caracteres de los que unen las partes de una fecha, una hora, una IP,
// un puerto o una versión.
func isGlue(s string) bool {
	if len(s) == 0 || len(s) > 2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isGlueByte(rune(s[i])) {
			return false
		}
	}
	return true
}

var monthDay = map[string]bool{}

func init() {
	for _, w := range []string{
		"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "sept", "oct", "nov", "dec",
		"january", "february", "march", "april", "june", "july", "august", "september", "october", "november", "december",
		"mon", "tue", "wed", "thu", "fri", "sat", "sun",
		"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday",
	} {
		monthDay[w] = true
	}
}

func isMonthDay(w string) bool {
	if len(w) < 3 || len(w) > 9 {
		return false
	}
	var b [9]byte
	for i := 0; i < len(w); i++ {
		b[i] = w[i] | 0x20
	}
	return monthDay[string(b[:len(w)])]
}

// appendWord escribe la palabra en minúsculas con cada corrida de dígitos como #.
func appendWord(dst []byte, w string) []byte {
	digit := false
	for _, r := range w {
		if r >= '0' && r <= '9' || r >= utf8.RuneSelf && unicode.IsDigit(r) {
			if !digit {
				dst = append(dst, '#')
			}
			digit = true
			continue
		}
		digit = false
		dst = utf8.AppendRune(dst, unicode.ToLower(r))
	}
	return dst
}

func appendLower(dst []byte, s string) []byte {
	for _, r := range s {
		dst = utf8.AppendRune(dst, unicode.ToLower(r))
	}
	return dst
}
