package billing

import (
	"fmt"
	"math"
	"time"
)

// config son los settings billing.* ya leídos.
type config struct {
	Provider    string
	Currency    string
	Lighting    bool    // sumar el alumbrado a la proyección
	BaseMode    string  // "last" o "avg"
	BaseBills   int     // cuántas facturas promediar con "avg"
	BonusMode   string  // "ratio", "amount" o "none"
	CapMonth    float64 // tope de subsidio a mano (kWh por mes de 30 días); 0 = deducir
	UseMeasured bool    // ajustar con lo que miden los enchufes
}

func defaultConfig() config {
	return config{Provider: "edenor", Currency: "ARS", Lighting: true, BaseMode: "last", BaseBills: 3, BonusMode: "ratio", UseMeasured: true}
}

// EnergyFunc es core.Hooks.EnergyKWh: kWh medidos por equipo entre from y to.
type EnergyFunc func(from, to time.Time) map[string]float64

// Forecast es la respuesta de GET /api/billing/forecast.
type Forecast struct {
	Currency    string  `json:"currency"`
	BasedOnBill int64   `json:"based_on_bill"` // factura de la que salen precios y consumo base
	From        string  `json:"from"`          // período en curso estimado
	To          string  `json:"to"`
	Days        int     `json:"days"`
	Today       string  `json:"today"`
	ElapsedDays float64 `json:"elapsed_days"`

	KWhDay    KWhDay  `json:"kwh_day"`
	KWhToDate float64 `json:"kwh_to_date"`   // kWh de la casa estimados en lo que va del período
	KWhPeriod float64 `json:"kwh_projected"` // kWh estimados para el período completo

	Subsidy SubsidyStatus `json:"subsidy"`
	Lines   ForecastLines `json:"lines"`
	// ExtraKWh: cuánto cuesta (con impuestos) cada kWh de más: dentro del tope, pasado el
	// tope y el que vale ahora según la proyección.
	ExtraKWh ExtraKWh `json:"extra_kwh"`
	Marginal Marginal `json:"marginal"`
	Notes    []string `json:"notes"`
}

type KWhDay struct {
	Base         float64  `json:"base"`                    // de la factura (o promedio de facturas)
	BaseSource   string   `json:"base_source"`             // "last" o "avg:N"
	MeasuredNow  *float64 `json:"measured_now,omitempty"`  // enchufes, kWh/día en el período en curso
	MeasuredPrev *float64 `json:"measured_prev,omitempty"` // enchufes, kWh/día en el período facturado
	Estimate     float64  `json:"estimate"`                // base + (medido ahora - medido antes)
}

type SubsidyStatus struct {
	Cap      Cap      `json:"cap"`
	CapKWh   *float64 `json:"cap_kwh"`            // tope del período en curso (null si no se sabe)
	KWhLeft  *float64 `json:"kwh_left"`           // kWh que faltan para pasar el tope, a hoy
	Passed   bool     `json:"passed"`             // ya se pasó el tope
	WillPass bool     `json:"will_pass"`          // la proyección lo pasa
	CapDate  string   `json:"cap_date,omitempty"` // día estimado en que se pasa
}

type ForecastLine struct {
	KWh    float64 `json:"kwh"`
	Price  float64 `json:"price"`
	Amount float64 `json:"amount"`
}

type ForecastLines struct {
	Fixed                float64      `json:"fixed"`
	VariableSubsidized   ForecastLine `json:"variable_subsidized"`
	VariableUnsubsidized ForecastLine `json:"variable_unsubsidized"`
	Bonuses              float64      `json:"bonuses"`
	Electric             float64      `json:"electric_total"`
	Taxes                []Tax        `json:"taxes"`
	TaxesTotal           float64      `json:"taxes_total"`
	PublicLighting       float64      `json:"public_lighting"`
	Total                float64      `json:"total"`
}

type ExtraKWh struct {
	BelowCap float64 `json:"below_cap"`
	AboveCap float64 `json:"above_cap"`
	Now      float64 `json:"now"`
}

func sumMap(m map[string]float64) float64 {
	s := 0.0
	for _, v := range m {
		s += v
	}
	return s
}

// forecast estima la próxima factura. bills va de la más nueva a la más vieja (al menos una).
func forecast(bills []Bill, cfg config, now time.Time, energy EnergyFunc) (Forecast, error) {
	last := &bills[0]
	lastFrom, err1 := parseDate(last.From)
	lastTo, err2 := parseDate(last.To)
	if err1 != nil || err2 != nil || last.Days <= 0 {
		return Forecast{}, fmt.Errorf("la última factura no tiene un período válido")
	}
	fc := Forecast{Currency: cfg.Currency, BasedOnBill: last.ID, Days: last.Days, Today: now.Format(dateLayout), Notes: []string{}}
	// Período en curso: desde el día siguiente al "hasta" de la última factura, con su misma
	// duración. Si ya pasó entero (falta cargar facturas), se corre hasta el que incluye hoy.
	from := lastTo.AddDate(0, 0, 1)
	end := from.AddDate(0, 0, fc.Days)
	for !now.Before(end) {
		fc.Notes = append(fc.Notes, fmt.Sprintf("falta cargar la factura del período %s a %s", from.Format(dateLayout), end.Format(dateLayout)))
		from = end.AddDate(0, 0, 1)
		end = from.AddDate(0, 0, fc.Days)
	}
	fc.From, fc.To = from.Format(dateLayout), end.Format(dateLayout)
	elapsed := now.Sub(from).Hours() / 24
	elapsed = math.Max(0, math.Min(elapsed, float64(fc.Days)))
	fc.ElapsedDays = round2(elapsed)

	// Consumo diario base: la última factura o el promedio de las últimas N.
	fc.KWhDay.BaseSource = "last"
	base := last.KWh / float64(last.Days)
	if cfg.BaseMode == "avg" && len(bills) > 1 {
		n := min(max(cfg.BaseBills, 1), len(bills))
		var k, d float64
		for _, b := range bills[:n] {
			k += b.KWh
			d += float64(b.Days)
		}
		if d > 0 {
			base = k / d
		}
		fc.KWhDay.BaseSource = fmt.Sprintf("avg:%d", n)
	}
	est := base
	// Ajuste con los enchufes: lo que miden de más (o de menos) por día en el período en curso
	// contra lo que midieron durante el último período facturado se suma al consumo base.
	switch {
	case !cfg.UseMeasured:
	case energy == nil:
		fc.Notes = append(fc.Notes, "no hay datos de los enchufes: se estima solo con la factura")
	case elapsed < 0.25:
		fc.Notes = append(fc.Notes, "el período recién empieza: todavía no se ajusta con los enchufes")
	default:
		nowK := sumMap(energy(from, now))
		prevK := sumMap(energy(lastFrom, lastTo))
		if prevK <= 0 {
			fc.Notes = append(fc.Notes, "los enchufes no midieron nada durante el período facturado: se estima solo con la factura")
			break
		}
		nowD, prevD := round4(nowK/elapsed), round4(prevK/float64(last.Days))
		fc.KWhDay.MeasuredNow, fc.KWhDay.MeasuredPrev = &nowD, &prevD
		est = math.Max(base+nowD-prevD, nowD)
	}
	fc.KWhDay.Base, fc.KWhDay.Estimate = round4(base), round4(math.Max(est, 0))
	toDate := fc.KWhDay.Estimate * elapsed
	projected := fc.KWhDay.Estimate * float64(fc.Days)
	fc.KWhToDate, fc.KWhPeriod = round2(toDate), round2(projected)

	// Tope de subsidio y reparto de los kWh.
	p := pricesOf(last)
	c := capOf(bills, cfg.CapMonth)
	fc.Subsidy.Cap = c
	subK, unsK := projected, 0.0
	switch {
	case c.Source == "no_subsidy" || p.SubsidizedKWh == 0 && p.UnsubsidizedKWh > 0:
		subK, unsK = 0, projected
	case c.Known:
		capKWh := round2(c.KWhDay * float64(fc.Days))
		fc.Subsidy.CapKWh = &capKWh
		left := round2(math.Max(capKWh-toDate, 0))
		fc.Subsidy.KWhLeft = &left
		fc.Subsidy.Passed = toDate > capKWh
		fc.Subsidy.WillPass = projected > capKWh
		if fc.Subsidy.WillPass && fc.KWhDay.Estimate > 0 {
			fc.Subsidy.CapDate = from.Add(time.Duration(capKWh / fc.KWhDay.Estimate * 24 * float64(time.Hour))).Format(dateLayout)
		}
		subK, unsK = math.Min(projected, capKWh), math.Max(projected-capKWh, 0)
	default:
		fc.Notes = append(fc.Notes, "no se sabe el tope de subsidio (ninguna factura lo pasó): se proyecta todo con subsidio")
	}

	// Desglose con los precios vigentes al final del último período.
	l := &fc.Lines
	l.Fixed = round2(p.FixedMonth * float64(fc.Days) / p.FixedDivisor)
	l.VariableSubsidized = ForecastLine{KWh: round2(subK), Price: p.Subsidized.Last, Amount: round2(subK * p.Subsidized.Last)}
	unsPrice := p.Unsubsidized.Last
	if unsPrice == 0 {
		unsPrice = p.Unsubsidized.Avg
	}
	l.VariableUnsubsidized = ForecastLine{KWh: round2(unsK), Price: unsPrice, Amount: round2(unsK * unsPrice)}
	charges := l.Fixed + l.VariableSubsidized.Amount + l.VariableUnsubsidized.Amount
	switch cfg.BonusMode {
	case "amount":
		l.Bonuses = round2(sumItems(last.Bonuses) * float64(fc.Days) / float64(last.Days))
	case "none":
	default:
		l.Bonuses = round2(charges * p.BonusRatio)
	}
	l.Electric = round2(charges + l.Bonuses)
	l.Taxes = []Tax{}
	for _, t := range last.Taxes {
		a := round2(l.Electric * t.Pct / 100)
		l.Taxes = append(l.Taxes, Tax{Name: t.Name, Pct: t.Pct, Amount: a})
		l.TaxesTotal += a
	}
	l.TaxesTotal = round2(l.TaxesTotal)
	if cfg.Lighting {
		l.PublicLighting = last.PublicLighting
	}
	l.Total = round2(l.Electric + l.TaxesTotal + l.PublicLighting)
	fc.Notes = append(fc.Notes, "no incluye ajustes, correcciones ni saldo anterior: son de cada factura")

	// Lo que cuesta cada kWh de más.
	k := 1 + p.TaxPct/100
	fc.ExtraKWh = ExtraKWh{BelowCap: round4(p.Subsidized.Last * k), AboveCap: round4(unsPrice * k)}
	fc.Marginal = marginalOf(p, c, fc.Days, projected)
	fc.ExtraKWh.Now = fc.Marginal.Final
	return fc, nil
}
