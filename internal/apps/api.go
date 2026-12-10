package apps

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Routes registra las rutas del módulo.
func (m *Module) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/apps", m.handleList)
	mux.HandleFunc("PUT /api/apps/{id}", m.handlePut)
	mux.HandleFunc("POST /api/apps/refresh", m.handleRefresh)
	mux.HandleFunc("GET /api/apps/icon/{id}", m.handleIcon)
}

// List devuelve la lista como la ve la UI (all=true incluye ocultas, paradas y servicios).
func (m *Module) List(all bool) []App {
	m.mu.RLock()
	list := m.list
	m.mu.RUnlock()
	return m.visible(list, all)
}

// GET /api/apps[?all=1]: con link primero, después por nombre.
func (m *Module) handleList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, m.List(isTrue(r.URL.Query().Get("all"))))
}

// POST /api/apps/refresh: descubre ya y devuelve la lista.
func (m *Module) handleRefresh(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	m.Refresh(ctx)
	writeJSON(w, http.StatusOK, m.List(isTrue(r.URL.Query().Get("all"))))
}

// putBody: los campos que vienen se cambian; "" borra el override de ese campo.
type putBody struct {
	Name   *string `json:"name"`
	Desc   *string `json:"desc"`
	Icon   *string `json:"icon"`
	URL    *string `json:"url"`
	Hidden *bool   `json:"hidden"`
}

var reSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// validateOverride revisa y normaliza lo que manda la UI. Devuelve errores por campo.
func validateOverride(b putBody) (map[string]string, putBody) {
	errs := map[string]string{}
	trim := func(p *string) *string {
		if p == nil {
			return nil
		}
		v := strings.TrimSpace(*p)
		return &v
	}
	b.Name, b.Desc, b.Icon, b.URL = trim(b.Name), trim(b.Desc), trim(b.Icon), trim(b.URL)
	if b.Name != nil {
		if strings.ContainsAny(*b.Name, "\r\n") || utf8.RuneCountInString(*b.Name) > 40 {
			errs["name"] = "El nombre va en un renglón y con 40 letras como mucho."
		}
	}
	if b.Desc != nil {
		d := strings.Join(strings.Fields(*b.Desc), " ")
		b.Desc = &d
		switch {
		case strings.ContainsAny(*b.Desc, "\r\n"):
			errs["desc"] = "La descripción va en un solo renglón."
		case len(strings.Fields(d)) > maxDescWords:
			errs["desc"] = "La descripción tiene que tener 5 palabras como mucho."
		case utf8.RuneCountInString(d) > 60:
			errs["desc"] = "La descripción tiene que tener 60 letras como mucho."
		}
	}
	if b.Icon != nil && *b.Icon != "" {
		if strings.Contains(*b.Icon, "://") {
			if !validHTTPURL(*b.Icon) {
				errs["icon"] = "El ícono tiene que ser un slug de dashboard-icons (por ejemplo home-assistant) o una URL http(s) de una imagen."
			}
		} else {
			v := strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(*b.Icon, ".svg"), ".png"))
			b.Icon = &v
			if !reSlug.MatchString(v) {
				errs["icon"] = "El ícono tiene que ser un slug de dashboard-icons (por ejemplo home-assistant) o una URL http(s) de una imagen."
			}
		}
	}
	if b.URL != nil && *b.URL != "" && !validHTTPURL(*b.URL) {
		errs["url"] = "El link tiene que empezar con http:// o https:// y tener un host."
	}
	return errs, b
}

func validHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// PUT /api/apps/{id}: override del usuario.
func (m *Module) handlePut(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	m.mu.RLock()
	_, known := m.overrides[id]
	if !known {
		for _, a := range m.base {
			if a.ID == id {
				known = true
				break
			}
		}
	}
	cur := m.overrides[id]
	m.mu.RUnlock()
	if !known {
		writeErr(w, http.StatusNotFound, "No hay ninguna app con ese id.")
		return
	}
	var body putBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "El cuerpo tiene que ser JSON con name, desc, icon, url o hidden.")
		return
	}
	errs, body := validateOverride(body)
	if len(errs) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Hay campos inválidos.", "errors": errs})
		return
	}
	if body.Name != nil {
		cur.Name = *body.Name
	}
	if body.Desc != nil {
		cur.Desc = *body.Desc
	}
	if body.Icon != nil {
		cur.Icon = *body.Icon
	}
	if body.URL != nil {
		cur.URL = *body.URL
	}
	if body.Hidden != nil {
		cur.Hidden = *body.Hidden
	}
	if err := m.store.save(r.Context(), id, cur); err != nil {
		m.log("error", "no se pudo guardar el cambio de la app", "id", id, "err", err)
		writeErr(w, http.StatusInternalServerError, "No se pudo guardar.")
		return
	}
	m.mu.Lock()
	if cur.empty() {
		delete(m.overrides, id)
	} else {
		m.overrides[id] = cur
	}
	m.mu.Unlock()
	m.apply(r.Context(), false)
	if body.Icon != nil {
		m.trigger() // baja el logo nuevo en la próxima vuelta (enseguida)
	}
	for _, a := range m.List(true) {
		if a.ID == id {
			writeJSON(w, http.StatusOK, a)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "override": cur})
}

// GET /api/apps/icon/{id}: el logo cacheado de la app. 404 si no tiene (la UI dibuja la inicial).
func (m *Module) handleIcon(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	m.mu.RLock()
	key := ""
	for _, a := range m.list {
		if a.ID == id {
			key = a.iconKey
			break
		}
	}
	m.mu.RUnlock()
	if key == "" || !m.icons.serve(w, r, key) {
		writeErr(w, http.StatusNotFound, "Esta app no tiene logo.")
	}
}

func isTrue(s string) bool { return s == "1" || strings.EqualFold(s, "true") }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
