package core

import "time"

// Hooks conecta módulos sin que se importen entre sí: el que provee el dato lo registra al
// crearse y el que lo usa lo llama si no es nil. Se setean una sola vez, antes de Start.
var Hooks struct {
	// PriceKWh (billing): precio final de un kWh más consumido en t, con impuestos, en la
	// moneda de la factura. ok=false si todavía no hay ninguna factura cargada.
	PriceKWh func(t time.Time) (price float64, ok bool)
	// EnergyKWh (power): kWh medidos por equipo entre from y to.
	EnergyKWh func(from, to time.Time) map[string]float64
}
