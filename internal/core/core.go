// Package core tiene lo que comparten todos los módulos de Sentinel: la interfaz de un
// módulo, el bus de eventos en vivo y la descripción de sus settings. No depende de
// ningún otro paquete del repo.
package core

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Module es una parte de Sentinel (energía, equipos, logs, hogar, red, apps...).
// El servidor llama a Settings y Routes al arrancar y después a Start en su propia goroutine.
type Module interface {
	// Name es el id del módulo: prefijo de sus rutas (/api/<name>/...), de sus tablas
	// (<name>_...), de sus topics del bus (<name>.…) y de sus settings (<name>.<campo>).
	Name() string
	// Settings describe lo que se puede configurar desde la UI. nil si no tiene.
	Settings() []Section
	// Routes registra sus endpoints. Las rutas van siempre bajo /api/<name>/.
	Routes(mux *http.ServeMux)
	// Start corre los loops del módulo hasta que se cancela ctx. Si no tiene, devuelve nil enseguida.
	Start(ctx context.Context) error
}

// Env es lo que recibe cada módulo al crearse.
type Env struct {
	DB       *sql.DB // la base compartida (SQLite, WAL)
	Bus      *Bus    // eventos en vivo hacia la UI (SSE)
	Settings *Store  // valores de los settings
	DataDir  string  // carpeta de datos (la base, archivos subidos)
	Log      Logger  // log propio de Sentinel; también entra en la sección Logs
	Prune    *Budget // presupuesto de espacio de la base
	// Ingest manda líneas de log al módulo logs (las de los agentes, Docker, HA...).
	// No bloquea: si el módulo logs está atrasado, descarta y cuenta lo descartado.
	Ingest func(lines []LogLine)
}

// LogLine es una línea de log normalizada, venga de donde venga.
type LogLine struct {
	TS     int64             `json:"ts"`             // epoch en milisegundos
	Host   string            `json:"host"`           // id del equipo: "server", "hub", "main"...
	Source string            `json:"source"`         // journald, docker, ha, adguard, mqtt, sentinel, windows, device
	Unit   string            `json:"unit,omitempty"` // unidad de systemd, contenedor, integración de HA, canal de Windows
	Level  string            `json:"level"`          // debug, info, notice, warn, error, crit
	Msg    string            `json:"msg"`
	Fields map[string]string `json:"fields,omitempty"` // pid, identifier, entity_id, client_ip, etc.
}

// Logger es el log interno. Nivel: "debug", "info", "warn", "error".
type Logger interface {
	Log(level, module, msg string, kv ...any)
}

// ---------- Bus de eventos ----------

// Event viaja del módulo a la UI. Topic: "<modulo>.<cosa>", por ejemplo "power.live".
type Event struct {
	Topic string `json:"topic"`
	TS    int64  `json:"ts"` // epoch en milisegundos
	Data  any    `json:"data"`
}

// Bus reparte eventos a los suscriptores (las conexiones SSE abiertas). Si un suscriptor
// no consume, sus eventos se descartan: nunca bloquea al que publica.
type Bus struct {
	mu   sync.RWMutex
	subs map[*sub]struct{}
	// last guarda el último evento de cada topic, para que una pestaña nueva arranque con datos.
	last map[string]Event
}

type sub struct {
	prefixes []string
	ch       chan Event
}

func NewBus() *Bus { return &Bus{subs: map[*sub]struct{}{}, last: map[string]Event{}} }

func (b *Bus) Publish(topic string, data any) {
	e := Event{Topic: topic, TS: time.Now().UnixMilli(), Data: data}
	b.mu.Lock()
	b.last[topic] = e
	b.mu.Unlock()
	b.mu.RLock()
	defer b.mu.RUnlock()
	for s := range b.subs {
		if s.wants(topic) {
			select {
			case s.ch <- e:
			default:
			}
		}
	}
}

// Subscribe devuelve los eventos cuyos topics empiezan con alguno de los prefijos
// (ninguno = todos), empezando por el último conocido de cada topic.
func (b *Bus) Subscribe(prefixes ...string) (<-chan Event, func()) {
	s := &sub{prefixes: prefixes, ch: make(chan Event, 256)}
	b.mu.Lock()
	for t, e := range b.last {
		if s.wants(t) {
			select {
			case s.ch <- e:
			default:
			}
		}
	}
	b.subs[s] = struct{}{}
	b.mu.Unlock()
	return s.ch, func() {
		b.mu.Lock()
		delete(b.subs, s)
		b.mu.Unlock()
	}
}

// Subscribers dice cuántas pestañas miran un topic: sirve para medir caro solo si alguien mira.
// Cuenta solo a quien lo pidió por nombre o por un prefijo que termina en un límite de
// segmento (ver matchTopic): "hosts.detail.hub2" no cuenta para "hosts.detail.hub", y un
// stream sin topics (que recibe todo) no cuenta para ninguno.
func (b *Bus) Subscribers(topic string) int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	n := 0
	for s := range b.subs {
		if len(s.prefixes) > 0 && s.wants(topic) {
			n++
		}
	}
	return n
}

// Prefixes devuelve, sin repetir, los prefijos suscriptos que empiezan con under. Sirve para
// topics con parámetros (logs.tail.<filtro>): el módulo ve qué filtros mira alguien y
// trabaja solo para esos.
func (b *Bus) Prefixes(under string) []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var out []string
	for s := range b.subs {
		for _, p := range s.prefixes {
			if strings.HasPrefix(p, under) && !contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// Forget borra el último evento guardado de un topic: para eventos que no son un estado
// (líneas nuevas de un tail) y no tienen que repetirse a una pestaña que se conecta después.
func (b *Bus) Forget(topic string) {
	b.mu.Lock()
	delete(b.last, topic)
	b.mu.Unlock()
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (s *sub) wants(topic string) bool {
	if len(s.prefixes) == 0 {
		return true
	}
	for _, p := range s.prefixes {
		if matchTopic(topic, p) {
			return true
		}
	}
	return false
}

// matchTopic: p es el topic entero o un prefijo que corta en un ".": "hosts.live." y
// "hosts.live" valen para "hosts.live.hub", pero "hosts.live.hu" no.
func matchTopic(topic, p string) bool {
	if !strings.HasPrefix(topic, p) {
		return false
	}
	return len(topic) == len(p) || strings.HasSuffix(p, ".") || topic[len(p)] == '.'
}

// ---------- Settings ----------

// Section es un grupo de campos en Settings, con su título y una ayuda corta.
type Section struct {
	ID     string  `json:"id"`    // "<modulo>" o "<modulo>.<grupo>"
	Title  string  `json:"title"` // en castellano
	Help   string  `json:"help,omitempty"`
	Fields []Field `json:"fields"`
}

// Field es un campo de Settings. La UI lo dibuja según Type y muestra Help como tooltip.
type Field struct {
	Key     string   `json:"key"`   // clave completa: "<modulo>.<campo>"
	Label   string   `json:"label"` // en castellano
	Type    string   `json:"type"`  // text, number, bool, select, secret, list, duration, bytes, url
	Help    string   `json:"help"`  // tooltip: qué hace, de dónde sale el dato y qué pasa si se cambia
	Default any      `json:"default,omitempty"`
	Unit    string   `json:"unit,omitempty"`
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	Options []Option `json:"options,omitempty"` // para select
	// Restart: el cambio recién vale al reiniciar el módulo (la UI lo avisa).
	Restart bool `json:"restart,omitempty"`
}

type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Store guarda los valores de los settings en la tabla settings(key, value JSON).
// Los de Type "secret" van aparte, en secrets.json (0600) del DataDir, y nunca se
// devuelven a la UI: solo si están cargados.
type Store struct {
	Get       func(key string) (raw []byte, ok bool)
	Set       func(key string, raw []byte) error
	Secret    func(key string) (string, bool)
	SetSecret func(key, value string) error
	// OnChange avisa al módulo cuando cambia uno de sus settings.
	OnChange func(prefix string, fn func(key string))
}

// ---------- Presupuesto de espacio ----------

// Budget mantiene la base debajo de un tamaño (setting "core.db_max_bytes", 1 GB por
// defecto). Cada módulo registra cuánto de ese tamaño le toca y cómo liberar espacio:
// cuando la base se pasa, se llama a los pruners de los que más se pasaron de su parte.
type Budget struct {
	mu      sync.Mutex
	parts   map[string]float64                                      // módulo -> fracción del total
	pruners map[string]func(ctx context.Context, bytes int64) error // borrar al menos bytes, lo más viejo primero
	sizers  map[string]func() int64                                 // bytes que ocupa hoy el módulo
}

func NewBudget() *Budget {
	return &Budget{parts: map[string]float64{}, pruners: map[string]func(context.Context, int64) error{}, sizers: map[string]func() int64{}}
}

// Register: share es la fracción del presupuesto (0..1); size mide lo que ocupa (por
// ejemplo con dbstat); prune borra lo más viejo hasta liberar al menos los bytes pedidos.
func (b *Budget) Register(module string, share float64, size func() int64, prune func(ctx context.Context, bytes int64) error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.parts[module], b.sizers[module], b.pruners[module] = share, size, prune
}

// Parts devuelve una copia de lo registrado (para el servidor y la vista de Settings → Datos).
func (b *Budget) Parts() (shares map[string]float64, sizes map[string]func() int64, pruners map[string]func(context.Context, int64) error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	shares, sizes, pruners = map[string]float64{}, map[string]func() int64{}, map[string]func(context.Context, int64) error{}
	for k, v := range b.parts {
		shares[k], sizes[k], pruners[k] = v, b.sizers[k], b.pruners[k]
	}
	return
}
