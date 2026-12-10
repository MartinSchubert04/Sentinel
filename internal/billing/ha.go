package billing

import "github.com/MartinSchubert04/sentinel/internal/core"

// haSensors es core.Hooks.HAExtra: los sensores de la tarifa que se suman al package de Home
// Assistant que arma hosts. Sin facturas, los dos recursos dan 404 y los sensores quedan sin
// valor (`default(none)`), no en 0.
//
// El precio va con unidad <moneda>/kWh y sin device_class (HA no tiene una para precios; con
// esa unidad sirve para el panel de Energía). La factura proyectada es monetary, que en HA
// solo admite state_class total.
func (m *Module) haSensors() []core.HARest {
	cur := m.config().Currency
	if cur == "" {
		cur = "ARS"
	}
	return []core.HARest{
		{Path: "/api/billing/tariff", ScanInterval: 900, Sensors: []core.HASensor{
			{Name: "Sentinel precio del kWh", UniqueID: "sentinel_billing_kwh_price",
				Value: "{{ (value_json.marginal | default({}, true)).final | default(none) }}",
				Unit:  cur + "/kWh", StateClass: "measurement", Icon: "mdi:cash"},
			{Name: "Sentinel impuestos de la factura", UniqueID: "sentinel_billing_tax_pct",
				Value: "{{ value_json.tax_pct | default(none) }}",
				Unit:  "%", StateClass: "measurement", Icon: "mdi:percent"},
		}},
		{Path: "/api/billing/forecast", ScanInterval: 900, Sensors: []core.HASensor{
			{Name: "Sentinel factura proyectada", UniqueID: "sentinel_billing_forecast_total",
				Value: "{{ (value_json.lines | default({}, true)).total | default(none) }}",
				Unit:  cur, DeviceClass: "monetary", StateClass: "total"},
		}},
	}
}
