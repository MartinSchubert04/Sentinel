// Package billing maneja las facturas de luz: lee el PDF de la distribuidora (Edenor por
// ahora), guarda los datos de cada factura sin nada personal, deduce los precios (kWh con y
// sin subsidio, cargo fijo, impuestos, alumbrado, tope de subsidio), calcula el precio
// marginal del kWh y proyecta la próxima factura.
//
// Registra core.Hooks.PriceKWh (precio final de un kWh más en un momento dado) y usa
// core.Hooks.EnergyKWh, si está, para ajustar la proyección con lo que miden los enchufes.
// También registra core.Hooks.HAExtra: los sensores de la tarifa del package de Home Assistant.
//
// Topics: billing.changed (alta, edición o baja de una factura) y billing.subsidy (el tope
// del subsidio en el período en curso, cada 10 minutos y al cambiar una factura).
package billing

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

const name = "billing"

// Module es el módulo de facturas.
type Module struct {
	env   core.Env
	store store

	mu    sync.RWMutex
	bills []Bill // de la más nueva a la más vieja
	// overCap: si el período en curso, según lo último calculado (con los enchufes), pasa el
	// tope de subsidio. nil = todavía no se calculó.
	overCap *bool

	now    func() time.Time
	energy func() EnergyFunc // core.Hooks.EnergyKWh (se lee en cada uso: power lo puede registrar después)
}

// New crea el módulo, la tabla y registra core.Hooks.PriceKWh.
func New(env core.Env) core.Module {
	m := &Module{env: env, store: store{env.DB}, now: time.Now}
	m.energy = func() EnergyFunc {
		if core.Hooks.EnergyKWh == nil {
			return nil
		}
		return core.Hooks.EnergyKWh
	}
	if env.DB != nil {
		if err := m.store.migrate(); err != nil {
			m.log("error", "no se pudo crear la tabla de facturas", "err", err)
		}
		if err := m.reload(); err != nil {
			m.log("error", "no se pudieron leer las facturas", "err", err)
		}
		if env.Prune != nil {
			env.Prune.Register(name, 0.01, m.store.size, m.store.prune)
		}
	}
	core.Hooks.PriceKWh = m.PriceKWh
	core.Hooks.HAExtra = m.haSensors
	if env.Settings != nil && env.Settings.OnChange != nil {
		env.Settings.OnChange(name+".", func(string) { m.refreshMarginal() })
	}
	return m
}

func (m *Module) Name() string { return name }

func (m *Module) log(level, msg string, kv ...any) {
	if m.env.Log != nil {
		m.env.Log.Log(level, name, msg, kv...)
	}
}

// Start recalcula cada 10 minutos si el período en curso pasa el tope de subsidio (con lo
// que miden los enchufes), para que PriceKWh no tenga que calcularlo en cada llamada.
func (m *Module) Start(ctx context.Context) error {
	m.refreshMarginal()
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			m.refreshMarginal()
		}
	}
}

func (m *Module) reload() error {
	bills, err := m.store.list()
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.bills = bills
	m.mu.Unlock()
	return nil
}

func (m *Module) snapshot() []Bill {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.bills
}

func (m *Module) refreshMarginal() {
	bills := m.snapshot()
	if len(bills) == 0 {
		return
	}
	fc, err := forecast(bills, m.config(), m.now(), m.energy())
	if err != nil {
		return
	}
	over := fc.Marginal.Kind == "unsubsidized"
	m.mu.Lock()
	m.overCap = &over
	m.mu.Unlock()
	if m.env.Bus != nil {
		m.env.Bus.Publish("billing.subsidy", SubsidyEvent{From: fc.From, To: fc.To, KWhToDate: fc.KWhToDate,
			KWhProjected: fc.KWhPeriod, Subsidy: fc.Subsidy})
	}
}

// SubsidyEvent es el topic billing.subsidy: el tope del subsidio en el período en curso según
// la proyección. Sale de la misma cuenta que se hace cada 10 minutos para el precio marginal.
type SubsidyEvent struct {
	From         string        `json:"from"`
	To           string        `json:"to"`
	KWhToDate    float64       `json:"kwh_to_date"`
	KWhProjected float64       `json:"kwh_projected"`
	Subsidy      SubsidyStatus `json:"subsidy"`
}

// PriceKWh es core.Hooks.PriceKWh: precio final (con impuestos) de un kWh más consumido en t.
// Dentro de un período facturado usa esa factura (el precio de ese día, con o sin subsidio
// según si la factura pasó el tope); después de la última factura, los precios de la
// última y lo último calculado sobre si el período en curso pasa el tope.
func (m *Module) PriceKWh(t time.Time) (float64, bool) {
	m.mu.RLock()
	bills, over := m.bills, m.overCap
	m.mu.RUnlock()
	b, inPeriod := billAt(bills, t)
	if b == nil {
		return 0, false
	}
	if inPeriod {
		return historicalPrice(b, t), true
	}
	p := pricesOf(b)
	c := capOf(bills, m.config().CapMonth)
	projected := p.KWhDay * float64(b.Days) // sin cálculo previo: como la última factura
	if over != nil {
		projected = 0
		if *over {
			projected = math.Inf(1)
		}
	}
	return marginalOf(p, c, b.Days, projected).Final, true
}

// ---------- settings ----------

func ptr(f float64) *float64 { return &f }

func (m *Module) Settings() []core.Section {
	return []core.Section{{
		ID:    name,
		Title: "Factura de luz",
		Help:  "Cómo se leen las facturas y cómo se calcula la próxima. Los precios salen siempre de la última factura cargada.",
		Fields: []core.Field{
			{Key: "billing.provider", Label: "Distribuidora", Type: "select", Default: "edenor",
				Options: []core.Option{{Value: "edenor", Label: "Edenor"}},
				Help:    "Qué distribuidora te factura. Define cómo se lee el PDF al subir una factura. Si cambiás, las facturas ya cargadas no se tocan; solo cambia cómo se leen las próximas."},
			{Key: "billing.currency", Label: "Moneda", Type: "text", Default: "ARS",
				Help: "Moneda de los montos de la factura. Es solo la etiqueta que se muestra junto a los precios y la proyección; cambiarla no convierte nada."},
			{Key: "billing.forecast_lighting", Label: "Sumar alumbrado a la proyección", Type: "bool", Default: true,
				Help: "Si está prendido, la próxima factura estimada incluye la tasa municipal de alumbrado público con el mismo monto de la última factura. Apagalo si tu municipio no la cobra o si la pagás aparte."},
			{Key: "billing.base_mode", Label: "Consumo base", Type: "select", Default: "last",
				Options: []core.Option{{Value: "last", Label: "Última factura"}, {Value: "avg", Label: "Promedio de varias facturas"}},
				Help:    "De dónde sale el consumo diario de la casa para la proyección: los kWh por día de la última factura, o el promedio de las últimas facturas (ver el campo de abajo). El promedio suaviza meses raros pero tarda en reflejar un cambio de hábito."},
			{Key: "billing.base_bills", Label: "Facturas a promediar", Type: "number", Default: 3, Min: ptr(1), Max: ptr(12),
				Help: "Cuántas facturas, de la más nueva para atrás, se promedian cuando el consumo base es \"Promedio\". Con \"Última factura\" no se usa."},
			{Key: "billing.bonus_mode", Label: "Bonificaciones en la proyección", Type: "select", Default: "ratio",
				Options: []core.Option{{Value: "ratio", Label: "Proporcional al consumo"}, {Value: "amount", Label: "Mismo monto por día"}, {Value: "none", Label: "No sumarlas"}},
				Help:    "Cómo se estiman las bonificaciones de los conceptos eléctricos (por ejemplo tarifa social provincial). Proporcional: el mismo % sobre cargo fijo más variable que en la última factura. Mismo monto: lo de la última factura, prorrateado por días. No sumarlas: la proyección sale sin descuento."},
			{Key: "billing.subsidy_cap_kwh_month", Label: "Tope de subsidio", Type: "number", Default: 0, Unit: "kWh/mes", Min: ptr(0),
				Help: "Cuántos kWh por mes (de 30 días) se cobran con subsidio. En 0 se deduce de la última factura que lo pasó (los kWh con subsidio de esa factura). Cargalo a mano si ninguna factura lo pasó todavía o si cambió la norma; decide desde cuándo el kWh se cobra sin subsidio."},
			{Key: "billing.use_measured", Label: "Ajustar con los enchufes", Type: "bool", Default: true,
				Help: "Si está prendido, la proyección suma al consumo base la diferencia por día entre lo que miden los enchufes en el período en curso y lo que midieron durante el último período facturado. Apagalo si los enchufes estuvieron desconectados o se movieron de equipo y el ajuste no tiene sentido."},
		},
	}}
}

// config lee los settings (con sus valores por defecto si no están o están mal).
func (m *Module) config() config {
	c := defaultConfig()
	s := m.env.Settings
	if s == nil || s.Get == nil {
		return c
	}
	get := func(key string, v any) {
		if raw, ok := s.Get(key); ok {
			_ = json.Unmarshal(raw, v)
		}
	}
	get("billing.provider", &c.Provider)
	get("billing.currency", &c.Currency)
	get("billing.forecast_lighting", &c.Lighting)
	get("billing.base_mode", &c.BaseMode)
	var n float64
	if raw, ok := s.Get("billing.base_bills"); ok && json.Unmarshal(raw, &n) == nil && n >= 1 {
		c.BaseBills = int(n)
	}
	get("billing.bonus_mode", &c.BonusMode)
	get("billing.subsidy_cap_kwh_month", &c.CapMonth)
	get("billing.use_measured", &c.UseMeasured)
	if c.CapMonth < 0 {
		c.CapMonth = 0
	}
	return c
}
