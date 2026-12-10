package core

// Sensores REST de Home Assistant que arma Sentinel (GET /api/hosts/{id}/ha-package.yaml).
// El package lo genera el módulo hosts; otros módulos suman sus propios bloques con
// Hooks.HAExtra sin conocerlo (billing: la tarifa).

// HARest es un bloque de `rest:`: un pedido a Sentinel cada ScanInterval segundos y los
// sensores que salen de la respuesta.
type HARest struct {
	Path         string // ruta en Sentinel, por ejemplo /api/billing/tariff
	ScanInterval int    // segundos
	Sensors      []HASensor
}

// HASensor es un sensor de un bloque `rest:`. Value es la plantilla de Jinja (value_template)
// y tiene que terminar en `| default(none)` para que un dato que falta quede sin valor y no en 0.
type HASensor struct {
	Name        string // de acá sale el entity_id: sensor.<slug del nombre>
	UniqueID    string // estable: sentinel_<módulo o equipo>_<dato>
	Value       string
	Unit        string
	DeviceClass string
	StateClass  string
	Icon        string
}
