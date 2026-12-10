package billing

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strings"

	"github.com/dslipak/pdf"
)

// Doc es el texto de un PDF, listo para los parsers.
//
// Text tiene los renglones de cada página (las páginas empiezan con \f); si una página tiene
// dos columnas va primero la izquierda entera y después la derecha, así cada bloque de la
// factura queda junto. Dentro de un renglón, los huecos grandes quedan como "   ".
// Pages tiene los mismos renglones con su posición, para lo que depende de dónde está cada
// cosa (por ejemplo las barras de un gráfico).
type Doc struct {
	Text  string
	Pages [][]Row
}

// Row es un renglón de una página: Y crece hacia arriba (coordenadas del PDF, en puntos).
type Row struct {
	Y    float64
	Segs []Seg
}

// Seg es un pedazo de texto continuo de un renglón, de X0 a X1.
type Seg struct {
	X0, X1 float64
	Text   string
}

// PDFText extrae el texto de un PDF en Go puro (github.com/dslipak/pdf).
//
// La librería devuelve glifos sueltos con su posición, sin espacios: acá se arman los
// renglones (por Y), se reponen los espacios (por la distancia entre glifos) y se separan
// las columnas (por la canaleta vacía entre ellas).
func PDFText(r io.ReaderAt, size int64) (doc *Doc, err error) {
	// La librería entra en pánico con algunos PDFs raros: se convierte en error.
	defer func() {
		if e := recover(); e != nil {
			doc, err = nil, fmt.Errorf("no se pudo leer el PDF: %v", e)
		}
	}()
	rd, err := pdf.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("no se pudo abrir el PDF: %w", err)
	}
	doc = &Doc{}
	var out strings.Builder
	for i := 1; i <= rd.NumPage(); i++ {
		page := rd.Page(i)
		if page.V.IsNull() {
			continue
		}
		width := 595.0 // A4 si la página no dice
		if mb := mediaBox(page); mb.Len() == 4 {
			if w := mb.Index(2).Float64() - mb.Index(0).Float64(); w > 0 {
				width = w
			}
		}
		rows, perr := pageRows(page)
		out.WriteString("\f")
		if perr != nil {
			// Una página ilegible no tira abajo el resto.
			fmt.Fprintf(&out, "[página %d ilegible: %v]\n", i, perr)
			doc.Pages = append(doc.Pages, nil)
			continue
		}
		doc.Pages = append(doc.Pages, rows)
		out.WriteString(layout(rows, width))
	}
	doc.Text = out.String()
	if strings.TrimSpace(strings.ReplaceAll(doc.Text, "\f", "")) == "" {
		return doc, fmt.Errorf("el PDF no tiene texto (¿es una imagen escaneada?)")
	}
	return doc, nil
}

// mediaBox busca la MediaBox de la página o de sus padres (la librería no la exporta).
func mediaBox(p pdf.Page) pdf.Value {
	for v := p.V; !v.IsNull(); v = v.Key("Parent") {
		if r := v.Key("MediaBox"); !r.IsNull() {
			return r
		}
	}
	return pdf.Value{}
}

type glyph struct {
	x, y, w, size float64
	s             string
}

func pageRows(page pdf.Page) (rows []Row, err error) {
	defer func() {
		if e := recover(); e != nil {
			err = fmt.Errorf("%v", e)
		}
	}()
	var gs []glyph
	for _, t := range page.Content().Text {
		if strings.TrimSpace(t.S) == "" && t.S != " " {
			continue
		}
		size := t.FontSize
		if size <= 0 {
			size = 8
		}
		gs = append(gs, glyph{x: t.X, y: t.Y, w: t.W, size: size, s: t.S})
	}
	return groupRows(gs), nil
}

// groupRows junta los glifos en renglones (Y parecida, con tolerancia proporcional a la
// letra) y cada renglón en segmentos.
func groupRows(gs []glyph) []Row {
	sort.SliceStable(gs, func(a, b int) bool { return gs[a].y > gs[b].y })
	var groups [][]glyph
	for _, g := range gs {
		if n := len(groups); n > 0 {
			ref := groups[n-1][0]
			if math.Abs(ref.y-g.y) <= 0.35*math.Min(ref.size, g.size) {
				groups[n-1] = append(groups[n-1], g)
				continue
			}
		}
		groups = append(groups, []glyph{g})
	}
	rows := make([]Row, 0, len(groups))
	for _, r := range groups {
		sort.SliceStable(r, func(a, b int) bool { return r[a].x < r[b].x })
		rows = append(rows, Row{Y: r[0].y, Segs: segments(r)})
	}
	return rows
}

// segments junta los glifos de un renglón: un espacio si están algo separados y un segmento
// nuevo si la distancia es de columna.
func segments(r []glyph) []Seg {
	var segs []Seg
	var cur strings.Builder
	var x0, end float64
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			segs = append(segs, Seg{X0: x0, X1: end, Text: t})
		}
		cur.Reset()
	}
	for i, g := range r {
		if i == 0 {
			x0, end = g.x, g.x+g.w
			cur.WriteString(g.s)
			continue
		}
		gap := g.x - end
		switch {
		case gap > 2.2*g.size:
			flush()
			x0, end = g.x, g.x
		case gap > 0.18*g.size && !strings.HasSuffix(cur.String(), " ") && g.s != " ":
			cur.WriteByte(' ')
		}
		cur.WriteString(g.s)
		if e := g.x + g.w; e > end {
			end = e
		}
	}
	flush()
	return segs
}

// layout escribe los renglones de una página como texto, columna izquierda primero.
func layout(rows []Row, width float64) string {
	// Los segmentos que empiezan antes de la canaleta van a la izquierda y los demás a la
	// derecha, salvo en los renglones con un segmento que la cruza (ancho completo).
	mid, ok := gutter(rows, width)
	var left, right []string
	for _, r := range rows {
		full := !ok
		for _, s := range r.Segs {
			if s.X0 < mid && s.X1 > mid {
				full = true
			}
		}
		var l, rr []string
		for _, s := range r.Segs {
			if full || s.X0 < mid {
				l = append(l, s.Text)
			} else {
				rr = append(rr, s.Text)
			}
		}
		if len(l) > 0 {
			left = append(left, strings.Join(l, "   "))
		}
		if len(rr) > 0 {
			right = append(right, strings.Join(rr, "   "))
		}
	}
	var b strings.Builder
	for _, l := range left {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	if len(right) > 0 {
		b.WriteByte('\n')
		for _, l := range right {
			b.WriteString(l)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// gutter elige la X de la canaleta entre columnas: la que menos segmentos cruzan en el
// tercio del medio de la página (el centro del tramo más ancho con ese mínimo). ok=false si
// la página no parece tener dos columnas.
func gutter(rows []Row, width float64) (x float64, ok bool) {
	total := 0
	for _, r := range rows {
		total += len(r.Segs)
	}
	if total == 0 {
		return width / 2, false
	}
	best, bestN, bestRun := width/2, total+1, 0
	run, runN := 0, -1
	for c := width * 0.35; c <= width*0.65; c++ {
		n := 0
		for _, r := range rows {
			for _, s := range r.Segs {
				if s.X0 < c && s.X1 > c {
					n++
				}
			}
		}
		if n == runN {
			run++
		} else {
			run, runN = 1, n
		}
		if n < bestN || (n == bestN && run > bestRun) {
			bestN, bestRun = n, run
			best = c - float64(run-1)/2
		}
	}
	return best, float64(bestN) <= 0.1*float64(len(rows))
}
