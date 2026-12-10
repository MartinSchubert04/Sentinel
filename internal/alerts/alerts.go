// Package alerts es la sección Alertas: un motor de reglas que mira lo que publican los demás
// módulos en el Bus, dispara alertas, las anota en Logs y avisa por los canales configurados
// (Home Assistant notify.*, ntfy, webhook, WhatsApp por WAHA y Telegram).
//
// De dónde salen los datos. Escuchar un topic cuenta como "alguien mira" y puede hacer que otro
// módulo trabaje caro, así que solo se escuchan topics que ya se publican siempre o resúmenes
// chicos pensados para esto:
//   - hosts.live.<id> (cada push de cada equipo) y hosts.removed: conexión, CPU, RAM, disco y
//     temperatura. Nunca hosts.detail.<id>, que hace medir caro al agente.
//   - power.live (cada intervalo de los enchufes): enchufes sin respuesta y consumo de la casa.
//   - apps.states (cuando cambia el estado de alguna app, ocultas incluidas). No apps.list,
//     que filtra según Settings, ni apps.stats, que hace medir CPU y RAM.
//   - home.health (cada 30 s, solo si cambió): conexión con HA, entidades no disponibles,
//     batería baja e integraciones caídas. No home.states, que manda cada cambio de estado.
//   - billing.subsidy (cada 10 minutos): la proyección del tope del subsidio.
//   - security.findings (al terminar cada escaneo de Seguridad o al aceptar un hallazgo): los
//     hallazgos open, para "Hallazgo de seguridad critical nuevo".
//   - logs.tail.<filtro>. de cada regla de logs: el módulo logs revisa en memoria las líneas
//     nuevas contra ese filtro, una vez por segundo; sin reglas de logs no se arma nada.
//
// Motor. Cada alerts.interval (y apenas llega un evento, como mucho una vez por segundo) cada
// regla prendida arma sus condiciones (una por equipo, app, entidad...). Una condición tiene
// que durar "para" antes de disparar; se resuelve recién cuando baja del umbral menos la
// histéresis de la regla y se mantiene así alerts.resolve_after. Hay una sola alerta abierta
// por clave (regla + recurso): no se repite mientras dure. Silenciar (por un tiempo o hasta que
// se resuelva) y reconocer cortan los avisos, no la alerta. Las alertas abiertas sobreviven a
// un reinicio (se leen de la base).
//
// Avisos. Se juntan durante alerts.group_wait: si disparan muchas juntas, sale un solo mensaje
// por canal. Cada canal tiene severidad mínima y horario silencioso (con o sin las críticas).
//
// Tablas: alerts_rules, alerts_history (con pruner y retención alerts.history_days),
// alerts_silences y alerts_kv. Rutas: /api/alerts/. Topic: alerts.active, siempre (es chico y
// la UI lo usa en la barra lateral y la statusline).
package alerts

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

const name = "alerts"

// Module es el módulo de alertas.
type Module struct {
	env core.Env
	err error
	now func() time.Time

	mu      sync.Mutex
	rules   []Rule
	w       world
	tracks  map[string]*track // clave -> seguimiento de la condición
	active  map[string]*Alert // clave -> alerta abierta
	silence map[string]silence
	started time.Time
	pubSig  string

	kick    chan struct{}
	rulesCh chan struct{} // cambiaron las reglas (para los watchers de logs)
	notify  *notifier

	// para los tests
	graceFor time.Duration
}

// New crea el módulo: tablas, reglas y alertas abiertas.
func New(env core.Env) core.Module {
	m := &Module{env: env, now: time.Now, tracks: map[string]*track{}, active: map[string]*Alert{},
		silence: map[string]silence{}, kick: make(chan struct{}, 1), rulesCh: make(chan struct{}, 1),
		graceFor: 5 * time.Minute}
	m.w = newWorld()
	m.notify = newNotifier(m)
	if env.DB != nil {
		if m.err = store.Migrate(env.DB, name, migrations); m.err == nil {
			m.err = m.load()
		}
		if m.err != nil {
			m.log("error", "no se pudo preparar la base", "err", m.err)
		}
	}
	if m.rules == nil {
		m.rules = defaultRules()
	}
	return m
}

func (m *Module) Name() string { return name }

func (m *Module) log(level, msg string, kv ...any) {
	if m.env.Log != nil {
		m.env.Log.Log(level, name, msg, kv...)
	}
}

func (m *Module) interval() time.Duration {
	return max(store.Duration(m.env.Settings, "alerts.interval", 15*time.Second), time.Second)
}

// resolveAfter acepta 0 (resolver enseguida), a diferencia de store.Duration.
func (m *Module) resolveAfter() time.Duration {
	return time.Duration(max(store.Float(m.env.Settings, "alerts.resolve_after", 60), 0) * float64(time.Second))
}

// topics que escucha el motor (ver el comentario del paquete).
var topics = []string{"hosts.live.", "hosts.removed", "power.live", "apps.states", "home.health", "billing.subsidy", "security.findings"}

// Start escucha el Bus, evalúa y avisa hasta que se cancela ctx.
func (m *Module) Start(ctx context.Context) error {
	if m.err != nil {
		return m.err
	}
	m.mu.Lock()
	m.started = m.now()
	m.mu.Unlock()
	if m.env.Prune != nil {
		m.env.Prune.Register(name, 0.01, func() int64 { return store.PrefixSize(ctx, m.env.DB, "alerts_") }, m.prune)
	}
	ch, unsub := m.env.Bus.Subscribe(topics...)
	defer unsub()
	go m.notify.run(ctx)
	go m.logWatchers(ctx)

	m.publish(true)
	tick := time.NewTimer(m.interval())
	defer tick.Stop()
	clean := time.NewTicker(time.Hour)
	defer clean.Stop()
	m.cleanup(ctx)
	var debounce <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return nil
		case e := <-ch:
			m.take(e)
			if debounce == nil {
				debounce = time.After(time.Second)
			}
		case <-m.kick:
			if debounce == nil {
				debounce = time.After(50 * time.Millisecond)
			}
		case <-debounce:
			debounce = nil
			m.evaluate()
		case <-tick.C:
			m.evaluate()
			tick.Reset(m.interval())
		case <-clean.C:
			m.cleanup(ctx)
		}
	}
}

// poke pide una evaluación pronto (cambió una regla, se silenció algo...).
func (m *Module) poke() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// take guarda en el mundo lo que dice un evento.
func (m *Module) take(e core.Event) {
	raw, err := json.Marshal(e.Data)
	if err != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.w.take(e.Topic, raw, m.now())
}

func ptr(f float64) *float64 { return &f }

// ---------- settings ----------

var severityOptions = []core.Option{
	{Value: "info", Label: "Todas (info, warn y critical)"},
	{Value: "warn", Label: "Warn y critical"},
	{Value: "crit", Label: "Solo critical"},
}

// channelFields son los campos que tiene todo canal: prendido, severidad mínima y horario
// silencioso.
func channelFields(id, label string, specific ...core.Field) []core.Field {
	p := "alerts." + id + "."
	out := []core.Field{{
		Key: p + "enabled", Label: "Avisar por " + label, Type: "bool", Default: false,
		Help: "Si está activo, las alertas que disparan (y las que se resuelven, según Settings → Alertas → " +
			"General) se mandan por este canal. Apagado no se manda nada, pero el botón Probar sigue andando.",
	}}
	out = append(out, specific...)
	return append(out,
		core.Field{
			Key: p + "min_severity", Label: "Min severity", Type: "select", Default: "warn", Options: severityOptions,
			Help: "Desde qué severity se avisa por este canal. La severity de cada regla se elige en la vista " +
				"Alertas → Reglas. Vale para el próximo aviso.",
		},
		core.Field{
			Key: p + "quiet_from", Label: "Quiet hours desde", Type: "number", Unit: "h", Default: 0, Min: ptr(0), Max: ptr(23),
			Help: "Hora (0 a 23, hora del server) en que empiezan las quiet hours de este canal: en ese " +
				"horario no se manda nada (las alertas igual quedan en la vista Alertas). Si es igual a " +
				"\"Quiet hours hasta\", no hay quiet hours. Por ejemplo, 0 y 8: de 0 a 8 h.",
		},
		core.Field{
			Key: p + "quiet_to", Label: "Quiet hours hasta", Type: "number", Unit: "h", Default: 0, Min: ptr(0), Max: ptr(23),
			Help: "Hora (0 a 23) en que terminan las quiet hours: a esa hora en punto ya se avisa. Lo que " +
				"disparó durante las quiet hours no se manda después.",
		},
		core.Field{
			Key: p + "quiet_crit", Label: "Critical avisa en quiet hours", Type: "bool", Default: true,
			Help: "Si está activo, las alertas critical se mandan también durante las quiet hours.",
		},
	)
}

func (m *Module) Settings() []core.Section {
	return []core.Section{
		{
			ID: "alerts", Title: "General",
			Help: "Cómo evalúa y avisa el motor de alertas. Las reglas y sus umbrales se editan en la vista Alertas.",
			Fields: []core.Field{
				{
					Key: "alerts.interval", Label: "Evaluar cada", Type: "duration", Unit: "s", Default: 15, Min: ptr(5), Max: ptr(300),
					Help: "Cada cuánto se revisan todas las reglas. Además se revisan apenas llega un dato nuevo " +
						"(como mucho una vez por segundo), así que esto importa sobre todo para el \"For\" de " +
						"cada regla y para darse cuenta de que algo dejó de mandar datos.",
				},
				{
					Key: "alerts.resolve_after", Label: "Resolver después de", Type: "duration", Unit: "s", Default: 60, Min: ptr(0), Max: ptr(3600),
					Help: "Cuánto tiempo tiene que estar bien (debajo del umbral menos el margen de la regla) una " +
						"alerta antes de marcarla resuelta. Evita que una alerta se abra y se cierre muchas veces " +
						"cuando el valor anda cerca del umbral. Vale para la próxima evaluación.",
				},
				{
					Key: "alerts.group_wait", Label: "Juntar avisos durante", Type: "duration", Unit: "s", Default: 20, Min: ptr(0), Max: ptr(600),
					Help: "Después de una alerta nueva se espera este tiempo antes de avisar, para mandar un solo " +
						"mensaje si disparan varias juntas. Con 0 se avisa enseguida, una por una.",
				},
				{
					Key: "alerts.notify_resolved", Label: "Avisar cuando se resuelven", Type: "bool", Default: true,
					Help: "Si está activo, cuando una alerta que se avisó se resuelve llega otro mensaje " +
						"(\"Resolved: …\") por los mismos canales.",
				},
				{
					Key: "alerts.base_url", Label: "Dirección de Sentinel", Type: "url",
					Help: "Con qué dirección arman los mensajes el link a la pantalla de Sentinel (por ejemplo " +
						"https://sentinel.example.ts.net). Vacío: https:// más el nombre de Tailscale del server, " +
						"que Sentinel lee solo; sin Tailscale, los mensajes van sin link.",
				},
				{
					Key: "alerts.history_days", Label: "Días de historial", Type: "number", Unit: "días", Default: 90, Min: ptr(7), Max: ptr(730),
					Help: "Cuántos días se guardan las alertas resueltas. Las más viejas se borran en la limpieza " +
						"de cada hora; si la base llega a su tope, se borran antes las más viejas.",
				},
			},
		},
		{
			ID: "alerts.ha", Title: "Home Assistant (notify)",
			Help: "Manda cada aviso a servicios notify.* de Home Assistant (la app del celular, por ejemplo), con el token de Settings → Hogar.",
			Fields: channelFields("ha", "Home Assistant", core.Field{
				Key: "alerts.ha.services", Label: "Servicios de notify", Type: "list",
				Help: "Nombres de los servicios de notify de Home Assistant, sin \"notify.\" (por ejemplo " +
					"mobile_app_telefono). Los que ofrece tu HA aparecen arriba, en Canales. Se usa la conexión " +
					"de Settings → Hogar: si HA está desconectado, el aviso falla. Alcanza con un usuario sin " +
					"administrador.",
			}),
		},
		{
			ID: "alerts.ntfy", Title: "ntfy",
			Help: "Manda cada aviso a un topic de ntfy (ntfy.sh o uno propio).",
			Fields: channelFields("ntfy", "ntfy",
				core.Field{
					Key: "alerts.ntfy.url", Label: "URL del topic", Type: "url",
					Help: "La dirección completa del topic, por ejemplo https://ntfy.sh/mi-topic-secreto. Ojo: en " +
						"ntfy.sh cualquiera que sepa el nombre del topic lee los mensajes; usá un nombre difícil o un " +
						"server propio con token.",
				},
				core.Field{
					Key: "alerts.ntfy.token", Label: "Token", Type: "secret",
					Help: "Token de acceso de ntfy (tk_…), si el topic lo pide. Va como Authorization: Bearer. Vacío: sin token.",
				},
			),
		},
		{
			ID: "alerts.webhook", Title: "Webhook",
			Help: "Manda cada aviso como POST con JSON a una URL: {title, text, link, severity, test, alerts: [...]}.",
			Fields: channelFields("webhook", "webhook",
				core.Field{
					Key: "alerts.webhook.url", Label: "URL", Type: "url",
					Help: "A dónde se hace el POST. Tiene que contestar 2xx; si no, el aviso cuenta como fallido " +
						"(se ve en Canales).",
				},
				core.Field{
					Key: "alerts.webhook.token", Label: "Token", Type: "secret",
					Help: "Si está, va en el header Authorization: Bearer <token>, para que el que recibe pueda " +
						"comprobar que el aviso viene de Sentinel.",
				},
			),
		},
		{
			ID: "alerts.waha", Title: "WhatsApp (WAHA)",
			Help: "Manda cada aviso por WhatsApp con WAHA (WhatsApp HTTP API), con POST /api/sendText.",
			Fields: channelFields("waha", "WhatsApp",
				core.Field{
					Key: "alerts.waha.url", Label: "URL de WAHA", Type: "url",
					Help: "Dirección de WAHA, por ejemplo http://192.0.2.10:3000 (sin /api al final).",
				},
				core.Field{
					Key: "alerts.waha.session", Label: "Sesión", Type: "text", Default: "default",
					Help: "Nombre de la sesión de WAHA que tiene el WhatsApp vinculado. En WAHA Core es \"default\".",
				},
				core.Field{
					Key: "alerts.waha.chat_id", Label: "Chat", Type: "text",
					Help: "A quién se manda: el número con código de país y @c.us (por ejemplo 5491100000000@c.us) " +
						"o el id de un grupo (…@g.us).",
				},
				core.Field{
					Key: "alerts.waha.api_key", Label: "API key", Type: "secret",
					Help: "La WAHA_API_KEY, si WAHA la pide. Va en el header X-Api-Key.",
				},
			),
		},
		{
			ID: "alerts.telegram", Title: "Telegram",
			Help: "Manda cada aviso con un bot de Telegram (sendMessage).",
			Fields: channelFields("telegram", "Telegram",
				core.Field{
					Key: "alerts.telegram.bot_token", Label: "Token del bot", Type: "secret",
					Help: "El token que da @BotFather al crear el bot (123456:ABC…).",
				},
				core.Field{
					Key: "alerts.telegram.chat_id", Label: "Chat id", Type: "text",
					Help: "El id del chat o grupo al que escribe el bot (un número; los grupos empiezan con -). " +
						"Mandale un mensaje al bot y buscá chat.id en https://api.telegram.org/bot<token>/getUpdates.",
				},
			),
		},
	}
}
