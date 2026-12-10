package security

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// Severidades. "ok" es el resultado de un chequeo que no encontró nada.
const (
	sevOK   = "ok"
	sevInfo = "info"
	sevWarn = "warn"
	sevCrit = "crit"
	resSkip = "skip"  // no aplica o no se pudo mirar sin cambiar nada
	resErr  = "error" // falló al mirar
)

var sevRank = map[string]int{sevOK: 0, sevInfo: 1, sevWarn: 2, sevCrit: 3}

// Categorías, en el orden de la UI.
const (
	catServer    = "server"
	catDocker    = "docker"
	catNet       = "net"
	catTailscale = "tailscale"
	catHome      = "home"
	catSentinel  = "sentinel"
	catAgents    = "agents"
)

// Estados de un hallazgo.
const (
	stOpen     = "open"
	stResolved = "resolved"
	stAccepted = "accepted"
)

// Finding es un hallazgo (GET /api/security/findings).
type Finding struct {
	ID       string `json:"id"`
	Check    string `json:"check"`
	Category string `json:"category"`
	Host     string `json:"host"`
	Resource string `json:"resource"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Fix      string `json:"fix"`
	Command  string `json:"command,omitempty"`
	Link     string `json:"link,omitempty"`

	FirstSeen      int64  `json:"first_seen"` // ms
	LastSeen       int64  `json:"last_seen"`
	State          string `json:"state"`
	ResolvedAt     int64  `json:"resolved_at,omitempty"`
	AcceptedAt     int64  `json:"accepted_at,omitempty"`
	AcceptedReason string `json:"accepted_reason,omitempty"`

	present bool // apareció en la última corrida de su chequeo
}

// state sale de si sigue apareciendo y si alguien lo aceptó.
func (f *Finding) updateState() {
	switch {
	case !f.present:
		f.State = stResolved
	case f.AcceptedAt > 0:
		f.State = stAccepted
	default:
		f.State = stOpen
	}
}

// findingID es estable: el mismo chequeo, en el mismo host, sobre el mismo recurso.
func findingID(check, host, resource string) string {
	h := sha256.Sum256([]byte(check + "|" + host + "|" + resource))
	return hex.EncodeToString(h[:8])
}

// Check es el resultado de un chequeo en un host (GET /api/security/checks).
type Check struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Host     string `json:"host"`
	Title    string `json:"title"`
	Source   string `json:"source"`
	Result   string `json:"result"` // ok | info | warn | crit | skip | error
	Note     string `json:"note,omitempty"`
	Open     int    `json:"open"`
	RanAt    int64  `json:"ran_at"` // ms
}

// run es lo que devuelve un chequeo al correr en un host: sus hallazgos y una nota. Si Result es
// skip o error, los hallazgos que ya había quedan como están (no se sabe si se arreglaron).
type run struct {
	Check    string
	Category string
	Host     string
	Result   string // "" = sale de los hallazgos (el peor, u ok)
	Note     string
	Findings []Finding
}

// add suma un hallazgo al run con el chequeo, la categoría y el host del run.
func (r *run) add(sev, resource, title, detail, fix, command, link string) {
	r.Findings = append(r.Findings, Finding{Check: r.Check, Category: r.Category, Host: r.Host, Resource: resource,
		Severity: sev, Title: title, Detail: detail, Fix: fix, Command: command, Link: link})
}

func (r *run) skip(note string) *run {
	r.Result, r.Note = resSkip, note
	return r
}

// result es el resultado para mostrar: el pedido o el peor hallazgo.
func (r *run) result() string {
	if r.Result != "" {
		return r.Result
	}
	worst := sevOK
	for _, f := range r.Findings {
		if sevRank[f.Severity] > sevRank[worst] {
			worst = f.Severity
		}
	}
	return worst
}

func newRun(check, category, host string) *run {
	return &run{Check: check, Category: category, Host: host}
}

// ---------- score ----------

// Score calcula el puntaje y la letra con los hallazgos open (los accepted no cuentan).
func Score(crit, warn, info int) (int, string) {
	s := 100 - 25*crit - min(5*warn, warnCap) - min(info, infoCap)
	s = max(s, 0)
	switch {
	case s >= 90:
		return s, "A"
	case s >= 75:
		return s, "B"
	case s >= 60:
		return s, "C"
	case s >= 40:
		return s, "D"
	}
	return s, "F"
}

// Topes por severidad: muchos warn o info no pueden pesar como un crit. Sin critical, la nota
// más baja es C (100 − 35 − 5 = 60).
const (
	warnCap = 35
	infoCap = 5
)

// scoreHow explica el cálculo (va en el resumen para la UI).
const scoreHow = "Empieza en 100 y resta 25 por cada critical, 5 por cada warn (35 como mucho) y 1 por cada info " +
	"(5 como mucho), contando los hallazgos open; los accepted no restan. Sin critical, la nota más baja es C. " +
	"A desde 90, B desde 75, C desde 60, D desde 40 y F debajo de 40."

// Summary es GET /api/security/summary y el topic security.summary.
type Summary struct {
	Score    int            `json:"score"`
	Grade    string         `json:"grade"`
	How      string         `json:"how"`
	Counts   map[string]int `json:"counts"` // ok (checks), info, warn, crit (hallazgos open)
	Accepted int            `json:"accepted"`
	Checks   int            `json:"checks"`
	LastScan *ScanInfo      `json:"last_scan"`
	NextAt   *int64         `json:"next_at"`
	Running  bool           `json:"running"`
	Every    int            `json:"every"` // s
	LANScan  LANScan        `json:"lan_scan"`
	CVE      CVEInfo        `json:"cve"`
	Pending  int            `json:"agents_pending"`
}

type ScanInfo struct {
	Started int64  `json:"started"`
	Ended   int64  `json:"ended"`
	TookMS  int64  `json:"took_ms"`
	Trigger string `json:"trigger"` // start | timer | manual
}

type LANScan struct {
	Available bool   `json:"available"`
	Running   bool   `json:"running"`
	Done      int    `json:"done"`
	Total     int    `json:"total"`
	Started   int64  `json:"started,omitempty"`
	Ended     int64  `json:"ended,omitempty"`
	Error     string `json:"error,omitempty"`
}

type CVEInfo struct {
	Tool    string `json:"tool"` // trivy | grype | ""
	Running bool   `json:"running"`
	LastAt  int64  `json:"last_at,omitempty"`
	Error   string `json:"error,omitempty"`
}

// openRef es un hallazgo open en el topic security.findings (lo usa Alertas).
type openRef struct {
	ID       string `json:"id"`
	Check    string `json:"check"`
	Category string `json:"category"`
	Host     string `json:"host"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Link     string `json:"link,omitempty"`
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}
