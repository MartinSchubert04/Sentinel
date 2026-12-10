// Package logs es la sección Logs: junta las líneas de todos los equipos y las guarda en la
// base con un índice de texto (FTS5) para buscarlas.
//
// Fuentes. Todo entra por Ingest (core.Env.Ingest, conectado con server.SetIngest):
//   - los agentes (journald y los contenedores de Docker, Home Assistant incluido), que los
//     mandan en cada push mientras hosts.logs está activo;
//   - el server mismo, que corre el mismo código del agente en proceso (agent.RunLocal);
//   - los mensajes de Sentinel (el logger del server, source "sentinel").
//
// Ingest no bloquea: filtra (nivel mínimo, unidades ignoradas, tope de líneas por segundo
// por equipo) y encola; lo que no entra se descarta y se cuenta. Los renglones de un container
// que continúan al anterior (stack traces, JSON con sangría) se pegan a esa entrada, que queda
// multilínea (multiline.go). Una goroutine escribe la
// cola una vez por segundo en una sola transacción. La misma línea (equipo + unidad +
// mensaje sin lo que cambia: números, fechas, IPs:puerto, ids; ver dedupe.go) repetida dentro de la ventana de dedupe se guarda
// una vez, con un contador (repeat) y la hora de la última (last_ts).
//
// Tablas:
//   - logs_lines: una fila por línea. El id es ts<<10 | nivel<<7 | contador: ordenar por id
//     es ordenar por hora, un rango de horas es un rango de ids (y de rowids en el índice), y
//     el histograma con texto sale del índice solo, sin leer las líneas.
//   - logs_fts: FTS5 sin contenido (contentless_delete) sobre msg y unit, con el mismo rowid.
//   - logs_min, logs_hour y logs_day: cantidad de líneas por minuto, hora y día, equipo,
//     fuente, unidad y nivel. Con ellas el histograma, las facetas y el total salen sin
//     recorrer las líneas cuando la búsqueda no tiene texto (un rango se arma con días enteros
//     y horas y minutos en los bordes). logs_min se guarda 3 días.
//
// Espacio: retención en días (logs.days) y una parte de 0,6 del presupuesto de la base; el
// pruner borra lo más viejo.
//
// En vivo: topic logs.tail.<filtro>, con el filtro en base64url y un punto al final
// (TailTopic). Se arma solo para los filtros que alguien mira (Bus.Prefixes) y no se guarda
// como último evento.
package logs

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

// Share es la parte del presupuesto de la base que le toca a logs.
const Share = 0.6

const (
	maxQueue    = 50_000 // líneas esperando a escribirse; más se descartan
	flushAt     = 5_000  // con tantas en la cola se escribe sin esperar al segundo
	maxMsg      = 8 << 10
	minuteDays  = 3
	tailMax     = 500 // líneas por evento de tail
	maxDedupKey = 100_000
)

type Module struct {
	env core.Env
	cfg atomic.Pointer[config]
	err error

	mu      sync.Mutex
	queue   []core.LogLine
	open    map[string]*openEntry // por container: la última entrada en la cola (multiline.go)
	buckets map[string]*bucket    // por equipo, para el tope de líneas por segundo
	dropped map[string]int64      // por equipo: descartadas por el tope
	full    int64                 // descartadas porque la cola estaba llena
	kick    chan struct{}

	// Solo los usa el escritor.
	dedup  map[uint64]*dedupEntry
	seq    uint64
	failed string // último error de escritura (para no repetirlo en el log)

	tailMu sync.Mutex
	tails  map[string]*Query // topic -> filtro ya interpretado
}

type config struct {
	days     int
	minLevel int
	ignore   []string
	window   int64   // ms; 0 = sin dedupe
	rate     float64 // líneas por segundo por equipo; 0 = sin tope
}

func New(env core.Env) core.Module {
	m := &Module{env: env, buckets: map[string]*bucket{}, dropped: map[string]int64{},
		kick: make(chan struct{}, 1), dedup: map[uint64]*dedupEntry{}, tails: map[string]*Query{}}
	m.loadConfig()
	if env.Settings != nil && env.Settings.OnChange != nil {
		env.Settings.OnChange("logs.", func(string) { m.loadConfig() })
	}
	if m.err = store.Migrate(env.DB, "logs", migrations); m.err != nil {
		env.Log.Log("error", "logs", "no se pudo preparar la base", "err", m.err)
	}
	return m
}

func (m *Module) Name() string { return "logs" }

var migrations = []string{
	`CREATE TABLE logs_lines (
		id INTEGER PRIMARY KEY,
		ts INTEGER NOT NULL,
		last_ts INTEGER NOT NULL,
		host TEXT NOT NULL,
		source TEXT NOT NULL,
		unit TEXT NOT NULL,
		level INTEGER NOT NULL,
		msg TEXT NOT NULL,
		fields TEXT,
		repeat INTEGER NOT NULL DEFAULT 1
	);
	CREATE INDEX logs_lines_host ON logs_lines(host);
	CREATE INDEX logs_lines_unit ON logs_lines(unit);
	CREATE INDEX logs_lines_level ON logs_lines(level);
	CREATE VIRTUAL TABLE logs_fts USING fts5(msg, unit, content='', contentless_delete=1,
		tokenize='unicode61 remove_diacritics 2');
	CREATE TABLE logs_min (t INTEGER NOT NULL, host TEXT NOT NULL, source TEXT NOT NULL, unit TEXT NOT NULL,
		level INTEGER NOT NULL, n INTEGER NOT NULL, PRIMARY KEY(t, host, source, unit, level)) WITHOUT ROWID;
	CREATE TABLE logs_hour (t INTEGER NOT NULL, host TEXT NOT NULL, source TEXT NOT NULL, unit TEXT NOT NULL,
		level INTEGER NOT NULL, n INTEGER NOT NULL, PRIMARY KEY(t, host, source, unit, level)) WITHOUT ROWID;
	CREATE TABLE logs_day (t INTEGER NOT NULL, host TEXT NOT NULL, source TEXT NOT NULL, unit TEXT NOT NULL,
		level INTEGER NOT NULL, n INTEGER NOT NULL, PRIMARY KEY(t, host, source, unit, level)) WITHOUT ROWID;`,
}

func ptr(f float64) *float64 { return &f }

func (m *Module) Settings() []core.Section {
	opts := make([]core.Option, 0, len(levelNames))
	for _, l := range levelNames {
		opts = append(opts, core.Option{Value: l, Label: levelLabel[l]})
	}
	return []core.Section{{
		ID: "logs", Title: "Logs",
		Help: "Qué se guarda de los logs de los hosts y por cuánto tiempo. Los agentes los mandan " +
			"si está activo \"Pedir logs a los agentes\" (Settings → Hosts).",
		Fields: []core.Field{
			{
				Key: "logs.days", Label: "Días que se guardan", Type: "number", Unit: "días",
				Help: "Las líneas más viejas que esto se borran en la limpieza de cada hora. Aparte, " +
					"los logs pueden usar hasta el 60 % del tamaño máximo de la base (Settings → Datos): " +
					"si lo pasan, se borra lo más viejo aunque no haya cumplido estos días. Bajarlo " +
					"borra en la próxima limpieza.",
				Default: 30, Min: ptr(1), Max: ptr(365),
			},
			{
				Key: "logs.min_level", Label: "Min level", Type: "select", Options: opts,
				Help: "Las líneas de un level más bajo se descartan al llegar, sin guardarse. El level " +
					"sale de la prioridad de journald, del nivel que pone Sentinel o, en los contenedores " +
					"de Docker, de palabras como ERROR o WARN al principio del mensaje. Vale para las " +
					"líneas que llegan desde ahora.",
				Default: "info",
			},
			{
				Key: "logs.ignore", Label: "Ignorar units y containers", Type: "list",
				Help: "Units de systemd o containers de Docker cuyas líneas se descartan al llegar, " +
					"de todos los hosts. Acepta * como comodín (cron*, *.timer). Viene con " +
					"sentinel.service porque los mensajes de Sentinel ya entran directo (fuente sentinel) " +
					"y si no se verían dos veces. Vale para las líneas que llegan desde ahora.",
				Default: []string{"sentinel.service"},
			},
			{
				Key: "logs.dedupe", Label: "Ventana de líneas repetidas", Type: "duration", Unit: "s",
				Help: "La misma línea (mismo host, unit y mensaje, sin contar números, fechas, IPs ni ids) repetida " +
					"dentro de este tiempo desde la primera se guarda una sola vez, con la cantidad de " +
					"repeticiones (×N) y la hora de la última. 0 guarda todas. Más larga ahorra espacio " +
					"pero junta más.",
				Default: 60, Min: ptr(0), Max: ptr(3600),
			},
			{
				Key: "logs.rate", Label: "Tope por host", Type: "number", Unit: "líneas/s",
				Help: "Cuántas líneas por segundo se aceptan de cada host, en promedio (se permite " +
					"juntar hasta 10 segundos, porque los agentes mandan de a tandas). Lo que pasa del " +
					"tope se descarta y se cuenta en la sección Logs. Evita que un servicio que " +
					"escribe sin parar llene la base. 0 = sin tope.",
				Default: 200, Min: ptr(0), Max: ptr(100000),
			},
		},
	}}
}

var levelLabel = map[string]string{"debug": "debug: todo", "info": "info", "notice": "notice",
	"warn": "warn: warn y errores", "error": "error: solo errores", "crit": "crit: solo crit"}

func (m *Module) loadConfig() {
	s := m.env.Settings
	c := &config{
		days:   store.Int(s, "logs.days", 30),
		window: int64(store.Float(s, "logs.dedupe", 60) * 1000),
		rate:   store.Float(s, "logs.rate", 200),
	}
	c.minLevel, _ = levelNum(store.String(s, "logs.min_level", "info"))
	ign, ok := s.Get, false
	if ign != nil {
		_, ok = ign("logs.ignore")
	}
	if ok {
		c.ignore = store.List(s, "logs.ignore")
	} else {
		c.ignore = []string{"sentinel.service"}
	}
	for i := range c.ignore {
		c.ignore[i] = strings.TrimSpace(c.ignore[i])
	}
	m.cfg.Store(c)
}

func (m *Module) Start(ctx context.Context) error {
	if m.err != nil {
		return m.err
	}
	m.env.Prune.Register("logs", Share, func() int64 { return store.PrefixSize(ctx, m.env.DB, "logs_") }, m.prune)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	clean := time.NewTicker(time.Hour)
	defer clean.Stop()
	go func() {
		select {
		case <-ctx.Done():
		case <-time.After(30 * time.Second): // que el arranque no compita con la limpieza
			m.cleanup(ctx)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			m.flush(context.Background())
			return nil
		case <-tick.C:
			m.flush(ctx)
		case <-m.kick:
			m.flush(ctx)
		case <-clean.C:
			m.cleanup(ctx)
		}
	}
}

// cleanup borra lo que pasó los días de retención y los minutos viejos.
func (m *Module) cleanup(ctx context.Context) {
	days := m.cfg.Load().days
	cut := time.Now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	if err := m.deleteBefore(ctx, cut); err != nil && ctx.Err() == nil {
		m.env.Log.Log("warn", "logs", "no se pudo borrar lo viejo", "err", err)
	}
	minCut := time.Now().Add(-minuteDays*24*time.Hour).UnixMilli() / 60_000
	m.env.DB.ExecContext(ctx, `DELETE FROM logs_min WHERE t < ?`, minCut)
}

// prune libera al menos bytes borrando las líneas más viejas (lo llama core.Budget).
func (m *Module) prune(ctx context.Context, bytes int64) error {
	var n int64
	if err := m.env.DB.QueryRowContext(ctx, `SELECT count(*) FROM logs_lines`).Scan(&n); err != nil || n == 0 {
		return err
	}
	size := store.PrefixSize(ctx, m.env.DB, "logs_")
	per := max(size/n, 64)
	rows := bytes/per + 1
	var cut int64
	err := m.env.DB.QueryRowContext(ctx, `SELECT id FROM logs_lines ORDER BY id LIMIT 1 OFFSET ?`, rows).Scan(&cut)
	if err == sql.ErrNoRows {
		cut = (time.Now().UnixMilli() + 1) << idShift // no alcanza: se borra todo
	} else if err != nil {
		return err
	}
	return m.deleteBefore(ctx, cut>>idShift)
}

// deleteBefore borra las líneas con ts < cut (ms) de a tandas, para no frenar al escritor.
func (m *Module) deleteBefore(ctx context.Context, cut int64) error {
	db := m.env.DB
	end := cut << idShift
	for {
		var next int64
		err := db.QueryRowContext(ctx, `SELECT id FROM logs_lines WHERE id < ? ORDER BY id LIMIT 1 OFFSET 5000`, end).Scan(&next)
		last := false
		if err == sql.ErrNoRows {
			next, last = end, true
		} else if err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`DELETE FROM logs_fts WHERE rowid < ?`, next); err == nil {
			_, err = tx.Exec(`DELETE FROM logs_lines WHERE id < ?`, next)
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if last {
			break
		}
	}
	_, err := db.ExecContext(ctx, `DELETE FROM logs_hour WHERE t < ?`, cut/3_600_000)
	if err == nil {
		_, err = db.ExecContext(ctx, `DELETE FROM logs_day WHERE t < ?`, cut/86_400_000)
	}
	if err == nil {
		_, err = db.ExecContext(ctx, `DELETE FROM logs_min WHERE t < ?`, cut/60_000)
	}
	return err
}
