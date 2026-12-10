// Package agent es el modo agente de Sentinel: mide el equipo con internal/sysinfo y lo empuja
// al server (POST /api/hosts/push, ver docs/PLAN.md). El server se mide a sí mismo con el
// mismo loop, en proceso (RunLocal).
//
// Presupuesto en el hub (Raspberry Pi 5 que además es el kiosco), con intervalo de 10 s y
// sin nadie mirando: RSS < 10 MB y CPU < 0,2 % de un núcleo; con el detalle pedido, < 2 %.
// Mediciones y técnicas en docs/agent-performance.md. Lo que lo hace barato:
//
//   - Cada tick solo se lee el resumen (archivos de /proc abiertos y releídos con pread en
//     un buffer fijo; JSON escrito a mano): casi sin asignaciones.
//   - Detalle y logs solo cuando el server los pide en la respuesta (alguien mira el equipo;
//     los logs, mientras hosts.logs está activo): journald con journalctl y los contenedores
//     de Docker por su socket, cada 5 s como mucho (ver docker.go).
//   - Cliente HTTP/1.1 mínimo con keep-alive en vez de net/http.
//   - Sin goroutines propias salvo la que lee journalctl mientras se piden logs y la que junta
//     los hechos de seguridad cuando el server los pide (cada security.every, unos segundos).
//   - GOMAXPROCS=1 y la memoria del detalle devuelta al sistema apenas se manda.
//   - Si el server no responde: reintentos con espera creciente, el detalle se deja de medir
//     y los logs se cortan (se retoman desde el cursor de journald), así no crece la memoria.
package agent

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/secfacts"
	"github.com/MartinSchubert04/sentinel/internal/sysinfo"
)

const (
	defaultInterval = 10 * time.Second
	minInterval     = 2 * time.Second
	detailSoon      = 500 * time.Millisecond
	maxInterval     = 10 * time.Minute
	maxBackoff      = 5 * time.Minute
)

// Main corre `sentinel agent [flags]` hasta que llega SIGINT/SIGTERM (o el administrador de
// servicios de Windows lo detiene). `sentinel agent update` actualiza el binario (update.go);
// `sentinel agent restart` reinicia el servicio (lo usa el auto-update de Windows).
//
//	--server URL        server de Sentinel (https://sentinel.example.ts.net)
//	--token-file PATH   archivo con el token del equipo (o SENTINEL_TOKEN, o la credencial
//	                    "token" de systemd en $CREDENTIALS_DIRECTORY)
//	--id ID             id del equipo (por defecto, el hostname en minúsculas)
//	--interval 10s      intervalo inicial; después manda el server (AgentResponse.Interval)
//	--ca-file PATH      CA propia para el https del server (por defecto, las del sistema)
//	--pawnio-dir PATH   (Windows) carpeta con los módulos de PawnIO
func Main(args []string) error {
	if len(args) > 0 && args[0] == "update" {
		return runUpdate(args[1:])
	}
	if len(args) > 0 && args[0] == "restart" { // lo lanza el auto-update de Windows
		return restartService()
	}
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	server := fs.String("server", "", "URL del server de Sentinel, por ejemplo https://sentinel.example.ts.net")
	tokenFile := fs.String("token-file", "", "archivo con el token del equipo (si no, SENTINEL_TOKEN)")
	id := fs.String("id", "", "id del equipo (por defecto, el hostname en minúsculas)")
	interval := fs.Duration("interval", defaultInterval, "intervalo entre pushes hasta que el server diga otro")
	caFile := fs.String("ca-file", "", "certificado PEM de la CA del server, si no es una pública")
	pawnio := fs.String("pawnio-dir", "", "(Windows) carpeta con IntelMSR.bin y LpcIO.bin de PawnIO")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *server == "" {
		return errors.New("falta --server")
	}
	token, err := readToken(*tokenFile)
	if err != nil {
		return err
	}
	if *id == "" {
		*id = defaultID()
	}
	tuneRuntime()
	cl, err := newClient(*server, token, *caFile)
	if err != nil {
		return err
	}
	opts := sysinfo.Options{PawnIODir: *pawnio}
	run := func(ctx context.Context) {
		l := newLoop(*id, *interval, opts)
		l.freeOS = true
		l.upd.report, l.upd.capable = true, selfUpdateCapable()
		defer l.close()
		defer cl.close()
		l.run(ctx, cl.push, true)
	}
	if runAsService(run) { // Windows: lanzado por el administrador de servicios
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logf("agente %s: empujando a %s cada %s", *id, *server, *interval)
	run(ctx)
	return nil
}

// RunLocal corre el mismo loop dentro del server, sin HTTP: push recibe cada payload y
// devuelve lo que contestaría /api/hosts/push. El payload que recibe push es una copia: se
// puede guardar o pasar a otra goroutine. Bloquea hasta que se cancela ctx. No toca el
// runtime (GOMAXPROCS, GC: son los del server).
func RunLocal(ctx context.Context, id string, push func(core.AgentPayload) core.AgentResponse) {
	l := newLoop(id, defaultInterval, sysinfo.Options{})
	defer l.close()
	l.run(ctx, func(p *core.AgentPayload) (core.AgentResponse, error) { return push(clonePayload(p)), nil }, false)
}

// clonePayload copia lo que el loop reutiliza entre ticks: los valores a los que apuntan los
// campos opcionales de Metrics (son del Reader) y la lista de logs (se recicla).
func clonePayload(p *core.AgentPayload) core.AgentPayload {
	c := *p
	m := &c.Metrics
	m.TempC, m.CPUW, m.FanRPM = cloneF(m.TempC), cloneF(m.CPUW), cloneF(m.FanRPM)
	if m.GPU != nil {
		g := *m.GPU
		g.FanPct = cloneF(g.FanPct)
		m.GPU = &g
	}
	if p.Logs != nil {
		c.Logs = append([]core.LogLine(nil), p.Logs...)
	}
	return c
}

func cloneF(f *float64) *float64 {
	if f == nil {
		return nil
	}
	v := *f
	return &v
}

// tuneRuntime ajusta el runtime para un proceso chico que vive mucho (solo en modo agente;
// las variables de entorno GOMAXPROCS y GOMEMLIMIT tienen prioridad). Medido en el hub, ver
// docs/agent-performance.md:
//   - GOMAXPROCS=1: el loop es secuencial; con un solo P hay menos hilos y menos cachés de
//     memoria por P (−0,3 MB sin detalle, −0,8 MB con detalle) y la CPU no cambia.
//   - Tope de memoria de 16 MB: red de seguridad para que el GC apriete si un detalle enorme
//     (miles de procesos) hace crecer el heap. GOGC se deja en 100: bajarlo no cambió nada
//     medible (el heap vivo es de unos cientos de KB y el GC casi no corre).
func tuneRuntime() {
	if os.Getenv("GOMAXPROCS") == "" {
		runtime.GOMAXPROCS(1)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(16 << 20)
	}
}

func readToken(file string) (string, error) {
	if file == "" {
		if t := strings.TrimSpace(os.Getenv("SENTINEL_TOKEN")); t != "" {
			return t, nil
		}
		if d := os.Getenv("CREDENTIALS_DIRECTORY"); d != "" { // systemd LoadCredential=token:...
			file = filepath.Join(d, "token")
		}
	}
	if file == "" {
		return "", errors.New("falta el token: --token-file o SENTINEL_TOKEN")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("token: %w", err)
	}
	t := strings.TrimSpace(string(b))
	if t == "" {
		return "", fmt.Errorf("token: %s está vacío", file)
	}
	return t, nil
}

func defaultID() string {
	h, _ := os.Hostname()
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	return strings.ToLower(h)
}

func logf(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }

// ---------- Loop ----------

type loop struct {
	r        *sysinfo.Reader
	p        core.AgentPayload
	interval time.Duration
	detail   bool // el server pidió el detalle en la última respuesta
	logs     bool // el server pidió logs
	tail     *logTail
	docker   *dockerLogs
	pending  []core.LogLine // logs mandados y todavía no confirmados
	freeOS   bool           // devolver la memoria después de cada detalle (solo en modo agente)
	logsErr  string         // último error al arrancar los logs (para no repetirlo)
	sec      secJob         // hechos de seguridad pedidos por el server
	upd      updJob         // actualización pedida por el server
}

// secJob junta los hechos de seguridad en otra goroutine (tardan unos segundos: apt list,
// PowerShell) para no atrasar los pushes; van en el primer push después de que terminan.
type secJob struct {
	running bool
	done    chan *core.SecurityFacts
	ready   *core.SecurityFacts // listos, esperando a que el server confirme el push
	collect func(context.Context) *core.SecurityFacts
}

func (j *secJob) start() {
	if j.running || j.ready != nil {
		return
	}
	j.running = true
	if j.done == nil {
		j.done = make(chan *core.SecurityFacts, 1)
	}
	collect := j.collect
	if collect == nil {
		collect = func(ctx context.Context) *core.SecurityFacts { return secfacts.Collect(ctx, secfacts.Options{}) }
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		j.done <- collect(ctx)
	}()
}

// take devuelve los hechos si ya están (sin esperar).
func (j *secJob) take() *core.SecurityFacts {
	if j.running {
		select {
		case f := <-j.done:
			j.running, j.ready = false, f
		default:
		}
	}
	return j.ready
}

func newLoop(id string, interval time.Duration, opts sysinfo.Options) *loop {
	host, _ := os.Hostname()
	l := &loop{r: sysinfo.New(opts), interval: clampInterval(interval), tail: newLogTail(id), docker: newDockerLogs(id)}
	l.p = core.AgentPayload{ID: id, Hostname: host, OS: runtime.GOOS, Arch: runtime.GOARCH, Version: core.Version}
	return l
}

func (l *loop) close() {
	l.tail.stop()
	l.docker.stop()
	l.r.Close()
}

func clampInterval(d time.Duration) time.Duration { return min(max(d, minInterval), maxInterval) }

// build arma el payload del tick. El payload y sus buffers se reutilizan entre ticks.
func (l *loop) build() *core.AgentPayload {
	p := &l.p
	p.TS = time.Now().Unix()
	l.r.Metrics(&p.Metrics)
	p.Detail = nil
	if l.detail {
		p.Detail = l.r.Detail()
	}
	p.Security = l.sec.take()
	if l.upd.report {
		p.SelfUpdate = &l.upd.capable
		p.UpdateError = l.upd.poll()
	}
	p.Logs = nil
	if l.logs {
		if !l.tail.running() && len(l.pending) == 0 { // journalctl terminó solo: se retoma del cursor
			l.tail.stop()
			l.startLogs()
		}
		if len(l.pending) == 0 { // si el push anterior falló, se reintenta lo mismo
			l.pending = l.tail.drain(l.pending[:0], maxLogsPerPush)
			l.pending = l.docker.drain(l.pending, len(l.pending)+maxLogsPerPush)
		}
		p.Logs = l.pending
	}
	return p
}

// delivered: el server aceptó el push.
func (l *loop) delivered() {
	if l.p.Security != nil {
		l.sec.ready = nil // el server ya los tiene
	}
	if len(l.pending) > 0 {
		l.tail.commit()
		clear(l.pending) // que el GC suelte los strings
		l.pending = l.pending[:0]
	}
}

// apply sigue lo que pidió el server.
func (l *loop) apply(r core.AgentResponse) {
	if r.Interval > 0 {
		l.interval = clampInterval(time.Duration(r.Interval) * time.Second)
	}
	l.detail = r.Detail
	l.setLogs(r.Logs)
	if r.Security {
		l.sec.start()
	}
	l.upd.handle(r.Update)
}

func (l *loop) setLogs(on bool) {
	if on == l.logs {
		return
	}
	l.logs = on
	if !on {
		l.tail.stop()
		l.docker.stop()
		clear(l.pending)
		l.pending = l.pending[:0]
		return
	}
	l.startLogs()
}

// startLogs arranca journalctl y la lectura de Docker. Si no hay ninguno de los dos, los
// logs quedan apagados hasta que el server los vuelva a pedir.
func (l *loop) startLogs() {
	if err := l.tail.start(); err != nil {
		if msg := err.Error(); msg != l.logsErr { // avisar una vez, no en cada push
			logf("logs: %s", msg)
			l.logsErr = msg
		}
		if !l.docker.available() {
			l.logs = false
			return
		}
	}
	l.docker.start()
}

// run hace un push por intervalo hasta que se cancela ctx. verbose avisa por stderr los
// cambios de estado de la conexión (no en RunLocal).
func (l *loop) run(ctx context.Context, push func(*core.AgentPayload) (core.AgentResponse, error), verbose bool) {
	timer := time.NewTimer(time.Second) // el primer push con ritmos de al menos 1 s
	defer timer.Stop()
	fails := 0
	last := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-l.tail.full():
			// Muchos logs esperando: se adelanta el push (como mucho uno por segundo).
			if wait := time.Second - time.Since(last); wait > 0 {
				timer.Reset(wait)
				continue
			}
			timer.Stop() // desde Go 1.23 no queda un valor viejo en timer.C
		}
		start := time.Now()
		last = start
		p := l.build()
		resp, err := push(p)
		if l.freeOS && p.Detail != nil {
			// El detalle deja unos MB de basura (procesos, JSON): se devuelven al sistema ya,
			// en vez de esperar al GC y al scavenger. −1 MB de RSS con detalle por ~1 ms de CPU.
			debug.FreeOSMemory()
		}
		if err != nil {
			fails++
			// Sin server nadie mira: no se mide el detalle y, tras varios fallos, se cortan
			// los logs para no acumular (se retoman desde el cursor).
			l.detail = false
			if fails >= 3 {
				l.setLogs(false)
			}
			wait := min(l.interval<<min(fails-1, 6), maxBackoff)
			if errors.Is(err, errAuth) {
				wait = maxBackoff
			}
			if verbose && (fails == 1 || errors.Is(err, errAuth) && fails%12 == 1) {
				logf("push: %v (reintento en %s)", err, wait.Round(time.Second))
			}
			timer.Reset(wait)
			continue
		}
		if verbose && fails > 0 {
			logf("push: conectado de nuevo después de %d intentos", fails)
		}
		fails = 0
		l.delivered()
		l.apply(resp)
		if l.detail && p.Detail == nil {
			// El server pide el detalle porque alguien abrió este equipo: va enseguida, no en
			// el próximo intervalo (medio segundo, para que el % de CPU tenga de dónde salir).
			timer.Reset(detailSoon)
			continue
		}
		timer.Reset(max(l.interval-time.Since(start), 0))
	}
}
