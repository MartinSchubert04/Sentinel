package billing

import (
	"math"
	"time"
)

// Cómo se leen los tramos.
//
// Cada tramo dice "N días a $precio": el precio rigió N días del período. Los tramos que
// cubren el período entero (N = días del período) valen de punta a punta; los parciales se
// ubican uno detrás de otro en el orden en que aparecen (4 días y después 25 días = el precio
// de los 25 días es el más nuevo). En el cargo variable cada tramo trae además los kWh que se
// cobraron a ese precio.
//
// El precio "vigente" en un día del período es el de los tramos que cubren ese día y que
// tuvieron kWh (promedio ponderado por kWh si hay más de uno); si ninguno tuvo kWh, el
// promedio de los que lo cubren. El precio "promedio" es subtotal / kWh del concepto.

type span struct {
	start, days int
	kwh, price  float64
}

// place ubica los tramos dentro de un período de `period` días.
func place(days []int, kwh, price []float64, period int) []span {
	out := make([]span, len(days))
	cum := 0
	for i, d := range days {
		s := span{days: d, kwh: kwh[i], price: price[i]}
		if d >= period || period <= 0 {
			s.start = 0
		} else {
			if cum+d > period {
				cum = 0 // empieza otra secuencia de tramos parciales
			}
			s.start = cum
			cum += d
		}
		out[i] = s
	}
	return out
}

// priceAt es el precio vigente el día `day` (0 = primer día del período).
func priceAt(spans []span, day int) (float64, bool) {
	var wsum, ksum, psum float64
	n := 0
	for _, s := range spans {
		if day < s.start || (day >= s.start+s.days && s.days > 0) {
			continue
		}
		n++
		psum += s.price
		if s.kwh > 0 {
			wsum += s.kwh * s.price
			ksum += s.kwh
		}
	}
	switch {
	case ksum > 0:
		return wsum / ksum, true
	case n > 0:
		return psum / float64(n), true
	}
	return 0, false
}

// average es el precio promedio ponderado por kWh (o por días si no hubo kWh).
func average(spans []span) float64 {
	var wk, k, wd, d float64
	for _, s := range spans {
		wk += s.kwh * s.price
		k += s.kwh
		wd += float64(s.days) * s.price
		d += float64(s.days)
	}
	switch {
	case k > 0:
		return wk / k
	case d > 0:
		return wd / d
	}
	return 0
}

func (b *Bill) variableSpans(subsidized bool) []span {
	var days []int
	var kwh, price []float64
	for _, t := range b.Variable {
		if t.Subsidized == subsidized {
			days, kwh, price = append(days, t.Days), append(kwh, t.KWh), append(price, t.PriceKWh)
		}
	}
	return place(days, kwh, price, b.Days)
}

func (b *Bill) fixedSpans() []span {
	days := make([]int, len(b.Fixed.Tramos))
	kwh := make([]float64, len(b.Fixed.Tramos))
	price := make([]float64, len(b.Fixed.Tramos))
	for i, t := range b.Fixed.Tramos {
		days[i], price[i] = t.Days, t.PriceMonth
	}
	return place(days, kwh, price, b.Days)
}

// PricePair: precio del kWh (sin impuestos) vigente al final del período y promedio.
type PricePair struct {
	Last float64 `json:"last"`
	Avg  float64 `json:"avg"`
}

// BillPrices son los precios que se deducen de una factura.
type BillPrices struct {
	BillID int64  `json:"bill_id"`
	From   string `json:"from"`
	To     string `json:"to"`
	Days   int    `json:"days"`

	Subsidized   PricePair `json:"kwh_subsidized"`   // $/kWh con subsidio, sin impuestos
	Unsubsidized PricePair `json:"kwh_unsubsidized"` // $/kWh sin subsidio, sin impuestos

	SubsidizedKWh    float64 `json:"subsidized_kwh"`     // kWh cobrados con subsidio
	SubsidizedKWhDay float64 `json:"subsidized_kwh_day"` // ídem por día
	UnsubsidizedKWh  float64 `json:"unsubsidized_kwh"`
	// CapReached: hubo kWh sin subsidio, o sea que los subsidiados son el tope del período.
	CapReached bool    `json:"cap_reached"`
	KWhDay     float64 `json:"kwh_day"` // consumo promedio del período

	FixedMonth   float64 `json:"fixed_month"`   // cargo fijo mensual vigente al final del período
	FixedDivisor float64 `json:"fixed_divisor"` // días por mes del prorrateo
	FixedDay     float64 `json:"fixed_day"`     // cargo fijo por día (mensual / divisor)

	TaxPct         float64 `json:"tax_pct"`         // suma de los % de impuestos
	PublicLighting float64 `json:"public_lighting"` // tasa de alumbrado (monto por factura)
	// BonusRatio: bonificaciones / (cargo fijo + variable). Negativo si son descuentos.
	BonusRatio float64 `json:"bonus_ratio"`
}

func pricesOf(b *Bill) BillPrices {
	p := BillPrices{BillID: b.ID, From: b.From, To: b.To, Days: b.Days, TaxPct: round4(b.taxPct()), PublicLighting: b.PublicLighting}
	last := b.Days - 1
	if last < 0 {
		last = 0
	}
	sub, uns := b.variableSpans(true), b.variableSpans(false)
	p.Subsidized.Last, _ = priceAt(sub, last)
	p.Subsidized.Avg = average(sub)
	p.Unsubsidized.Last, _ = priceAt(uns, last)
	p.Unsubsidized.Avg = average(uns)
	_, p.SubsidizedKWh = b.variableFromTramos(true)
	_, p.UnsubsidizedKWh = b.variableFromTramos(false)
	p.CapReached = p.SubsidizedKWh > 0 && p.UnsubsidizedKWh > 0
	if b.Days > 0 {
		p.SubsidizedKWhDay = p.SubsidizedKWh / float64(b.Days)
		p.KWhDay = b.KWh / float64(b.Days)
	}
	p.FixedDivisor = b.Fixed.Divisor
	if p.FixedDivisor <= 0 {
		p.FixedDivisor = 30.5
	}
	if fm, ok := priceAt(b.fixedSpans(), last); ok {
		p.FixedMonth = fm
	} else if b.Days > 0 {
		p.FixedMonth = b.Fixed.Amount / float64(b.Days) * p.FixedDivisor
	}
	p.FixedDay = p.FixedMonth / p.FixedDivisor
	if base := b.Fixed.Amount + b.VariableSubsidized + b.VariableUnsubsidized; base > 0 {
		p.BonusRatio = sumItems(b.Bonuses) / base
	}
	return p.rounded()
}

func (p BillPrices) rounded() BillPrices {
	p.Subsidized = PricePair{round4(p.Subsidized.Last), round4(p.Subsidized.Avg)}
	p.Unsubsidized = PricePair{round4(p.Unsubsidized.Last), round4(p.Unsubsidized.Avg)}
	p.SubsidizedKWh, p.UnsubsidizedKWh = round2(p.SubsidizedKWh), round2(p.UnsubsidizedKWh)
	p.SubsidizedKWhDay, p.KWhDay = round4(p.SubsidizedKWhDay), round4(p.KWhDay)
	p.FixedMonth, p.FixedDay = round4(p.FixedMonth), round4(p.FixedDay)
	p.BonusRatio = math.Round(p.BonusRatio*1e6) / 1e6
	return p
}

// Cap es el tope de kWh subsidiados.
type Cap struct {
	Known  bool    `json:"known"`
	KWhDay float64 `json:"kwh_day"` // tope por día; si !Known, lo mínimo que se sabe que es
	// Source: "setting" (cargado a mano), "bill" (deducido de una factura que lo pasó),
	// "no_subsidy" (la última factura no tiene kWh subsidiados) o "unknown" (ninguna factura
	// pasó el tope: se sabe que es al menos KWhDay).
	Source string `json:"source"`
	BillID int64  `json:"bill_id,omitempty"`
}

// capOf busca el tope de subsidio. bills va de la más nueva a la más vieja.
func capOf(bills []Bill, capMonth float64) Cap {
	if capMonth > 0 {
		return Cap{Known: true, KWhDay: round4(capMonth / 30), Source: "setting"}
	}
	if len(bills) == 0 {
		return Cap{Source: "unknown"}
	}
	if p := pricesOf(&bills[0]); p.SubsidizedKWh == 0 && p.UnsubsidizedKWh > 0 {
		return Cap{Known: true, Source: "no_subsidy"}
	}
	lower := 0.0
	for i := range bills {
		p := pricesOf(&bills[i])
		if p.CapReached {
			return Cap{Known: true, KWhDay: p.SubsidizedKWhDay, Source: "bill", BillID: bills[i].ID}
		}
		lower = math.Max(lower, p.SubsidizedKWhDay)
	}
	return Cap{KWhDay: round4(lower), Source: "unknown"}
}

// Change es una variación de precio contra la factura anterior.
type Change struct {
	Field string  `json:"field"`
	Label string  `json:"label"`
	Prev  float64 `json:"prev"`
	Curr  float64 `json:"curr"`
	Pct   float64 `json:"pct"` // variación %, positiva si aumentó
}

func changes(curr, prev BillPrices) []Change {
	var out []Change
	add := func(field, label string, a, b float64) {
		if a == 0 || b == 0 || math.Abs(b-a)/a < 0.001 {
			return
		}
		out = append(out, Change{Field: field, Label: label, Prev: a, Curr: b, Pct: round2((b - a) / a * 100)})
	}
	add("kwh_subsidized", "kWh con subsidio", prev.Subsidized.Last, curr.Subsidized.Last)
	add("kwh_unsubsidized", "kWh sin subsidio", prev.Unsubsidized.Last, curr.Unsubsidized.Last)
	add("fixed_month", "Cargo fijo mensual", prev.FixedMonth, curr.FixedMonth)
	add("tax_pct", "Impuestos (%)", prev.TaxPct, curr.TaxPct)
	add("public_lighting", "Alumbrado público", prev.PublicLighting, curr.PublicLighting)
	add("subsidized_kwh_day", "kWh subsidiados por día", prev.SubsidizedKWhDay, curr.SubsidizedKWhDay)
	return out
}

// Marginal es lo que cuesta el próximo kWh.
type Marginal struct {
	Kind  string  `json:"kind"`  // "subsidized" o "unsubsidized"
	Price float64 `json:"price"` // $/kWh sin impuestos
	Final float64 `json:"final"` // $/kWh con impuestos: price × (1 + tax_pct/100)
	// ProjectedKWh y CapKWh: consumo estimado del período en curso y tope de subsidio del
	// período (null si no se sabe). Si el estimado pasa el tope, el kWh que se suma hoy
	// termina cobrándose sin subsidio, aunque el tope todavía no se haya alcanzado.
	ProjectedKWh float64  `json:"projected_kwh"`
	CapKWh       *float64 `json:"cap_kwh"`
	Reason       string   `json:"reason"`
}

// TaxRate es un impuesto con su %, para la UI.
type TaxRate struct {
	Name string  `json:"name"`
	Pct  float64 `json:"pct"`
}

// Tariff es la respuesta de GET /api/billing/tariff.
type Tariff struct {
	Currency string `json:"currency"`
	BillPrices
	Taxes    []TaxRate `json:"taxes"`
	Cap      Cap       `json:"subsidy_cap"`
	Marginal Marginal  `json:"marginal"`
	// Changes: lo que cambió contra la factura anterior (vacío si no hay anterior).
	Changes []Change `json:"changes"`
	// History: precios de cada factura, de la más nueva a la más vieja.
	History []BillPrices `json:"history"`
}

func tariffOf(bills []Bill, cfg config, fc *Forecast) Tariff {
	t := Tariff{Currency: cfg.Currency, BillPrices: pricesOf(&bills[0]), Cap: capOf(bills, cfg.CapMonth), Changes: []Change{}, Taxes: []TaxRate{}}
	for _, x := range bills[0].Taxes {
		t.Taxes = append(t.Taxes, TaxRate{x.Name, x.Pct})
	}
	for i := range bills {
		t.History = append(t.History, pricesOf(&bills[i]))
	}
	if len(t.History) > 1 {
		t.Changes = changes(t.History[0], t.History[1])
	}
	if fc != nil {
		t.Marginal = fc.Marginal
	}
	return t
}

// marginalOf arma el precio marginal: con subsidio si el consumo estimado del período
// entra en el tope, sin subsidio si lo pasa (o si no hay subsidio).
func marginalOf(p BillPrices, c Cap, days int, projected float64) Marginal {
	m := Marginal{ProjectedKWh: round2(projected)}
	switch {
	case c.Source == "no_subsidy" || p.Subsidized.Last == 0:
		m.Kind, m.Price, m.Reason = "unsubsidized", p.Unsubsidized.Last, "la factura no tiene kWh con subsidio"
	case !c.Known:
		m.Kind, m.Price = "subsidized", p.Subsidized.Last
		m.Reason = "ninguna factura pasó el tope de subsidio: se toma el precio con subsidio"
	default:
		capKWh := round2(c.KWhDay * float64(days))
		m.CapKWh = &capKWh
		if projected > capKWh {
			m.Kind, m.Price = "unsubsidized", p.Unsubsidized.Last
			m.Reason = "el consumo estimado del período pasa el tope de subsidio"
		} else {
			m.Kind, m.Price = "subsidized", p.Subsidized.Last
			m.Reason = "el consumo estimado del período entra en el tope de subsidio"
		}
	}
	if m.Price == 0 && m.Kind == "unsubsidized" {
		m.Price = p.Subsidized.Last // factura sin tramos sin subsidio: mejor esto que 0
	}
	m.Final = round4(m.Price * (1 + p.TaxPct/100))
	return m
}

// billAt es la factura cuyos precios valen en t: la de inicio de período más reciente que
// no sea posterior a t (o la más vieja si t es anterior a todas). bills, de la más nueva a
// la más vieja. inPeriod dice si t cae dentro del período facturado.
func billAt(bills []Bill, t time.Time) (b *Bill, inPeriod bool) {
	if len(bills) == 0 {
		return nil, false
	}
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
	for i := range bills {
		from, err := parseDate(bills[i].From)
		if err != nil || from.After(day) {
			continue
		}
		to, err := parseDate(bills[i].To)
		return &bills[i], err == nil && !day.After(to)
	}
	return &bills[len(bills)-1], true
}

// historicalPrice: precio final del kWh en un día de un período ya facturado, según si esa
// factura pasó el tope (el kWh marginal fue sin subsidio) y el precio que regía ese día.
func historicalPrice(b *Bill, t time.Time) float64 {
	p := pricesOf(b)
	from, _ := parseDate(b.From)
	day := daysBetween(from, time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local))
	if day < 0 {
		day = 0
	}
	if day >= b.Days && b.Days > 0 {
		day = b.Days - 1
	}
	subsidized := p.SubsidizedKWh > 0 && !p.CapReached
	price, ok := priceAt(b.variableSpans(subsidized), day)
	if !ok || price == 0 {
		price = p.Unsubsidized.Last
		if subsidized || price == 0 {
			price = p.Subsidized.Last
		}
	}
	return price * (1 + p.TaxPct/100)
}
