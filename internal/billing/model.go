package billing

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// Bill es una factura de luz tal como se guarda. No tiene titular, dirección, número de
// cuenta, medidor ni código de pago: el parser no los lee y la API no los acepta.
// Fechas en formato AAAA-MM-DD; montos en la moneda de la factura (con su signo:
// bonificaciones y ajustes a favor van negativos).
type Bill struct {
	ID        int64  `json:"id,omitempty"`
	Provider  string `json:"provider"`             // distribuidora: "edenor"
	Category  string `json:"category,omitempty"`   // tarifa: "T1-R2"
	Cycle     string `json:"cycle,omitempty"`      // "mensual", "bimestral"
	IssueDate string `json:"issue_date,omitempty"` // emisión

	From string  `json:"from"` // inicio del período de consumo
	To   string  `json:"to"`   // fin del período (día de la lectura)
	Days int     `json:"days"` // días facturados (hasta - desde)
	KWh  float64 `json:"kwh"`  // consumo total del período

	MeterPrev float64 `json:"meter_prev,omitempty"` // lectura anterior
	MeterCurr float64 `json:"meter_curr,omitempty"` // lectura actual

	Fixed FixedCharge `json:"fixed"`
	// Variable: tramos del cargo variable. Cada tramo es (kWh) x (días a $precio) / días: los
	// kWh se cobran al precio indicado; los días dicen qué parte del período cubre el precio.
	Variable             []VariableTramo `json:"variable"`
	VariableSubsidized   float64         `json:"variable_subsidized"`   // subtotal "con subsidio"
	VariableUnsubsidized float64         `json:"variable_unsubsidized"` // subtotal "sin subsidio"
	Bonuses              []Item          `json:"bonuses"`               // bonificaciones y otros conceptos eléctricos
	OtherConcepts        float64         `json:"other_concepts"`        // "Otros conceptos" del resumen
	Electric             float64         `json:"electric_total"`        // "Conceptos eléctricos" (base de los impuestos)

	Taxes      []Tax   `json:"taxes"`
	TaxesTotal float64 `json:"taxes_total"`

	Adjustments      []Item  `json:"adjustments"` // correcciones, bonificaciones fuera de la base imponible
	AdjustmentsTotal float64 `json:"adjustments_total"`
	PreviousBalance  float64 `json:"previous_balance"`
	Subtotal         float64 `json:"subtotal"`

	PublicLighting  float64 `json:"public_lighting"`  // tasa municipal de alumbrado público (monto fijo)
	SubsidyInformed float64 `json:"subsidy_informed"` // subsidio del Estado Nacional informado (no suma)
	Total           float64 `json:"total"`
	DueDates        []Due   `json:"due_dates"`

	// History: consumo diario promedio por mes que trae el gráfico de la factura.
	History []DailyUse `json:"history,omitempty"`
	Notes   string     `json:"notes,omitempty"`

	CreatedAt int64 `json:"created_at,omitempty"` // epoch ms
	UpdatedAt int64 `json:"updated_at,omitempty"`
}

// FixedCharge: cargo fijo = (Σ días × precio mensual) / Divisor.
type FixedCharge struct {
	Amount  float64      `json:"amount"`
	Divisor float64      `json:"divisor"` // días de un mes para el prorrateo (Edenor: 30,5)
	Tramos  []FixedTramo `json:"tramos"`
}

type FixedTramo struct {
	Days       int     `json:"days"`
	PriceMonth float64 `json:"price_month"`
}

type VariableTramo struct {
	Subsidized bool    `json:"subsidized"`
	KWh        float64 `json:"kwh"`
	PriceKWh   float64 `json:"price_kwh"`
	Days       int     `json:"days"`
}

type Item struct {
	Code   string  `json:"code,omitempty"` // número de concepto de la factura
	Name   string  `json:"name"`
	Amount float64 `json:"amount"`
}

type Tax struct {
	Name   string  `json:"name"`
	Pct    float64 `json:"pct"` // porcentaje sobre los conceptos eléctricos (21 = 21 %)
	Amount float64 `json:"amount"`
}

type Due struct {
	Date   string  `json:"date"`
	Amount float64 `json:"amount"`
}

type DailyUse struct {
	Month    string  `json:"month"` // AAAA-MM
	KWhDay   float64 `json:"kwh_day"`
	PrevYear bool    `json:"prev_year,omitempty"` // barra "mismo período del año anterior"
}

const dateLayout = "2006-01-02"

func parseDate(s string) (time.Time, error) { return time.ParseInLocation(dateLayout, s, time.Local) }

// Check valida lo mínimo para guardar una factura (lo demás son advertencias) y completa
// los días si faltan.
func (b *Bill) Check() error {
	from, err := parseDate(b.From)
	if err != nil {
		return errors.New("falta la fecha desde (AAAA-MM-DD)")
	}
	to, err := parseDate(b.To)
	if err != nil {
		return errors.New("falta la fecha hasta (AAAA-MM-DD)")
	}
	if !to.After(from) {
		return errors.New("la fecha hasta tiene que ser posterior a la fecha desde")
	}
	if b.Days <= 0 {
		b.Days = daysBetween(from, to)
	}
	if b.KWh < 0 {
		return errors.New("los kWh no pueden ser negativos")
	}
	for _, v := range b.Variable {
		if v.KWh < 0 || v.PriceKWh < 0 || v.Days < 0 {
			return errors.New("los tramos del cargo variable no pueden tener valores negativos")
		}
	}
	return nil
}

func daysBetween(from, to time.Time) int {
	return int(math.Round(to.Sub(from).Hours() / 24))
}

// near compara montos con la tolerancia del redondeo de la factura.
func near(a, b float64) bool {
	return math.Abs(a-b) <= math.Max(0.05, 0.0005*math.Max(math.Abs(a), math.Abs(b)))
}

func round2(x float64) float64 { return math.Round(x*100) / 100 }
func round4(x float64) float64 { return math.Round(x*10000) / 10000 }

// Sumas útiles de una factura.

func (b *Bill) fixedFromTramos() float64 {
	s := 0.0
	for _, t := range b.Fixed.Tramos {
		s += float64(t.Days) * t.PriceMonth
	}
	if b.Fixed.Divisor <= 0 {
		return s
	}
	return s / b.Fixed.Divisor
}

func (b *Bill) variableFromTramos(subsidized bool) (amount, kwh float64) {
	for _, t := range b.Variable {
		if t.Subsidized == subsidized {
			amount += t.KWh * t.PriceKWh
			kwh += t.KWh
		}
	}
	return
}

func sumItems(it []Item) float64 {
	s := 0.0
	for _, i := range it {
		s += i.Amount
	}
	return s
}

func (b *Bill) taxPct() float64 {
	s := 0.0
	for _, t := range b.Taxes {
		s += t.Pct
	}
	return s
}

// Validate revisa la coherencia de la factura: cada concepto contra sus tramos y los
// conceptos contra el total. Devuelve advertencias (no impiden guardar).
func (b *Bill) Validate() []string {
	var w []string
	add := func(f string, a ...any) { w = append(w, fmt.Sprintf(f, a...)) }
	if from, err := parseDate(b.From); err == nil {
		if to, err := parseDate(b.To); err == nil && b.Days > 0 && daysBetween(from, to) != b.Days {
			add("el período %s a %s tiene %d días y la factura dice %d", b.From, b.To, daysBetween(from, to), b.Days)
		}
	}
	if len(b.Fixed.Tramos) > 0 {
		if s := b.fixedFromTramos(); !near(s, b.Fixed.Amount) {
			add("los tramos del cargo fijo suman %.2f y el cargo fijo es %.2f", s, b.Fixed.Amount)
		}
		d := 0
		for _, t := range b.Fixed.Tramos {
			d += t.Days
		}
		if b.Days > 0 && d != b.Days {
			add("los tramos del cargo fijo cubren %d días y el período tiene %d", d, b.Days)
		}
	}
	subA, subK := b.variableFromTramos(true)
	unsA, unsK := b.variableFromTramos(false)
	if !near(subA, b.VariableSubsidized) {
		add("los tramos con subsidio suman %.2f y el cargo variable con subsidio es %.2f", subA, b.VariableSubsidized)
	}
	if !near(unsA, b.VariableUnsubsidized) {
		add("los tramos sin subsidio suman %.2f y el cargo variable sin subsidio es %.2f", unsA, b.VariableUnsubsidized)
	}
	if len(b.Variable) > 0 && math.Abs(subK+unsK-b.KWh) > 0.05 {
		add("los tramos del cargo variable suman %.2f kWh y el consumo es %.2f kWh", subK+unsK, b.KWh)
	}
	if b.MeterCurr > 0 && b.MeterPrev > 0 && b.KWh > 0 && math.Abs(b.MeterCurr-b.MeterPrev-b.KWh) > 0.5 {
		add("las lecturas del medidor dan %.0f kWh y el consumo es %.0f kWh (puede haber factor multiplicador)", b.MeterCurr-b.MeterPrev, b.KWh)
	}
	elec := b.Fixed.Amount + b.VariableSubsidized + b.VariableUnsubsidized + sumItems(b.Bonuses) + b.OtherConcepts
	if !near(elec, b.Electric) {
		add("cargo fijo, variable y bonificaciones suman %.2f y los conceptos eléctricos son %.2f", elec, b.Electric)
	}
	taxes := 0.0
	for _, t := range b.Taxes {
		taxes += t.Amount
		if t.Pct > 0 && !near(t.Pct/100*b.Electric, t.Amount) {
			add("%s: %.4f %% de %.2f da %.2f y la factura dice %.2f", t.Name, t.Pct, b.Electric, t.Pct/100*b.Electric, t.Amount)
		}
	}
	if !near(taxes, b.TaxesTotal) {
		add("los impuestos suman %.2f y el total de impuestos es %.2f", taxes, b.TaxesTotal)
	}
	if s := sumItems(b.Adjustments); !near(s, b.AdjustmentsTotal) {
		add("los ajustes suman %.2f y el total de ajustes es %.2f", s, b.AdjustmentsTotal)
	}
	sub := b.Electric + b.TaxesTotal + b.AdjustmentsTotal + b.PreviousBalance
	if b.Subtotal != 0 && !near(sub, b.Subtotal) {
		add("conceptos, impuestos, ajustes y saldo suman %.2f y el subtotal es %.2f", sub, b.Subtotal)
	}
	if b.Subtotal == 0 {
		sub = b.Electric + b.TaxesTotal + b.AdjustmentsTotal + b.PreviousBalance
	} else {
		sub = b.Subtotal
	}
	if t := sub + b.PublicLighting; !near(t, b.Total) {
		add("subtotal más alumbrado da %.2f y el total es %.2f", t, b.Total)
	}
	if len(b.DueDates) > 0 && !near(b.DueDates[0].Amount, b.Total) {
		add("el primer vencimiento es de %.2f y el total es %.2f", b.DueDates[0].Amount, b.Total)
	}
	return w
}
