package billing

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// edenor lee las facturas (liquidaciones de servicio público) de Edenor.
//
// Lo principal sale de la página 2, "Detalle de la liquidación":
//
//	Cargo fijo: ((4 días a $4000,0000) + (25 días a $3900,0000)) / 30,5 días total   $ 3800,00
//	Cargo variable con subsidio ((40,00 kWh) x (4 días a $70,0000) / 4) + ...       $ 13500,00
//	Cargo variable sin subsidio ((140,00 kWh) x (29 días a $160,0000) / 29) + ...   $ 24000,00
//
// más los bloques "Detalle - Conceptos eléctricos", "Detalle - Impuestos y Contribuciones" y
// "Detalle - Ajustes...". De la página 1: período, total de kWh, tarifa, resumen, subsidio
// informado, vencimientos y el gráfico de consumo diario por mes.
type edenor struct{}

func (edenor) ID() string   { return "edenor" }
func (edenor) Name() string { return "Edenor" }

func (edenor) Detect(d *Doc) bool {
	t := strings.ToLower(d.Text)
	return strings.Contains(t, "edenor") || strings.Contains(t, "distribuidora y comercializadora norte")
}

var (
	edPeriod    = regexp.MustCompile(`(?i)Per[ií]odo de consumo:?\s*(` + reDate + `)\s*(?:AL|A|-)\s*(` + reDate + `)`)
	edKWhDays   = regexp.MustCompile(`(?i)Total Consumo\s*(` + reNum + `)\s*kWh\s*en\s*(\d+)\s*` + reDias)
	edKWh       = regexp.MustCompile(`(?i)Total Consumo\s*(` + reNum + `)\s*kWh`)
	edCategory  = regexp.MustCompile(`(?i)\bTarifa:?\s+(T\d+(?:-[A-Z]+\d*)?)`)
	edCycle     = regexp.MustCompile(`(?i)-\s*(MENSUAL|BIMESTRAL)\s*-`)
	edIssue     = regexp.MustCompile(`(?i)Emisi[oó]n:?\s*(` + reDate + `)`)
	edMeterCurr = regexp.MustCompile(`(?i)Lectura actual[^\d\n]*(\d[\d.]*)`)
	edMeterPrev = regexp.MustCompile(`(?i)Lectura anterior[^\d\n]*(\d[\d.]*)`)

	// Bloques del detalle de la liquidación.
	edFixedStart = regexp.MustCompile(`(?i)^Cargo fijo\s*:`)
	edVarStart   = regexp.MustCompile(`(?i)^Cargo variable(?:\s+(con|sin)\s+subsidio)?\b`)
	edBlockCont  = regexp.MustCompile(`(?i)^(?:[\d(),$x+/]|` + reDias + `)`)
	edBlockTotal = regexp.MustCompile(`\$\s*(` + reAmount + `)` + reEnd)
	edFixedTramo = regexp.MustCompile(`(?i)\(\s*(\d+)\s*` + reDias + `\s*a\s*\$\s*(` + reNum + `)\s*\)`)
	edFixedDiv   = regexp.MustCompile(`(?i)\)\s*/\s*(` + reNum + `)\s*` + reDias)
	edVarTramo   = regexp.MustCompile(`(?i)\(\s*(` + reNum + `)\s*kWh\s*\)\s*x\s*\(\s*(\d+)\s*` + reDias + `\s*a\s*\$\s*(` + reNum + `)\s*\)`)

	// Bloques "Detalle - ...".
	edSecConcepts = regexp.MustCompile(`(?i)^Detalle\s*-\s*Conceptos el[eé]ctricos`)
	edSecTaxes    = regexp.MustCompile(`(?i)^Detalle\s*-\s*Impuestos`)
	edSecAdjust   = regexp.MustCompile(`(?i)^Detalle\s*-\s*Ajustes`)
	edItem        = regexp.MustCompile(`^(\d+)\s*-\s*(.+?)\s+(` + reAmount + `)$`)
	edTaxLine     = regexp.MustCompile(`^(.+?)\s+(` + reNum + `)\s*%\s+(` + reAmount + `)$`)
	edSecTotal    = regexp.MustCompile(`(?i)^Total\s*\$?\s*(` + reAmount + `)$`)

	// Resumen de la página 1.
	edSumElectric = regexp.MustCompile(`(?i)Conceptos El[eé]ctricos\s*\$\s*(` + reAmount + `)`)
	edSumTaxes    = regexp.MustCompile(`(?i)Impuestos y Contribuciones\s*(?:\(\d\))?\s*\$\s*(` + reAmount + `)`)
	edSumAdjust   = regexp.MustCompile(`(?i)Ajustes y otros conceptos\s*\$\s*(` + reAmount + `)`)
	edSumBalance  = regexp.MustCompile(`(?i)Saldo anterior\s*\$\s*(` + reAmount + `)`)
	edSumSubtotal = regexp.MustCompile(`(?im)^Subtotal\s*\$\s*(` + reAmount + `)`)
	edSumOther    = regexp.MustCompile(`(?im)^Otros Conceptos\s+(` + reAmount + `)$`)
	edSumTotal    = regexp.MustCompile(`(?i)Total a pagar\s*\$\s*(` + reAmount + `)`)
	edLighting    = regexp.MustCompile(`(?i)alumbrado p[uú]blico\s*(?:\(\d\))?\s*\$\s*(` + reAmount + `)`)
	edSubsidy     = regexp.MustCompile(`(?i)SUBSIDIO DEL ESTADO NACIONAL:\s*\$\s*(` + reAmount + `)`)
	edDue         = regexp.MustCompile(`(?i)Total AL\s*(?:\d\s*\w*\.?\s*)?VENCIMIENTO\s*(` + reDate + `)\s*\$\s*(` + reAmount + `)`)
	edDue1        = regexp.MustCompile(`(?i)Hasta el\s*(` + reDate + `)\s*TOTAL A PAGAR\s*\$\s*(` + reAmount + `)`)
	edDue2        = regexp.MustCompile(`(?i)Vencimiento con recargo hasta el\s*(` + reDate + `)\s*\$\s*(` + reAmount + `)`)

	// Gráfico "Evolución anual de su consumo".
	edBarLabel = regexp.MustCompile(`^(\d{2})/(\d{2})$`)
	edBarValue = regexp.MustCompile(`^\d{1,3},\d{1,2}$`)
)

type edParse struct {
	lines []string
	text  string // renglones normalizados unidos con \n
	b     Bill
	warn  []string
	conf  map[string]float64
	found map[string]bool
}

func (e edenor) Parse(d *Doc) ParseResult {
	p := &edParse{lines: lines(d.Text), conf: map[string]float64{}, found: map[string]bool{}}
	p.text = strings.Join(p.lines, "\n")
	p.b.Provider = e.ID()
	p.header()
	p.fixed()
	p.variable()
	p.sections()
	p.summary()
	p.history(d)
	p.confidence()
	b := p.b
	return ParseResult{Provider: e.ID(), Bill: b, Warnings: append(p.warn, b.Validate()...), Confidence: p.conf}
}

func (p *edParse) missing(field, what string) {
	p.warn = append(p.warn, "no se encontró "+what)
	p.conf[field] = 0
}

func (p *edParse) sub(re *regexp.Regexp) []string { return re.FindStringSubmatch(p.text) }

func (p *edParse) header() {
	if m := p.sub(edPeriod); m != nil {
		p.b.From, _ = dateAR(m[1])
		p.b.To, _ = dateAR(m[2])
		p.found["period"] = p.b.From != "" && p.b.To != ""
	}
	if m := p.sub(edKWhDays); m != nil {
		p.b.KWh = mustAR(m[1])
		fmt.Sscan(m[2], &p.b.Days)
		p.found["kwh"], p.found["days"] = true, true
	} else if m := p.sub(edKWh); m != nil {
		p.b.KWh = mustAR(m[1])
		p.found["kwh"] = true
	}
	if !p.found["period"] {
		p.missing("period", "el período de consumo")
	} else if p.b.Days == 0 {
		if f, err := parseDate(p.b.From); err == nil {
			if t, err := parseDate(p.b.To); err == nil {
				p.b.Days = daysBetween(f, t)
			}
		}
	}
	if !p.found["kwh"] {
		p.missing("kwh", "el total de kWh")
	}
	if m := p.sub(edCategory); m != nil {
		p.b.Category = strings.ToUpper(m[1])
		p.conf["category"] = 0.8
	} else {
		p.missing("category", "la tarifa")
	}
	if m := p.sub(edCycle); m != nil {
		p.b.Cycle = strings.ToLower(m[1])
	}
	if m := p.sub(edIssue); m != nil {
		p.b.IssueDate, _ = dateAR(m[1])
		p.conf["issue_date"] = 0.8
	}
	if m := p.sub(edMeterCurr); m != nil {
		p.b.MeterCurr = mustAR(m[1])
	}
	if m := p.sub(edMeterPrev); m != nil {
		p.b.MeterPrev = mustAR(m[1])
	}
}

// block junta el renglón i con los que siguen mientras parezcan continuación de la fórmula.
func (p *edParse) block(i int) string {
	parts := []string{p.lines[i]}
	for j := i + 1; j < len(p.lines) && j <= i+6; j++ {
		if !edBlockCont.MatchString(p.lines[j]) || edItem.MatchString(p.lines[j]) {
			break
		}
		parts = append(parts, p.lines[j])
	}
	return strings.Join(parts, " ")
}

// blockTotal saca el subtotal "$ 1234,56" de un bloque (puede venir metido en el medio de la
// fórmula por cómo está armado el PDF) y devuelve el bloque sin él.
func blockTotal(s string) (amount float64, rest string, ok bool) {
	loc := edBlockTotal.FindStringSubmatchIndex(s)
	if loc == nil {
		return 0, s, false
	}
	amount = mustAR(s[loc[2]:loc[3]])
	return amount, s[:loc[0]] + " " + s[loc[3]:], true
}

func (p *edParse) fixed() {
	for i, l := range p.lines {
		if !edFixedStart.MatchString(l) {
			continue
		}
		blk := p.block(i)
		amount, rest, ok := blockTotal(blk)
		for _, m := range edFixedTramo.FindAllStringSubmatch(rest, -1) {
			var t FixedTramo
			fmt.Sscan(m[1], &t.Days)
			t.PriceMonth = mustAR(m[2])
			p.b.Fixed.Tramos = append(p.b.Fixed.Tramos, t)
		}
		if m := edFixedDiv.FindStringSubmatch(rest); m != nil {
			p.b.Fixed.Divisor = mustAR(m[1])
		}
		if ok {
			p.b.Fixed.Amount = amount
			p.found["fixed"] = true
		}
		break
	}
	if len(p.b.Fixed.Tramos) > 0 && p.b.Fixed.Divisor == 0 {
		p.b.Fixed.Divisor = 30.5
		p.warn = append(p.warn, "no se encontró el divisor del cargo fijo: se usa 30,5")
	}
	if len(p.b.Fixed.Tramos) == 0 {
		p.warn = append(p.warn, "no se encontraron los tramos del cargo fijo")
	}
}

func (p *edParse) variable() {
	seen := map[bool]bool{}
	for i, l := range p.lines {
		m := edVarStart.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		blk := p.block(i)
		if !strings.Contains(strings.ToLower(blk), "kwh") {
			continue // renglón del resumen, no del detalle
		}
		// Sin "con/sin subsidio" (usuario sin subsidio) todo va como sin subsidio.
		subsidized := strings.EqualFold(m[1], "con")
		if seen[subsidized] {
			continue
		}
		seen[subsidized] = true
		amount, rest, ok := blockTotal(blk)
		for _, t := range edVarTramo.FindAllStringSubmatch(rest, -1) {
			v := VariableTramo{Subsidized: subsidized, KWh: mustAR(t[1]), PriceKWh: mustAR(t[3])}
			fmt.Sscan(t[2], &v.Days)
			p.b.Variable = append(p.b.Variable, v)
		}
		if ok {
			if subsidized {
				p.b.VariableSubsidized = amount
				p.found["variable_subsidized"] = true
			} else {
				p.b.VariableUnsubsidized = amount
				p.found["variable_unsubsidized"] = true
			}
		}
	}
	if len(p.b.Variable) == 0 {
		p.warn = append(p.warn, "no se encontraron los tramos del cargo variable")
	}
}

// section devuelve los renglones de un bloque "Detalle - ..." hasta su "Total" (incluido el
// monto del total) .
func (p *edParse) section(start *regexp.Regexp) (body []string, total float64, hasTotal, ok bool) {
	for i, l := range p.lines {
		if !start.MatchString(l) {
			continue
		}
		for _, x := range p.lines[i+1:] {
			if m := edSecTotal.FindStringSubmatch(x); m != nil {
				return body, mustAR(m[1]), true, true
			}
			if strings.HasPrefix(strings.ToLower(x), "detalle") {
				break
			}
			body = append(body, x)
		}
		return body, 0, false, true
	}
	return nil, 0, false, false
}

func (p *edParse) sections() {
	if body, total, hasTotal, ok := p.section(edSecConcepts); ok {
		for _, l := range body {
			m := edItem.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			name, amount := strings.TrimSpace(m[2]), mustAR(m[3])
			low := strings.ToLower(name)
			switch {
			case strings.HasPrefix(low, "cargo fijo"):
				if !p.found["fixed"] {
					p.b.Fixed.Amount, p.found["fixed"] = amount, true
				}
				p.found["fixed_item"] = near(amount, p.b.Fixed.Amount)
			case strings.HasPrefix(low, "cargo variable con subsidio"):
				if !p.found["variable_subsidized"] {
					p.b.VariableSubsidized, p.found["variable_subsidized"] = amount, true
				}
			case strings.HasPrefix(low, "cargo variable"):
				if !p.found["variable_unsubsidized"] {
					p.b.VariableUnsubsidized, p.found["variable_unsubsidized"] = amount, true
				}
			default:
				p.b.Bonuses = append(p.b.Bonuses, Item{Code: m[1], Name: name, Amount: amount})
			}
		}
		if hasTotal {
			p.b.Electric, p.found["electric_total"] = total, true
		}
	}
	if body, total, hasTotal, ok := p.section(edSecTaxes); ok {
		for _, l := range body {
			if m := edTaxLine.FindStringSubmatch(l); m != nil {
				p.b.Taxes = append(p.b.Taxes, Tax{Name: strings.TrimSpace(m[1]), Pct: mustAR(m[2]), Amount: mustAR(m[3])})
			}
		}
		if hasTotal {
			p.b.TaxesTotal, p.found["taxes_total"] = total, true
		}
	}
	if len(p.b.Taxes) == 0 {
		p.missing("taxes", "el detalle de impuestos")
	}
	if body, total, hasTotal, ok := p.section(edSecAdjust); ok {
		for _, l := range body {
			if m := edItem.FindStringSubmatch(l); m != nil {
				p.b.Adjustments = append(p.b.Adjustments, Item{Code: m[1], Name: strings.TrimSpace(m[2]), Amount: mustAR(m[3])})
			}
		}
		if hasTotal {
			p.b.AdjustmentsTotal, p.found["adjustments_total"] = total, true
		}
	}
}

func (p *edParse) summary() {
	amt := func(re *regexp.Regexp) (float64, bool) {
		if m := p.sub(re); m != nil {
			return mustAR(m[1]), true
		}
		return 0, false
	}
	if v, ok := amt(edSumElectric); ok {
		if p.found["electric_total"] && !near(v, p.b.Electric) {
			p.warn = append(p.warn, fmt.Sprintf("los conceptos eléctricos del resumen (%.2f) no coinciden con el detalle (%.2f)", v, p.b.Electric))
		}
		if !p.found["electric_total"] {
			p.b.Electric = v
		}
		p.found["electric_total"], p.found["electric_summary"] = true, true
	}
	if v, ok := amt(edSumTaxes); ok {
		if !p.found["taxes_total"] {
			p.b.TaxesTotal = v
		}
		p.found["taxes_total"], p.found["taxes_summary"] = true, near(v, p.b.TaxesTotal)
	}
	if v, ok := amt(edSumAdjust); ok {
		if !p.found["adjustments_total"] {
			p.b.AdjustmentsTotal = v
		}
		p.found["adjustments_total"], p.found["adjustments_summary"] = true, near(v, p.b.AdjustmentsTotal)
	}
	if !p.found["adjustments_total"] && len(p.b.Adjustments) > 0 {
		p.b.AdjustmentsTotal = sumItems(p.b.Adjustments)
	}
	if v, ok := amt(edSumBalance); ok {
		p.b.PreviousBalance = v
	}
	if v, ok := amt(edSumOther); ok {
		p.b.OtherConcepts = v
	}
	if v, ok := amt(edSumSubtotal); ok {
		p.b.Subtotal, p.found["subtotal"] = v, true
	}
	if v, ok := amt(edLighting); ok {
		p.b.PublicLighting, p.found["public_lighting"] = v, true
	} else {
		p.missing("public_lighting", "la tasa de alumbrado público (si la factura no la trae, dejala en 0)")
	}
	if v, ok := amt(edSubsidy); ok {
		p.b.SubsidyInformed, p.conf["subsidy_informed"] = v, 0.8
	} else {
		p.conf["subsidy_informed"] = 0
	}
	if v, ok := amt(edSumTotal); ok {
		p.b.Total, p.found["total"] = v, true
	} else {
		p.missing("total", "el total a pagar")
	}
	for _, m := range edDue.FindAllStringSubmatch(p.text, -1) {
		if d, ok := dateAR(m[1]); ok {
			p.b.DueDates = append(p.b.DueDates, Due{Date: d, Amount: mustAR(m[2])})
		}
	}
	if len(p.b.DueDates) == 0 {
		for _, re := range []*regexp.Regexp{edDue1, edDue2} {
			if m := p.sub(re); m != nil {
				if d, ok := dateAR(m[1]); ok {
					p.b.DueDates = append(p.b.DueDates, Due{Date: d, Amount: mustAR(m[2])})
				}
			}
		}
	}
	if len(p.b.DueDates) == 0 {
		p.missing("due_dates", "los vencimientos")
	}
}

// history lee las barras del gráfico de consumo diario: un renglón con las etiquetas AA/MM y,
// arriba, los valores; cada valor va con la etiqueta que tiene más cerca en X.
func (p *edParse) history(d *Doc) {
	for _, rows := range d.Pages {
		for i, r := range rows {
			type label struct {
				month string
				x     float64
			}
			var labels []label
			for _, s := range r.Segs {
				if m := edBarLabel.FindStringSubmatch(s.Text); m != nil {
					labels = append(labels, label{"20" + m[1] + "-" + m[2], (s.X0 + s.X1) / 2})
				}
			}
			if len(labels) < 3 {
				continue
			}
			vals := map[int]float64{}
			dist := map[int]float64{}
			for _, up := range rows[:i] {
				if up.Y-r.Y > 200 {
					continue
				}
				for _, s := range up.Segs {
					if !edBarValue.MatchString(s.Text) {
						continue
					}
					x := (s.X0 + s.X1) / 2
					bi, bd := -1, 20.0
					for li, l := range labels {
						if dd := math.Abs(l.x - x); dd < bd {
							bi, bd = li, dd
						}
					}
					if bi >= 0 {
						if old, ok := dist[bi]; !ok || bd < old {
							vals[bi], dist[bi] = mustAR(s.Text), bd
						}
					}
				}
			}
			if len(vals) == 0 {
				continue
			}
			for li, l := range labels {
				v, ok := vals[li]
				if !ok {
					continue
				}
				u := DailyUse{Month: l.month, KWhDay: v}
				// Una barra fuera de orden (más vieja que la anterior) es la del año anterior.
				if n := len(p.b.History); n > 0 && l.month < p.b.History[n-1].Month {
					u.PrevYear = true
				}
				p.b.History = append(p.b.History, u)
			}
			sort.SliceStable(p.b.History, func(a, b int) bool { return !p.b.History[a].PrevYear && p.b.History[b].PrevYear })
			return
		}
	}
}

// confidence pone la confianza de cada campo según si se pudo verificar contra otro dato.
func (p *edParse) confidence() {
	b := &p.b
	score := func(found, checked bool) float64 {
		switch {
		case !found:
			return 0
		case checked:
			return 1
		default:
			return 0.5
		}
	}
	subA, subK := b.variableFromTramos(true)
	unsA, unsK := b.variableFromTramos(false)
	kwhOK := len(b.Variable) > 0 && math.Abs(subK+unsK-b.KWh) < 0.05 || (b.MeterCurr > 0 && math.Abs(b.MeterCurr-b.MeterPrev-b.KWh) < 0.5)
	if p.found["period"] {
		from, _ := parseDate(b.From)
		to, _ := parseDate(b.To)
		p.conf["period"] = score(true, !p.found["days"] || daysBetween(from, to) == b.Days)
	}
	if p.found["kwh"] {
		p.conf["kwh"] = score(true, kwhOK)
	}
	p.conf["fixed"] = score(p.found["fixed"], len(b.Fixed.Tramos) > 0 && near(b.fixedFromTramos(), b.Fixed.Amount))
	p.conf["variable_subsidized"] = score(p.found["variable_subsidized"], near(subA, b.VariableSubsidized))
	if !p.found["variable_subsidized"] && subK == 0 {
		p.conf["variable_subsidized"] = 0.8 // no tiene subsidio: está bien que no esté
	}
	p.conf["variable_unsubsidized"] = score(p.found["variable_unsubsidized"], near(unsA, b.VariableUnsubsidized))
	p.conf["variable"] = score(len(b.Variable) > 0, kwhOK && near(subA, b.VariableSubsidized) && near(unsA, b.VariableUnsubsidized))
	elecSum := b.Fixed.Amount + b.VariableSubsidized + b.VariableUnsubsidized + sumItems(b.Bonuses) + b.OtherConcepts
	elecOK := near(elecSum, b.Electric)
	p.conf["electric_total"] = score(p.found["electric_total"], elecOK)
	p.conf["bonuses"] = score(true, elecOK)
	if _, ok := p.conf["taxes"]; !ok {
		taxSum, pctOK := 0.0, true
		for _, t := range b.Taxes {
			taxSum += t.Amount
			pctOK = pctOK && near(t.Pct/100*b.Electric, t.Amount)
		}
		p.conf["taxes"] = score(true, pctOK && near(taxSum, b.TaxesTotal))
	}
	p.conf["taxes_total"] = score(p.found["taxes_total"], near(sumTaxes(b.Taxes), b.TaxesTotal))
	p.conf["adjustments"] = score(true, near(sumItems(b.Adjustments), b.AdjustmentsTotal))
	p.conf["adjustments_total"] = p.conf["adjustments"]
	sub := b.Electric + b.TaxesTotal + b.AdjustmentsTotal + b.PreviousBalance
	p.conf["subtotal"] = score(p.found["subtotal"], near(sub, b.Subtotal))
	totalOK := near(sub+b.PublicLighting, b.Total)
	if _, ok := p.conf["public_lighting"]; !ok {
		p.conf["public_lighting"] = score(true, totalOK)
	}
	if _, ok := p.conf["total"]; !ok {
		p.conf["total"] = score(true, totalOK)
		if !totalOK && len(b.DueDates) > 0 && near(b.DueDates[0].Amount, b.Total) {
			p.conf["total"] = 0.8 // coincide con el vencimiento pero no con la suma de conceptos
		}
	}
	if _, ok := p.conf["due_dates"]; !ok {
		p.conf["due_dates"] = score(true, near(b.DueDates[0].Amount, b.Total))
	}
	if len(b.History) > 0 {
		p.conf["history"] = 0.8
		for _, h := range b.History {
			// La barra del período facturado se puede comparar con kWh / días.
			if b.Days > 0 && !h.PrevYear && math.Abs(h.KWhDay-b.KWh/float64(b.Days)) < 0.01 {
				p.conf["history"] = 1
			}
		}
	} else {
		p.conf["history"] = 0
	}
	if b.MeterCurr > 0 {
		p.conf["meter"] = score(true, math.Abs(b.MeterCurr-b.MeterPrev-b.KWh) < 0.5)
	}
}

func sumTaxes(t []Tax) float64 {
	s := 0.0
	for _, x := range t {
		s += x.Amount
	}
	return s
}
