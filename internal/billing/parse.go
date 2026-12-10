package billing

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Parser lee las facturas de una distribuidora. Para sumar otra, se implementa esta
// interfaz y se agrega a parsers.
type Parser interface {
	ID() string   // valor del setting billing.provider
	Name() string // nombre para la UI
	// Detect dice si el texto parece una factura de esta distribuidora.
	Detect(doc *Doc) bool
	// Parse arma la factura con lo que encuentre. Nunca lee titular, dirección, cuenta,
	// medidor ni código de pago.
	Parse(doc *Doc) ParseResult
}

// ParseResult es la respuesta de POST /api/billing/parse.
type ParseResult struct {
	Provider string `json:"provider"`
	Bill     Bill   `json:"bill"`
	// Warnings: lo que no se encontró o no cierra (la UI lo muestra para revisar).
	Warnings []string `json:"warnings"`
	// Confidence por campo de Bill (clave JSON): 1 = leído y verificado contra otro dato de la
	// factura, 0.8 = leído sin forma de verificarlo, 0.5 = leído pero no cierra, 0 = no está.
	Confidence map[string]float64 `json:"confidence"`
}

var parsers = []Parser{edenor{}}

func parserByID(id string) Parser {
	for _, p := range parsers {
		if p.ID() == id {
			return p
		}
	}
	return nil
}

// ---------- números y fechas en formato argentino ----------

// parseAR lee "1.234,56", "-1.000,00", "12300,00", "300" o "0,0010". El punto es separador
// de miles y la coma decimal.
func parseAR(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, " ", "")
	s = strings.TrimPrefix(s, "$")
	s = strings.ReplaceAll(s, ".", "")
	s = strings.ReplaceAll(s, ",", ".")
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

// mustAR es parseAR para textos que ya pasaron por una regexp de número.
func mustAR(s string) float64 {
	v, _ := parseAR(s)
	return v
}

// dateAR pasa "10/03/2025" a "2025-03-10".
func dateAR(s string) (string, bool) {
	t, err := time.Parse("02/01/2006", strings.TrimSpace(s))
	if err != nil {
		return "", false
	}
	return t.Format(dateLayout), true
}

// Piezas de regexp comunes.
const (
	reAmount = `-?\s*[\d.]*\d,\d{2}`    // monto con dos decimales: 1.234,56 o -250,50
	reNum    = `[\d.]*\d(?:,\d+)?`      // número cualquiera: 300, 50,00, 3000,0000
	reDate   = `\d{2}/\d{2}/\d{4}`      // 10/03/2025
	reDias   = `d\s*[ií]\s*a\s*s`       // "días" aunque la extracción meta espacios
	reEnd    = `(?:[^\d)%,.]|[.,]\D|$)` // fin de un monto (que no siga un dígito ni ")")
)

var reSpaces = regexp.MustCompile(`[ \t\x{00a0}]+`)

// lines parte el texto en renglones con los espacios normalizados.
func lines(text string) []string {
	raw := strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\f' })
	out := make([]string, 0, len(raw))
	for _, l := range raw {
		l = strings.TrimSpace(reSpaces.ReplaceAllString(l, " "))
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}
