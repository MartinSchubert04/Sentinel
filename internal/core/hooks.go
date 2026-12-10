package core

import (
	"context"
	"time"
)

// Hooks conecta módulos sin que se importen entre sí: el que provee el dato lo registra al
// crearse y el que lo usa lo llama si no es nil. Se setean una sola vez, antes de Start.
var Hooks struct {
	// PriceKWh (billing): precio final de un kWh más consumido en t, con impuestos, en la
	// moneda de la factura. ok=false si todavía no hay ninguna factura cargada.
	PriceKWh func(t time.Time) (price float64, ok bool)
	// EnergyKWh (power): kWh medidos por equipo entre from y to.
	EnergyKWh func(from, to time.Time) map[string]float64
	// HostPower (power): potencia promedio de los enchufes asociados al equipo host (host_id),
	// por bucket de step segundos desde since. La clave es el inicio del bucket (ts/step*step).
	// Con step menor a una hora sale de los minutos; si no, de las horas. Sin enchufes, nil.
	HostPower func(ctx context.Context, host string, since, step int64) (map[int64]PowerAvg, error)
	// HomeNotify (home): llama al servicio notify.<service> de Home Assistant con un título,
	// un mensaje y un link (las apps del celular lo abren al tocar la notificación). Error si
	// no hay conexión con HA o si HA rechaza el servicio.
	HomeNotify func(ctx context.Context, service, title, message, link string) error
	// HomeNotifyServices (home): los servicios notify.* que ofrece HA (sin "notify.").
	HomeNotifyServices func(ctx context.Context) ([]string, error)
	// TailnetHost (server): el nombre completo de Tailscale de este equipo
	// (equipo.example.ts.net); "" si Tailscale no está o todavía no respondió.
	TailnetHost func() string
	// HAExtra (billing): bloques `rest:` que se suman al package de Home Assistant de un
	// equipo (la tarifa). Las rutas son relativas a la dirección de Sentinel.
	HAExtra func() []HARest
}

// PowerAvg es la potencia promedio de un período: la del enchufe y, si el equipo la informó,
// la de CPU y GPU (nil = sin dato).
type PowerAvg struct {
	W          float64
	CPUW, GPUW *float64
}
