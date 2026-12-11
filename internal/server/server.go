// Package server es el núcleo de `sentinel server`: abre la base, arma el core.Env que reciben
// los módulos, sirve la API core (info, settings, secretos, espacio, SSE), la UI embebida y el
// /api/live de compatibilidad con consumo-pc, y mantiene la base debajo de core.db_max_bytes.
package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
	"github.com/MartinSchubert04/sentinel/web"
)

// Config es lo único que no se configura desde la UI: dónde están los datos y dónde escuchar.
type Config struct {
	DataDir string
	Listen  []string // ip:puerto; el primero es obligatorio, los demás se intentan
	Version string
}

type Server struct {
	cfg      Config
	db       *sql.DB
	bus      *core.Bus
	settings *settingsStore
	budget   *core.Budget
	log      *logger
	ts       *tailscale
	hostname string

	ingest  atomic.Pointer[func([]core.LogLine)]
	dropped atomic.Int64

	mu       sync.RWMutex
	modules  []core.Module
	sections []core.Section
	fields   map[string]core.Field

	compat *liveCompat
}

var coreMigrations = []string{
	`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID`,
}

// New abre la base del DataDir (la crea si hace falta) y carga settings y secretos.
func New(cfg Config) (*Server, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		return nil, err
	}
	db, err := store.Open(filepath.Join(cfg.DataDir, "sentinel.db"))
	if err != nil {
		return nil, err
	}
	s, err := newWithDB(cfg, db)
	if err != nil {
		db.Close()
	}
	return s, err
}

func newWithDB(cfg Config, db *sql.DB) (*Server, error) {
	if err := store.Migrate(db, "core", coreMigrations); err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, db: db, bus: core.NewBus(), budget: core.NewBudget(), fields: map[string]core.Field{}}
	s.hostname, _ = os.Hostname()
	var err error
	if s.settings, err = openSettings(db, cfg.DataDir, s.defaultFor); err != nil {
		return nil, err
	}
	s.log = &logger{level: func() string { return store.String(s.settings.store, "core.log_level", "info") }, ingest: s.ingestLines}
	discard := func(lines []core.LogLine) { s.dropped.Add(int64(len(lines))) }
	s.ingest.Store(&discard)
	s.ts = &tailscale{}
	ts := s.ts
	core.Hooks.TailnetHost = func() string { return ts.get().Host }
	listen := slices.Clone(cfg.Listen)
	core.Hooks.Listen = func() []string { return listen }
	s.compat = newLiveCompat(s.bus)
	s.addSections(coreSections())
	// Idioma de lo que el server manda afuera (notificaciones); la UI lo lee de /api/core/info.
	if err := core.SetCatalog(web.APIEN); err != nil {
		return nil, fmt.Errorf("catálogo de traducciones: %w", err)
	}
	setLang := func(string) { core.SetLang(store.String(s.settings.store, "core.language", "es")) }
	setLang("")
	s.settings.store.OnChange("core.language", setLang)
	return s, nil
}

// Env es lo que recibe cada módulo al crearse.
func (s *Server) Env() core.Env {
	return core.Env{
		DB: s.db, Bus: s.bus, Settings: s.settings.store, DataDir: s.cfg.DataDir,
		Log: s.log, Prune: s.budget, Ingest: s.ingestLines,
	}
}

// SetIngest conecta el módulo logs. Hasta entonces las líneas se descartan y se cuentan.
func (s *Server) SetIngest(fn func([]core.LogLine)) { s.ingest.Store(&fn) }

func (s *Server) ingestLines(lines []core.LogLine) {
	if len(lines) > 0 {
		(*s.ingest.Load())(lines)
	}
}

func (s *Server) DB() *sql.DB      { return s.db }
func (s *Server) Close() error     { return s.db.Close() }
func (s *Server) Log() core.Logger { return s.log }

func (s *Server) addSections(secs []core.Section) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sec := range secs {
		s.sections = append(s.sections, sec)
		for _, f := range sec.Fields {
			s.fields[f.Key] = f
		}
	}
}

func (s *Server) defaultFor(key string) (json.RawMessage, bool) {
	s.mu.RLock()
	f, ok := s.fields[key]
	s.mu.RUnlock()
	if !ok || f.Default == nil {
		return nil, false
	}
	raw, err := json.Marshal(f.Default)
	return raw, err == nil
}

// Register junta los settings de los módulos y arma el handler HTTP con todas las rutas.
func (s *Server) Register(mods []core.Module) http.Handler {
	s.mu.Lock()
	s.modules = mods
	s.mu.Unlock()
	for _, m := range mods {
		s.addSections(m.Settings())
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/core/info", s.handleInfo)
	mux.HandleFunc("GET /api/core/settings", s.handleGetSettings)
	mux.HandleFunc("PUT /api/core/settings", s.handlePutSettings)
	mux.HandleFunc("PUT /api/core/secret", s.handlePutSecret)
	mux.HandleFunc("GET /api/core/storage", s.handleStorage)
	mux.HandleFunc("GET /api/stream", s.handleStream)
	mux.HandleFunc("GET /api/live", s.compat.handle)
	for _, m := range mods {
		m.Routes(mux)
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "no existe")
	})
	mux.Handle("/", uiHandler())
	return s.hostCheck(utf8Check(mux))
}

// Run sirve hasta que se cancela ctx: escucha, arranca los módulos y los loops del core.
func (s *Server) Run(ctx context.Context, mods []core.Module) error {
	if len(s.cfg.Listen) == 0 {
		return errors.New("sin direcciones para escuchar")
	}
	h := s.Register(mods)
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	var lns []net.Listener
	for i, addr := range s.cfg.Listen {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			if i == 0 {
				return fmt.Errorf("no se pudo escuchar en %s (¿ya está corriendo?): %w", addr, err)
			}
			s.log.Log("warn", "core", "no se pudo escuchar en una dirección extra", "addr", addr, "err", err)
			continue
		}
		lns = append(lns, ln)
	}
	ctx, cancel := context.WithCancel(ctx)
	// Los pedidos heredan este contexto: al apagar se cortan los streams SSE (que no terminan
	// solos) y Shutdown no espera 5 s para salir con error (systemd lo marcaba como fallido).
	srv.BaseContext = func(net.Listener) context.Context { return ctx }
	defer cancel()
	go s.ts.loop(ctx)
	go s.budgetLoop(ctx)
	var wg sync.WaitGroup
	for _, m := range mods {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					s.log.Log("error", m.Name(), "el módulo se cayó", "panic", fmt.Sprint(r))
				}
			}()
			if err := m.Start(ctx); err != nil && ctx.Err() == nil {
				s.log.Log("error", m.Name(), "el módulo terminó con error", "err", err)
			}
		}()
	}
	errc := make(chan error, len(lns))
	for _, ln := range lns {
		go func() { errc <- srv.Serve(ln) }()
	}
	s.log.Log("info", "core", "escuchando", "version", s.cfg.Version, "addrs", len(lns))
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			cancel()
			return err
		}
	}
	cancel()
	shut, c2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer c2()
	err := srv.Shutdown(shut)
	// Los módulos guardan su minuto en curso al terminar: esperarlos antes de cerrar la base.
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-shut.Done():
	}
	s.log.Log("info", "core", "detenido")
	return err
}

// ---------- cuerpos JSON en UTF-8 ----------

// utf8Check rechaza los cuerpos JSON que no son UTF-8 válido. encoding/json cambiaría cada
// byte inválido por U+FFFD y el texto (por ejemplo, la descripción de una app mandada desde
// una consola de Windows con otra codificación) quedaría guardado con "�".
func utf8Check(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.Header.Get("Content-Encoding") == "" &&
			strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			b, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody+1))
			r.Body.Close()
			if err != nil {
				writeErr(w, http.StatusBadRequest, "no se pudo leer el cuerpo")
				return
			}
			if len(b) > maxJSONBody {
				writeErr(w, http.StatusRequestEntityTooLarge, "cuerpo demasiado grande")
				return
			}
			if !utf8.Valid(b) {
				writeErr(w, http.StatusBadRequest, "el cuerpo no es UTF-8: mandalo con esa codificación")
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(b))
		}
		next.ServeHTTP(w, r)
	})
}

// maxJSONBody: ningún JSON de la API llega a esto (el más grande es el push de un agente).
const maxJSONBody = 8 << 20

// ---------- chequeo del header Host ----------

// hostCheck rechaza los pedidos cuyo Host no es de este equipo: evita que una página ajena
// lea la API por DNS rebinding.
func (s *Server) hostCheck(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostAllowed(r.Host) {
			writeErr(w, http.StatusForbidden, "host no permitido")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) hostAllowed(hostport string) bool {
	name := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		name = h
	}
	name = strings.TrimSuffix(strings.ToLower(strings.Trim(name, "[]")), ".")
	switch name {
	case "localhost", "127.0.0.1", "::1":
		return true
	case "":
		return false
	}
	for _, addr := range s.cfg.Listen {
		if h, _, err := net.SplitHostPort(addr); err == nil && strings.EqualFold(h, name) && net.ParseIP(h) != nil {
			return true
		}
	}
	for _, h := range store.List(s.settings.store, "core.allowed_hosts") {
		if strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(h), "."), name) {
			return true
		}
	}
	return s.ts.allows(name)
}

// ---------- endpoints core ----------

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	names := make([]string, 0, len(s.modules))
	for _, m := range s.modules {
		names = append(names, m.Name())
	}
	s.mu.RUnlock()
	var tn any
	if st := s.ts.get(); st.Host != "" {
		tn = map[string]string{"suffix": st.Suffix, "host": st.Host}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version": s.cfg.Version, "hostname": s.hostname, "tailnet": tn, "modules": names,
		"ingest_dropped": s.dropped.Load(), "lang": core.Lang(),
	})
}

func (s *Server) handleStorage(w http.ResponseWriter, r *http.Request) {
	total, free, err := store.Size(r.Context(), s.db)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	shares, sizes, _ := s.budget.Parts()
	type mod struct {
		Name  string  `json:"name"`
		Share float64 `json:"share"`
		Bytes int64   `json:"bytes"`
	}
	mods := []mod{}
	for name, share := range shares {
		var b int64
		if f := sizes[name]; f != nil {
			b = f()
		}
		mods = append(mods, mod{name, share, b})
	}
	slices.SortFunc(mods, func(a, b mod) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{
		"max_bytes": s.maxBytes(), "used_bytes": total - free, "file_bytes": total, "modules": mods,
	})
}

// handleStream es el SSE: cada evento del bus va como `event: <topic>` + `data: <core.Event>`.
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	var prefixes []string
	for _, t := range strings.Split(r.URL.Query().Get("topics"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			prefixes = append(prefixes, t)
		}
	}
	rc := http.NewResponseController(w)
	rc.SetWriteDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, ": hola\n\n")
	if rc.Flush() != nil {
		return
	}
	ch, unsub := s.bus.Subscribe(prefixes...)
	defer unsub()
	keep := time.NewTicker(keepalive)
	defer keep.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-keep.C:
			fmt.Fprint(w, ": keepalive\n\n")
		case e := <-ch:
			b, err := json.Marshal(e)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Topic, b)
		}
		if rc.Flush() != nil {
			return
		}
	}
}

var keepalive = 15 * time.Second

// ---------- respuestas ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
