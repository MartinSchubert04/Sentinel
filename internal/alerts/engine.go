package alerts

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

// Alert es una alerta: abierta (Ended == 0) o del historial.
type Alert struct {
	ID       int64    `json:"id"`
	Key      string   `json:"key"` // regla|recurso: una sola abierta por clave
	Rule     string   `json:"rule"`
	RuleName string   `json:"rule_name"`
	Subject  string   `json:"subject"`
	Severity string   `json:"severity"` // info | warn | crit
	Title    string   `json:"title"`
	Text     string   `json:"text"`  // el valor ahora (o el último, si se resolvió)
	Limit    string   `json:"limit"` // el umbral
	Value    *float64 `json:"value"`
	Link     string   `json:"link"` // ruta de la UI
	Started  int64    `json:"started"`
	Ended    int64    `json:"ended,omitempty"`
	AckedAt  int64    `json:"acked_at,omitempty"`
	Notified bool     `json:"notified"` // se avisó por algún canal
	// Silencio de la clave (vale también si vuelve a disparar mientras dure).
	SilencedUntil   int64  `json:"silenced_until,omitempty"`
	SilencedResolve bool   `json:"silenced_resolve,omitempty"`
	State           string `json:"state"` // firing | silenced | acknowledged | resolved

	queued bool // el aviso de que disparó ya está en la cola
}

// track sigue una condición que todavía no disparó (pending) o una alerta abierta que está
// bien (clear), para el "para" y el "resolver después de".
type track struct {
	pending int64 // ms
	clear   int64 // ms
}

type silence struct {
	Until         int64 `json:"until"` // ms
	UntilResolved bool  `json:"until_resolved"`
}

func (s silence) on(now int64) bool { return s.UntilResolved || s.Until > now }

// logLevel: en qué nivel se anota en Logs una alerta que dispara.
var logLevel = map[string]string{"info": "notice", "warn": "warn", "crit": "crit"}

var sevLabel = map[string]string{"info": "Info", "warn": "Aviso", "crit": "Crítica"}

// evaluate corre todas las reglas una vez.
func (m *Module) evaluate() {
	now := m.now()
	ms := now.UnixMilli()
	env := evalEnv{now: now, tempWarn: store.Float(m.env.Settings, "hosts.temp_warn", 80)}
	ra := m.resolveAfter().Milliseconds()
	notifyResolved := store.Bool(m.env.Settings, "alerts.notify_resolved", true)

	m.mu.Lock()
	grace := now.Sub(m.started) < m.graceFor
	seen := map[string]bool{}
	rules := map[string]Rule{}
	var lines []core.LogLine
	var notices []notice
	for _, r := range m.rules {
		rules[r.ID] = r
		if !r.Enabled {
			continue
		}
		conds, ready := m.w.conds(r, env)
		if !ready {
			// Sin datos de la fuente: lo abierto queda como está. Pasado el arranque, si la fuente
			// nunca mandó nada se da por bien (salvo HA desconectado: ahí no se sabe).
			keep := grace || (strings.HasPrefix(r.Kind, "ha_") && m.w.home != nil) || (r.Kind == logsKind && m.w.logs[r.ID] == nil)
			if keep {
				for k := range m.active {
					if strings.HasPrefix(k, r.ID+"|") {
						seen[k] = true
					}
				}
				for k := range m.tracks {
					if strings.HasPrefix(k, r.ID+"|") {
						seen[k] = true
					}
				}
				continue
			}
		}
		for _, c := range conds {
			seen[c.Key] = true
			l, n := m.step(r, c, ms, ra, notifyResolved)
			lines, notices = append(lines, l...), append(notices, n...)
		}
	}
	// Claves sin condición: la regla se apagó o se borró, el recurso ya no está, o está bien.
	for key, a := range m.active {
		if seen[key] {
			continue
		}
		t := m.tracks[key]
		if t == nil {
			t = &track{}
			m.tracks[key] = t
		}
		r, ok := rules[a.Rule]
		if !ok || !r.Enabled {
			l, n := m.resolve(a, ms, "la regla se apagó", notifyResolved)
			lines, notices = append(lines, l...), append(notices, n...)
			continue
		}
		if t.clear == 0 {
			t.clear = ms
		}
		if ms-t.clear >= ra {
			l, n := m.resolve(a, ms, "", notifyResolved)
			lines, notices = append(lines, l...), append(notices, n...)
		}
	}
	for key := range m.tracks {
		if !seen[key] && m.active[key] == nil {
			delete(m.tracks, key)
		}
	}
	// Avisos pendientes: lo que disparó y no está silenciado ni reconocido. Una alerta silenciada
	// por un rato avisa cuando se termina el silencio si sigue abierta.
	for _, a := range m.active {
		if !a.Notified && !a.queued && a.AckedAt == 0 && !m.silence[a.Key].on(ms) {
			a.queued = true
			notices = append(notices, notice{Alert: *a})
		}
	}
	if m.w.appsDirty {
		m.w.appsDirty = false
		m.saveApps()
	}
	m.mu.Unlock()

	if len(lines) > 0 && m.env.Ingest != nil {
		m.env.Ingest(lines)
	}
	for _, n := range notices {
		m.notify.enqueue(n)
	}
	m.publish(false)
}

// step aplica una condición a su clave. Con m.mu tomado.
func (m *Module) step(r Rule, c cond, ms, ra int64, notifyResolved bool) ([]core.LogLine, []notice) {
	t := m.tracks[c.Key]
	if t == nil {
		t = &track{}
		m.tracks[c.Key] = t
	}
	if a := m.active[c.Key]; a != nil {
		a.Title, a.Text, a.Limit, a.Value, a.Link, a.Severity, a.RuleName = c.Title, c.Text, c.Limit, c.Value, c.Link, r.Severity, r.title()
		if !c.Clear {
			t.clear = 0
			return nil, nil
		}
		if t.clear == 0 {
			t.clear = ms
		}
		if ms-t.clear >= ra {
			return m.resolve(a, ms, "", notifyResolved)
		}
		return nil, nil
	}
	if !c.On {
		t.pending = 0
		return nil, nil
	}
	if t.pending == 0 {
		t.pending = ms
		if c.Since > 0 && c.Since < ms {
			t.pending = c.Since
		}
	}
	if ms-t.pending < r.For*1000 {
		return nil, nil
	}
	// Dispara.
	a := &Alert{Key: c.Key, Rule: r.ID, RuleName: r.title(), Subject: c.Subject, Severity: r.Severity, Title: c.Title,
		Text: c.Text, Limit: c.Limit, Value: c.Value, Link: c.Link, Started: ms}
	if err := m.insertAlert(a); err != nil {
		m.log("error", "no se pudo guardar la alerta", "err", err)
	}
	m.active[c.Key] = a
	t.pending, t.clear = 0, 0
	msg := "Alerta: " + a.Title
	if a.Text != "" {
		msg += " (" + a.Text + ")"
	}
	return []core.LogLine{m.logLine(ms, logLevel[a.Severity], msg, a, "firing")}, nil
}

// resolve cierra una alerta abierta. Con m.mu tomado.
func (m *Module) resolve(a *Alert, ms int64, why string, notifyResolved bool) ([]core.LogLine, []notice) {
	a.Ended = ms
	if err := m.updateAlert(a); err != nil {
		m.log("error", "no se pudo guardar la alerta", "err", err)
	}
	delete(m.active, a.Key)
	delete(m.tracks, a.Key)
	if s, ok := m.silence[a.Key]; ok && s.UntilResolved {
		delete(m.silence, a.Key)
		m.deleteSilence(a.Key)
	}
	msg := "Resuelta: " + a.Title + " (duró " + fmtDur((a.Ended-a.Started)/1000)
	if why != "" {
		msg += "; " + why
	}
	msg += ")"
	var ns []notice
	if notifyResolved && (a.Notified || a.queued) {
		ns = append(ns, notice{Alert: *a, Resolved: true})
	}
	return []core.LogLine{m.logLine(ms, "info", msg, a, "resolved")}, ns
}

func (m *Module) logLine(ms int64, level, msg string, a *Alert, state string) core.LogLine {
	return core.LogLine{TS: ms, Host: "server", Source: "sentinel", Unit: name, Level: level, Msg: msg,
		Fields: map[string]string{"rule": a.Rule, "key": a.Key, "severity": a.Severity, "state": state}}
}

// view es la alerta como la ve la UI: con su silencio y su estado. Con m.mu tomado.
func (m *Module) view(a *Alert, ms int64) Alert {
	c := *a
	if c.Ended > 0 {
		c.State = "resolved"
		return c
	}
	if s := m.silence[a.Key]; s.on(ms) {
		c.SilencedUntil, c.SilencedResolve = s.Until, s.UntilResolved
		c.State = "silenced"
	} else if c.AckedAt > 0 {
		c.State = "acknowledged"
	} else {
		c.State = "firing"
	}
	return c
}

// ActiveEvent es el topic alerts.active y GET /api/alerts/active.
type ActiveEvent struct {
	Alerts []Alert `json:"alerts"`
	// Counts: las que disparan sin silenciar ni reconocer, por severidad.
	Counts map[string]int `json:"counts"`
	Total  int            `json:"total"`
	Top    string         `json:"top"` // la severidad más alta de las que cuentan ("" si ninguna)
}

func (m *Module) activeList() ActiveEvent {
	ms := m.now().UnixMilli()
	m.mu.Lock()
	ev := ActiveEvent{Alerts: make([]Alert, 0, len(m.active)), Counts: map[string]int{"info": 0, "warn": 0, "crit": 0}}
	for _, a := range m.active {
		v := m.view(a, ms)
		ev.Alerts = append(ev.Alerts, v)
		if v.State == "firing" {
			ev.Counts[v.Severity]++
			if ev.Top == "" || sevRank[v.Severity] > sevRank[ev.Top] {
				ev.Top = v.Severity
			}
		}
	}
	m.mu.Unlock()
	ev.Total = len(ev.Alerts)
	slices.SortFunc(ev.Alerts, func(a, b Alert) int {
		if d := sevRank[b.Severity] - sevRank[a.Severity]; d != 0 {
			return d
		}
		if a.Started != b.Started {
			if a.Started > b.Started {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Key, b.Key)
	})
	return ev
}

// publish manda alerts.active si cambió algo (siempre, aunque nadie mire: es chico).
func (m *Module) publish(force bool) {
	if m.env.Bus == nil {
		return
	}
	ev := m.activeList()
	b, _ := json.Marshal(ev)
	m.mu.Lock()
	changed := force || string(b) != m.pubSig
	m.pubSig = string(b)
	m.mu.Unlock()
	if changed {
		m.env.Bus.Publish("alerts.active", ev)
	}
}

var errNoAlert = errors.New("no hay una alerta abierta con ese id")

func (m *Module) findActive(id int64) *Alert {
	for _, a := range m.active {
		if a.ID == id {
			return a
		}
	}
	return nil
}

// Silence silencia la clave de una alerta abierta por minutes minutos o hasta que se resuelva;
// minutes == 0 y untilResolved == false quita el silencio.
func (m *Module) Silence(id int64, minutes int, untilResolved bool) (Alert, error) {
	ms := m.now().UnixMilli()
	m.mu.Lock()
	a := m.findActive(id)
	if a == nil {
		m.mu.Unlock()
		return Alert{}, errNoAlert
	}
	if minutes <= 0 && !untilResolved {
		delete(m.silence, a.Key)
		m.deleteSilence(a.Key)
	} else {
		s := silence{UntilResolved: untilResolved}
		if !untilResolved {
			s.Until = ms + int64(minutes)*60_000
		}
		m.silence[a.Key] = s
		m.saveSilence(a.Key, s)
	}
	v := m.view(a, ms)
	m.mu.Unlock()
	m.publish(false)
	m.poke()
	return v, nil
}

// Ack marca una alerta abierta como reconocida (on=false lo deshace). Reconocida no avisa.
func (m *Module) Ack(id int64, on bool) (Alert, error) {
	ms := m.now().UnixMilli()
	m.mu.Lock()
	a := m.findActive(id)
	if a == nil {
		m.mu.Unlock()
		return Alert{}, errNoAlert
	}
	if on {
		a.AckedAt = ms
	} else {
		a.AckedAt = 0
	}
	if err := m.updateAlert(a); err != nil {
		m.log("error", "no se pudo guardar la alerta", "err", err)
	}
	v := m.view(a, ms)
	m.mu.Unlock()
	m.publish(false)
	return v, nil
}

// markNotified anota que la alerta se avisó por al menos un canal.
func (m *Module) markNotified(ids []int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		if a := m.findActive(id); a != nil {
			a.Notified = true
		}
		if m.env.DB != nil {
			m.env.DB.Exec(`UPDATE alerts_history SET notified=1 WHERE id=?`, id)
		}
	}
}

// expireSilences borra los silencios por tiempo que ya pasaron. Con m.mu tomado.
func (m *Module) expireSilences(now time.Time) {
	ms := now.UnixMilli()
	for k, s := range m.silence {
		if !s.on(ms) {
			delete(m.silence, k)
			m.deleteSilence(k)
		}
	}
}
