package logs

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// TailPrefix es el comienzo de los topics del tail.
const TailPrefix = "logs.tail."

// TailTopic es el topic del tail para una búsqueda: logs.tail.<base64url del texto>. con un
// punto al final, para que ningún topic sea prefijo de otro (el bus reparte por prefijo).
func TailTopic(q string) string {
	return TailPrefix + base64.RawURLEncoding.EncodeToString([]byte(strings.TrimSpace(q))) + "."
}

// TailEvent es lo que viaja en logs.tail.<filtro>: las líneas nuevas que coinciden (de la más
// vieja a la más nueva) y las repeticiones de líneas ya mandadas.
type TailEvent struct {
	Lines   []Line   `json:"lines"`
	Repeats []Repeat `json:"repeats,omitempty"`
	Skipped int      `json:"skipped,omitempty"` // líneas que no entraron en este evento (más de 500)
}

// publishTail manda las líneas recién guardadas a los filtros que alguien mira. Sin nadie
// suscripto no hace nada.
func (m *Module) publishTail(fresh, repeats []*Line) {
	topics := m.env.Bus.Prefixes(TailPrefix)
	m.tailMu.Lock()
	defer m.tailMu.Unlock()
	if len(topics) == 0 {
		clear(m.tails)
		return
	}
	live := map[string]*Query{}
	for _, t := range topics {
		q, ok := m.tails[t]
		if !ok {
			q = parseTopic(t) // nil si el filtro no se entiende: ese topic no recibe nada
		}
		live[t] = q
	}
	m.tails = live
	for t, q := range live {
		if q == nil {
			continue
		}
		ev := TailEvent{Lines: []Line{}}
		for _, l := range fresh {
			if l.ID != 0 && q.matchMeta(l.Host, l.Source, l.Unit, l.lv) && q.matchText(l.Msg, l.Unit) {
				c := *l // copia: el escritor sigue tocando las suyas
				if c.Repeat <= 1 {
					c.Repeat, c.LastTS = 0, 0
				}
				ev.Lines = append(ev.Lines, c)
			}
		}
		for _, l := range repeats {
			if q.matchMeta(l.Host, l.Source, l.Unit, l.lv) && q.matchText(l.Msg, l.Unit) {
				ev.Repeats = append(ev.Repeats, Repeat{ID: l.ID, Repeat: l.Repeat, LastTS: l.LastTS})
			}
		}
		if len(ev.Lines) == 0 && len(ev.Repeats) == 0 {
			continue
		}
		if n := len(ev.Lines); n > tailMax {
			ev.Skipped = n - tailMax
			ev.Lines = ev.Lines[n-tailMax:]
		}
		m.env.Bus.Publish(t, ev)
		m.env.Bus.Forget(t) // no es un estado: una pestaña nueva no tiene que recibirlo
	}
}

func parseTopic(t string) *Query {
	enc := strings.TrimSuffix(strings.TrimPrefix(t, TailPrefix), ".")
	if !strings.HasSuffix(t, ".") {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return nil
	}
	q, err := ParseQuery(string(raw))
	if err != nil {
		return nil
	}
	q.Since = 0 // en vivo no hay rango
	return q
}

// ---------- HTTP ----------

func (m *Module) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/logs/search", func(w http.ResponseWriter, r *http.Request) {
		req, ok := m.parseRequest(w, r)
		if !ok {
			return
		}
		res, err := m.search(r.Context(), req)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"lines": res.Lines, "next": res.Next, "total": res.Total, "approx": res.Approx,
			"took_ms": res.TookMs, "from": req.from, "to": req.to, "tail": TailTopic(r.URL.Query().Get("q")),
		})
	})
	mux.HandleFunc("GET /api/logs/histogram", func(w http.ResponseWriter, r *http.Request) {
		req, ok := m.parseRequest(w, r)
		if !ok {
			return
		}
		res, err := m.histogram(r.Context(), req)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	mux.HandleFunc("GET /api/logs/facets", func(w http.ResponseWriter, r *http.Request) {
		req, ok := m.parseRequest(w, r)
		if !ok {
			return
		}
		res, err := m.facets(r.Context(), req)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
}

// parseRequest lee q, from, to (ms; por defecto las últimas 24 h), before, limit y tz
// (minutos al este de UTC). since: de la búsqueda achica el rango.
func (m *Module) parseRequest(w http.ResponseWriter, r *http.Request) (request, bool) {
	v := r.URL.Query()
	q, err := ParseQuery(v.Get("q"))
	if err != nil {
		var se *SyntaxError
		if errors.As(err, &se) {
			writeErr(w, http.StatusBadRequest, se.Msg)
		} else {
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return request{}, false
	}
	now := time.Now().UnixMilli()
	req := request{q: q, to: now, limit: 200}
	_, off := time.Now().Zone()
	req.tzOff = int64(off) * 1000
	num := func(name string, dst *int64) bool {
		s := v.Get(name)
		if s == "" {
			return true
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, name+" tiene que ser un número entero positivo")
			return false
		}
		*dst = n
		return true
	}
	var limit, tz int64
	if !num("from", &req.from) || !num("to", &req.to) || !num("before", &req.before) || !num("limit", &limit) {
		return request{}, false
	}
	if s := v.Get("tz"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < -14*60 || n > 14*60 {
			writeErr(w, http.StatusBadRequest, "tz son los minutos al este de UTC (por ejemplo -180)")
			return request{}, false
		}
		tz = n
		req.tzOff = tz * 60_000
	}
	if v.Get("from") == "" {
		req.from = req.to - 24*3600_000
	}
	if q.Since > 0 {
		req.from = max(req.from, req.to-q.Since.Milliseconds())
	}
	if req.from >= req.to {
		writeErr(w, http.StatusBadRequest, "from tiene que ser anterior a to")
		return request{}, false
	}
	if limit > 0 {
		req.limit = int(min(limit, maxLimit))
	}
	return req, true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
