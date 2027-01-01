package hosts

// Actualizar los agentes desde la UI. POST /api/hosts/{id}/agent-update marca el pedido; en
// la respuesta de cada push de ese agente va AgentResponse.Update con la versión hasta que el
// agente vuelve con ella (hecho), informa un error (update_error) o pasa updateTimeout
// (fallido). Cada cambio sale en el topic hosts.agent_update y en el log de Sentinel (los
// fallos como error, así quedan en Logs).
//
// Al día o atrasado se decide contra core.AgentVersion (Summary.Required): la última versión
// que cambió algo del agente, así una versión que solo toca la web no marca a los agentes.
// Lo que se instala con el Update (Summary.Latest) es la última versión: la del server (se
// publican juntos, con el mismo tag), que trae un agente igual o más nuevo que el pedido. Con el
// setting hosts.agent_latest_github se toma además el último release de GitHub, consultado
// como mucho cada 6 h; si no hay red o no responde, queda la del server.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

const (
	updateTimeout = 10 * time.Minute
	latestEvery   = 6 * time.Hour
	// TopicAgentUpdate: {id, name, version, state, error} en cada cambio de un pedido.
	TopicAgentUpdate = "hosts.agent_update"

	updUpdating = "updating"
	updDone     = "done"
	updFailed   = "failed"
)

const releaseURL = "https://api.github.com/repos/MartinSchubert04/sentinel/releases/latest"

// AgentUpdate es el último pedido de actualización de un agente.
type AgentUpdate struct {
	Version   string `json:"version"`            // la pedida (X.Y.Z; en una placa, la del firmware)
	Firmware  string `json:"firmware,omitempty"` // id del firmware pedido (solo placas)
	State     string `json:"state"`              // updating | done | failed
	Error     string `json:"error,omitempty"`    // por qué falló
	Requested int64  `json:"requested"`
	Finished  int64  `json:"finished,omitempty"`
}

// errUpdate es un pedido que no se puede hacer, con su código HTTP.
type errUpdate struct {
	code int
	msg  string
}

func (e errUpdate) Error() string { return e.msg }

// manualHint es lo que hay que correr a mano, según el sistema.
func manualHint(os string) string {
	if os == "windows" {
		return `& "$env:ProgramFiles\Sentinel\sentinel.exe" agent update (PowerShell como administrador)`
	}
	return "sudo sentinel agent update"
}

// latestLocked es la versión que instala el Update.
func (m *Module) latestLocked() string {
	if m.ghLatest != "" && store.Bool(m.env.Settings, "hosts.agent_latest_github", false) &&
		core.CompareSemver(m.ghLatest, core.Version) > 0 {
		return m.ghLatest
	}
	return core.TrimV(core.Version)
}

// loadUpdates lee los pedidos guardados (al arrancar).
func (m *Module) loadUpdates() error {
	rows, err := m.env.DB.Query(`SELECT id, version, state, error, requested, finished, firmware FROM hosts_updates`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		u := &AgentUpdate{}
		if err := rows.Scan(&id, &u.Version, &u.State, &u.Error, &u.Requested, &u.Finished, &u.Firmware); err != nil {
			return err
		}
		m.updates[id] = u
	}
	return rows.Err()
}

func (m *Module) saveUpdate(id string, u AgentUpdate) {
	_, err := m.env.DB.Exec(`INSERT INTO hosts_updates(id, version, state, error, requested, finished, firmware) VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET version=excluded.version, state=excluded.state, error=excluded.error,
		requested=excluded.requested, finished=excluded.finished, firmware=excluded.firmware`, id, u.Version, u.State, u.Error, u.Requested, u.Finished, u.Firmware)
	if err != nil {
		m.env.Log.Log("warn", "hosts", "no se pudo guardar el pedido de update", "id", id, "err", err)
	}
}

// updChange es un cambio de estado de un pedido, para guardar y avisar fuera del lock.
type updChange struct {
	id, name string
	u        AgentUpdate
}

func (m *Module) nameLocked(id string) string {
	if n := m.names[id]; n != "" {
		return n
	}
	if h := m.hosts[id]; h != nil && h.Hostname != "" {
		return h.Hostname
	}
	return id
}

// requestUpdate marca el pedido de actualizar el agente id a la última versión.
func (m *Module) requestUpdate(id string) (Summary, error) {
	now := m.now()
	m.mu.Lock()
	h := m.hosts[id]
	var err error
	switch {
	case id == LocalID:
		err = errUpdate{400, "el server no tiene agente propio: se actualiza con el deploy"}
	case h == nil:
		err = errUpdate{404, "host desconocido"}
	case m.kinds[id] == kindDevice:
		err = errUpdate{400, "es una placa: elegí un firmware para instalar"}
	}
	if err != nil {
		m.mu.Unlock()
		return Summary{}, err
	}
	s := m.summaryLocked(h, now)
	latest := m.latestLocked()
	cur := m.updates[id]
	switch {
	case cur != nil && cur.State == updUpdating:
		m.mu.Unlock()
		return s, nil // ya está pedido: no se repite
	case !s.Online:
		err = errUpdate{409, "el host está offline: pedilo cuando vuelva"}
	case h.SelfUpdate == nil:
		err = errUpdate{409, "este agente es anterior al auto-update: necesita un update manual una vez: " + manualHint(h.OS)}
	case !*h.SelfUpdate:
		err = errUpdate{409, "este agente necesita un update manual una vez: " + manualHint(h.OS)}
	case core.CompareSemver(h.Version, latest) >= 0:
		err = errUpdate{409, "ya está en la última versión (" + latest + ")"}
	}
	if err != nil {
		m.mu.Unlock()
		return Summary{}, err
	}
	u := AgentUpdate{Version: latest, State: updUpdating, Requested: now.Unix()}
	m.updates[id] = &u
	s = m.summaryLocked(h, now)
	ch := updChange{id, m.nameLocked(id), u}
	m.mu.Unlock()
	m.announce(ch, h.Version)
	m.env.Bus.Publish(TopicLive(id), s)
	return s, nil
}

// stepUpdateLocked avanza el pedido de un agente con lo que trajo su push (p) o, sin push
// (p nil), solo por tiempo. Devuelve la versión a pedirle al agente ("" = nada) y el cambio
// de estado, si hubo.
func (m *Module) stepUpdateLocked(id string, p *core.AgentPayload, now time.Time) (string, *updChange) {
	u := m.updates[id]
	if u == nil || u.State != updUpdating {
		return "", nil
	}
	finish := func(state, msg string) (string, *updChange) {
		u.State, u.Error, u.Finished = state, msg, now.Unix()
		return "", &updChange{id, m.nameLocked(id), *u}
	}
	deadline := time.Unix(u.Requested, 0).Add(updateTimeout)
	switch {
	case p != nil && core.CompareSemver(p.Version, u.Version) >= 0:
		return finish(updDone, "")
	case p != nil && p.UpdateError != "":
		return finish(updFailed, truncate(p.UpdateError, 500))
	case now.After(deadline) && u.Firmware != "":
		return finish(updFailed, "la placa no volvió con el firmware nuevo a tiempo")
	case now.After(deadline):
		return finish(updFailed, fmt.Sprintf("el agente no volvió con la versión %s en %d minutos", u.Version, int(updateTimeout.Minutes())))
	}
	if p == nil {
		return "", nil
	}
	return u.Version, nil
}

// expireUpdates marca como fallidos los pedidos vencidos de agentes que no mandan nada.
func (m *Module) expireUpdates() {
	now := m.now()
	var out []updChange
	var sums []Summary
	m.mu.Lock()
	for id := range m.updates {
		if _, ch := m.stepUpdateLocked(id, nil, now); ch != nil {
			out = append(out, *ch)
			if h := m.hosts[id]; h != nil {
				sums = append(sums, m.summaryLocked(h, now))
			}
		}
	}
	m.mu.Unlock()
	for _, ch := range out {
		m.announce(ch, "")
	}
	for _, s := range sums {
		m.env.Bus.Publish(TopicLive(s.ID), s)
	}
}

// announce guarda el pedido y avisa: topic hosts.agent_update y log de Sentinel.
func (m *Module) announce(ch updChange, from string) {
	m.saveUpdate(ch.id, ch.u)
	if ch.u.Firmware != "" && ch.u.State != updUpdating {
		m.installEnd(ch.id, ch.u)
	}
	m.env.Bus.Publish(TopicAgentUpdate, map[string]string{
		"id": ch.id, "name": ch.name, "version": ch.u.Version, "state": ch.u.State, "error": ch.u.Error,
	})
	switch ch.u.State {
	case updUpdating:
		m.env.Log.Log("info", "hosts", "update del agente pedido", "id", ch.id, "from", from, "to", ch.u.Version)
	case updDone:
		m.env.Log.Log("info", "hosts", "agente actualizado", "id", ch.id, "version", ch.u.Version)
	case updFailed:
		m.env.Log.Log("error", "hosts", "falló el update del agente", "id", ch.id, "version", ch.u.Version, "err", ch.u.Error)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// refreshLatest consulta el último release de GitHub si el setting está prendido y pasaron
// 6 h desde la última consulta (salga bien o mal). No bloquea.
func (m *Module) refreshLatest(ctx context.Context) {
	if !store.Bool(m.env.Settings, "hosts.agent_latest_github", false) {
		return
	}
	now := m.now()
	m.mu.Lock()
	if m.ghBusy || now.Sub(m.ghChecked) < latestEvery {
		m.mu.Unlock()
		return
	}
	m.ghBusy, m.ghChecked = true, now
	url := m.releaseURL
	m.mu.Unlock()
	go func() {
		tag, err := fetchLatest(ctx, url)
		m.mu.Lock()
		m.ghBusy = false
		if err == nil {
			m.ghLatest = tag
		}
		m.mu.Unlock()
		if err != nil {
			m.env.Log.Log("warn", "hosts", "no se pudo consultar la última versión en GitHub: se usa la del server", "err", err)
		}
	}()
}

func fetchLatest(ctx context.Context, url string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Sentinel/"+core.Version)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("GitHub respondió %s", resp.Status)
	}
	var rel struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return "", err
	}
	if _, ok := core.ParseSemver(rel.Tag); !ok {
		return "", errors.New("el último release no tiene una versión X.Y.Z")
	}
	return core.TrimV(rel.Tag), nil
}
