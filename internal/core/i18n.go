package core

// Idioma de los textos que el server manda afuera sin pasar por la UI (las notificaciones
// de alertas). El código escribe en castellano; con el setting core.language en "en", T los
// traduce con el catálogo de la UI (web/src/lib/i18n/api-en.json), el mismo que usa la
// página para traducir lo que le llega de la API. Cada clave es un texto exacto o un formato
// de fmt (%s, %d, %.1f…), que se compara como patrón: "Host %s offline" traduce
// "Host hub offline".

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

var (
	lang     atomic.Value // "es" o "en"
	i18nMu   sync.RWMutex
	catalog  map[string]string
	patterns []i18nPattern
)

type i18nPattern struct {
	re  *regexp.Regexp
	lit string // literal más largo de la clave: si no está, ni se prueba la regex
	en  string
}

// Sin el flag de espacio: en "10 % de" no hay ningún verbo.
var verbRe = regexp.MustCompile(`%(\[\d+\])?[-+#0]*\d*(\.\d+)?[sdvqfgxw]|%%`)
var wordRe = regexp.MustCompile(`[A-Za-zÁÉÍÓÚáéíóúñ]{3,}`)

// SetLang elige el idioma: "en" o cualquier otra cosa (castellano).
func SetLang(l string) {
	if l != "en" {
		l = "es"
	}
	lang.Store(l)
}

// Lang es el idioma elegido: "es" o "en".
func Lang() string {
	if l, ok := lang.Load().(string); ok {
		return l
	}
	return "es"
}

// SetCatalog carga las traducciones al inglés (JSON {castellano: inglés}).
func SetCatalog(raw []byte) error {
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	var ps []i18nPattern
	for k, en := range m {
		locs := verbRe.FindAllStringIndex(k, -1)
		if len(locs) == 0 {
			continue
		}
		var re strings.Builder
		re.WriteString("^")
		lit, pos := "", 0
		verbs := 0
		for _, l := range locs {
			piece := k[pos:l[0]]
			if len(piece) > len(lit) {
				lit = piece
			}
			re.WriteString(regexp.QuoteMeta(piece))
			switch v := k[l[0]:l[1]]; {
			case v == "%%":
				re.WriteString("%")
			case strings.ContainsAny(v[len(v)-1:], "dxfg"):
				re.WriteString(`(-?[\d.,]+)`)
				verbs++
			default:
				re.WriteString(`(.+?)`)
				verbs++
			}
			pos = l[1]
		}
		if tail := k[pos:]; len(tail) > len(lit) {
			lit = tail
		}
		re.WriteString(regexp.QuoteMeta(k[pos:]) + "$")
		// Sin al menos una palabra fija, el patrón agarraría cualquier cosa.
		if verbs == 0 || !wordRe.MatchString(lit) {
			continue
		}
		r, err := regexp.Compile("(?s)" + re.String())
		if err != nil {
			continue
		}
		ps = append(ps, i18nPattern{r, lit, en})
	}
	// Los de literal más largo primero: son los más específicos.
	sort.SliceStable(ps, func(i, j int) bool { return len(ps[i].lit) > len(ps[j].lit) })
	i18nMu.Lock()
	catalog, patterns = m, ps
	i18nMu.Unlock()
	return nil
}

// T devuelve s en el idioma elegido. Si no hay traducción, s tal cual.
func T(s string) string {
	if Lang() != "en" || s == "" {
		return s
	}
	i18nMu.RLock()
	defer i18nMu.RUnlock()
	return translate(s)
}

func translate(s string) string {
	if en, ok := catalog[s]; ok {
		return en
	}
	if len(s) < 6 || !strings.Contains(s, " ") {
		return s
	}
	for _, p := range patterns {
		if !strings.Contains(s, p.lit) {
			continue
		}
		if m := p.re.FindStringSubmatch(s); m != nil {
			return fill(p.en, m[1:])
		}
	}
	return s
}

// fill pone los valores capturados en el formato en inglés, que puede reordenarlos con %[2]s.
func fill(en string, vals []string) string {
	next := 0
	return verbRe.ReplaceAllStringFunc(en, func(v string) string {
		if v == "%%" {
			return "%"
		}
		i := next
		if sm := verbRe.FindStringSubmatch(v); sm[1] != "" {
			fmt.Sscanf(sm[1], "[%d]", &i)
			i--
		}
		next = i + 1
		if i < 0 || i >= len(vals) {
			return ""
		}
		return translate(vals[i])
	})
}

// Tf es fmt.Sprintf con el formato traducido.
func Tf(format string, args ...any) string {
	return fmt.Sprintf(T(format), args...)
}
