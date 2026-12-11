package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

// settingsStore implementa core.Store: valores en la tabla settings (JSON por clave) con una
// copia en memoria, y secretos en secrets.json (0600) del DataDir.
type settingsStore struct {
	db         *sql.DB
	secretPath string
	defaults   func(key string) (json.RawMessage, bool)

	mu      sync.RWMutex
	values  map[string]json.RawMessage
	secrets map[string]string
	watch   []watcher

	store *core.Store
}

type watcher struct {
	prefix string
	fn     func(key string)
}

// OpenSettings abre los settings de una base ya migrada, sin servidor (lo usa import-consumo).
func OpenSettings(db *sql.DB, dataDir string) (*core.Store, error) {
	if err := store.Migrate(db, "core", coreMigrations); err != nil {
		return nil, err
	}
	st, err := openSettings(db, dataDir, nil)
	if err != nil {
		return nil, err
	}
	return st.store, nil
}

func openSettings(db *sql.DB, dataDir string, defaults func(string) (json.RawMessage, bool)) (*settingsStore, error) {
	st := &settingsStore{db: db, secretPath: filepath.Join(dataDir, "secrets.json"), defaults: defaults,
		values: map[string]json.RawMessage{}, secrets: map[string]string{}}
	rows, err := db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		st.values[k] = json.RawMessage(v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if b, err := os.ReadFile(st.secretPath); err == nil {
		if err := json.Unmarshal(b, &st.secrets); err != nil {
			return nil, fmt.Errorf("secrets.json inválido: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	st.store = &core.Store{Get: st.get, Set: st.set, Secret: st.secret, SetSecret: st.setSecret, OnChange: st.onChange}
	return st, nil
}

// get devuelve el valor guardado o, si no hay, el Default de su Field.
func (st *settingsStore) get(key string) ([]byte, bool) {
	st.mu.RLock()
	v, ok := st.values[key]
	st.mu.RUnlock()
	if ok {
		return v, true
	}
	if st.defaults != nil {
		return st.defaults(key)
	}
	return nil, false
}

func (st *settingsStore) stored(key string) (json.RawMessage, bool) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	v, ok := st.values[key]
	return v, ok
}

func (st *settingsStore) set(key string, raw []byte) error {
	if !json.Valid(raw) {
		return fmt.Errorf("%s: no es JSON válido", key)
	}
	if _, err := st.db.Exec(`INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, string(raw)); err != nil {
		return err
	}
	st.mu.Lock()
	st.values[key] = append(json.RawMessage{}, raw...)
	st.mu.Unlock()
	st.notify(key)
	return nil
}

func (st *settingsStore) notify(key string) {
	st.mu.RLock()
	var fns []func(string)
	for _, w := range st.watch {
		if strings.HasPrefix(key, w.prefix) {
			fns = append(fns, w.fn)
		}
	}
	st.mu.RUnlock()
	for _, fn := range fns {
		fn(key)
	}
}

func (st *settingsStore) onChange(prefix string, fn func(string)) {
	st.mu.Lock()
	st.watch = append(st.watch, watcher{prefix, fn})
	st.mu.Unlock()
}

func (st *settingsStore) secret(key string) (string, bool) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	v, ok := st.secrets[key]
	return v, ok && v != ""
}

// setSecret guarda (o borra, con value vacío) y reescribe secrets.json de una sola vez.
func (st *settingsStore) setSecret(key, value string) error {
	st.mu.Lock()
	if value == "" {
		delete(st.secrets, key)
	} else {
		st.secrets[key] = value
	}
	b, err := json.MarshalIndent(st.secrets, "", "  ")
	st.mu.Unlock()
	if err != nil {
		return err
	}
	tmp := st.secretPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	os.Chmod(tmp, 0o600)
	if err := os.Rename(tmp, st.secretPath); err != nil {
		return err
	}
	st.notify(key)
	return nil
}

// ---------- validación ----------

// validate revisa un valor contra su Field y lo devuelve normalizado (por ejemplo, una
// duración "10m" pasa a 600 segundos).
func validate(f core.Field, raw json.RawMessage) (json.RawMessage, error) {
	num := func() (float64, error) {
		var n float64
		if json.Unmarshal(raw, &n) != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, errors.New("tiene que ser un número")
		}
		return n, nil
	}
	rng := func(n float64) error {
		if f.Min != nil && n < *f.Min {
			return fmt.Errorf("el mínimo es %v", *f.Min)
		}
		if f.Max != nil && n > *f.Max {
			return fmt.Errorf("el máximo es %v", *f.Max)
		}
		return nil
	}
	switch f.Type {
	case "number", "bytes":
		n, err := num()
		if err != nil {
			return nil, err
		}
		if f.Type == "bytes" && (n < 0 || n != math.Trunc(n)) {
			return nil, errors.New("tiene que ser una cantidad entera de bytes")
		}
		return raw, rng(n)
	case "duration":
		// En segundos; también se acepta texto como "30s", "10m" o "1h30m".
		n, err := num()
		if err != nil {
			var s string
			if json.Unmarshal(raw, &s) != nil {
				return nil, errors.New("tiene que ser una duración en segundos o como \"10m\"")
			}
			d, perr := time.ParseDuration(strings.TrimSpace(s))
			if perr != nil {
				return nil, errors.New("duración inválida (ejemplos: 30s, 10m, 1h)")
			}
			n = d.Seconds()
		}
		if n < 0 {
			return nil, errors.New("no puede ser negativa")
		}
		if err := rng(n); err != nil {
			return nil, err
		}
		return json.Marshal(n)
	case "bool":
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return nil, errors.New("tiene que ser verdadero o falso")
		}
		return raw, nil
	case "text", "url", "select":
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil, errors.New("tiene que ser texto")
		}
		s = strings.TrimSpace(s)
		if f.Type == "url" && s != "" {
			u, err := url.Parse(s)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return nil, errors.New("tiene que ser una URL http:// o https://")
			}
		}
		if f.Type == "select" && !slices.ContainsFunc(f.Options, func(o core.Option) bool { return o.Value == s }) {
			return nil, errors.New("opción inválida")
		}
		return json.Marshal(s)
	case "list":
		var l []string
		if json.Unmarshal(raw, &l) != nil {
			return nil, errors.New("tiene que ser una lista de textos")
		}
		out := []string{}
		for _, s := range l {
			if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
		return json.Marshal(out)
	case "secret":
		return nil, errors.New("los secretos se guardan con PUT /api/core/secret")
	}
	return nil, fmt.Errorf("tipo de campo desconocido %q", f.Type)
}

// ---------- endpoints ----------

func (s *Server) settingsBody() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	values, secrets := map[string]json.RawMessage{}, map[string]bool{}
	for k, f := range s.fields {
		if f.Type == "secret" {
			_, secrets[k] = s.settings.store.Secret(k)
			continue
		}
		if v, ok := s.settings.stored(k); ok {
			values[k] = v
		} else if f.Default != nil {
			values[k], _ = json.Marshal(f.Default)
		}
	}
	return map[string]any{"sections": s.sections, "values": values, "secrets": secrets}
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.settingsBody())
}

// handlePutSettings valida todo antes de guardar: si un campo está mal no se guarda ninguno.
func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var in map[string]json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	errs, ok := map[string]string{}, map[string]json.RawMessage{}
	s.mu.RLock()
	for k, raw := range in {
		f, found := s.fields[k]
		if !found {
			errs[k] = "setting desconocido"
			continue
		}
		v, err := validate(f, raw)
		if err != nil {
			errs[k] = err.Error()
			continue
		}
		ok[k] = v
	}
	s.mu.RUnlock()
	if len(errs) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "hay campos inválidos", "errors": errs})
		return
	}
	for k, v := range ok {
		if err := s.settings.store.Set(k, v); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.log.Log("info", "core", "setting cambiado", "key", k)
	}
	writeJSON(w, http.StatusOK, s.settingsBody())
}

// handlePutSecret: la clave tiene que ser un Field secret o empezar con el nombre de un
// módulo (por ejemplo power.plug.<id>.local_key).
func (s *Server) handlePutSecret(w http.ResponseWriter, r *http.Request) {
	var in struct{ Key, Value string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil || in.Key == "" {
		writeErr(w, http.StatusBadRequest, "hace falta {key, value}")
		return
	}
	if !s.secretKeyAllowed(in.Key) {
		writeErr(w, http.StatusBadRequest, "clave de secreto desconocida")
		return
	}
	if err := s.settings.store.SetSecret(in.Key, strings.TrimSpace(in.Value)); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_, set := s.settings.store.Secret(in.Key)
	s.log.Log("info", "core", "secreto actualizado", "key", in.Key, "cargado", set)
	writeJSON(w, http.StatusOK, map[string]any{"key": in.Key, "set": set})
}

func (s *Server) secretKeyAllowed(key string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if f, ok := s.fields[key]; ok {
		return f.Type == "secret"
	}
	if strings.HasPrefix(key, "core.") {
		return false
	}
	for _, m := range s.modules {
		if strings.HasPrefix(key, m.Name()+".") {
			return true
		}
	}
	return false
}

// ---------- settings del core ----------

func ptr(f float64) *float64 { return &f }

func coreSections() []core.Section {
	return []core.Section{{
		ID: "core", Title: "General",
		Help: "Acceso a Sentinel, tamaño de la base, nivel del log e idioma.",
		Fields: []core.Field{
			{
				Key: "core.allowed_hosts", Label: "Nombres permitidos", Type: "list",
				Help: "Nombres o IPs por los que se puede entrar a Sentinel, además de localhost, las IPs " +
					"donde escucha y los nombres de Tailscale de este equipo (esos se leen solos de " +
					"`tailscale status`). Un pedido con otro nombre en el header Host recibe 403: así una " +
					"página ajena no puede leer la API con DNS rebinding. Agregá acá, por ejemplo, " +
					"host.docker.internal para Home Assistant. El cambio vale al instante.",
				Default: []string{},
			},
			{
				Key: "core.db_max_bytes", Label: "Tamaño máximo de la base", Type: "bytes",
				Help: "Tope de la base de datos. Cada 10 minutos se revisa: si se pasa, se borra lo más " +
					"viejo de los módulos que más se pasaron de su parte y se devuelve el espacio al " +
					"disco. Si lo bajás, en la próxima revisión se borran datos viejos hasta entrar.",
				Default: int64(1 << 30), Min: ptr(64 << 20), Unit: "B",
			},
			{
				Key: "core.log_level", Label: "Log level", Type: "select",
				Help: "Desde qué nivel se anotan los mensajes de Sentinel (en journald y en la sección " +
					"Logs). En \"debug\" se anota mucho más; sirve para buscar un problema. Vale al instante.",
				Default: "info",
				Options: []core.Option{{Value: "debug", Label: "Debug"}, {Value: "info", Label: "Info"}, {Value: "warn", Label: "Warn"}, {Value: "error", Label: "Error"}},
			},
			{
				Key: "core.language", Label: "Idioma", Type: "select",
				Help: "Idioma de la interfaz y de las notificaciones de alertas. Al guardarlo, la página se " +
					"recarga en el idioma nuevo (y las demás pestañas abiertas, la próxima vez que se " +
					"conecten). Lo que ya quedó guardado (alertas y hallazgos viejos) se traduce al mostrarlo.",
				Default: "es",
				Options: []core.Option{{Value: "es", Label: "Español"}, {Value: "en", Label: "English"}},
			},
		},
	}}
}
