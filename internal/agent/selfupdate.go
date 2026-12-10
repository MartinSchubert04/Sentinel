package agent

import (
	"fmt"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Auto-update pedido por el server (AgentResponse.Update, ver docs/PLAN.md). El agente solo
// acepta una versión X.Y.Z más nueva que la suya; la baja de la release de GitHub de esa
// versión y la verifica con su SHA256SUMS (doUpdate). Cómo se reemplaza y se reinicia depende
// del sistema: selfupdate_linux.go (pedido a una unit de systemd que corre como root) y
// selfupdate_windows.go (el servicio, LocalSystem, lo hace solo).

// Se reemplazan en tests.
var (
	startSelfUpdate = platformSelfUpdate
	checkResult     = platformUpdateResult
)

// updJob sigue el pedido de actualización. Corre en otra goroutine (en Windows baja el
// binario, unos segundos) para no atrasar los pushes; el error va en el push siguiente.
type updJob struct {
	report  bool // mandar self_update (solo en modo agente, no en RunLocal)
	capable bool
	target  string // versión pedida que se está atendiendo ("" = ninguna)
	since   time.Time
	running bool
	done    chan error
	err     string
}

// handle sigue lo que dice la respuesta del server. Un pedido se atiende una vez: si el
// server lo repite, no se vuelve a bajar nada; si deja de pedirlo, se olvida.
func (u *updJob) handle(v string) {
	if v == "" {
		if !u.running {
			u.target, u.err = "", ""
		}
		return
	}
	sv, ok := core.ParseSemver(v)
	norm := v
	if ok {
		norm = fmt.Sprintf("%d.%d.%d", sv[0], sv[1], sv[2])
	}
	if norm == u.target || u.running {
		return
	}
	u.target, u.err, u.since = norm, "", time.Now()
	switch {
	case !u.report:
		return
	case !ok:
		u.err = "el server pidió una versión inválida: tiene que ser X.Y.Z"
		return
	case !u.capable:
		u.err = "este agente no se puede actualizar solo: hace falta correr una vez " + manualUpdateHint
		return
	}
	switch c := core.CompareSemver(norm, core.Version); {
	case c == 0:
		return // ya está: el server lo ve en el próximo push
	case c < 0:
		u.err = fmt.Sprintf("no se baja de versión: el server pidió la %s y este agente es la %s", norm, core.Version)
		return
	}
	u.running = true
	if u.done == nil {
		u.done = make(chan error, 1)
	}
	logf("actualización pedida por el server: %s → %s", core.Version, norm)
	go func() { u.done <- startSelfUpdate(norm) }()
}

// poll junta el resultado sin esperar: el de la goroutine y, en Linux, el que dejó el
// updater de systemd. Devuelve el error a informar ("" si no hay).
func (u *updJob) poll() string {
	if u.running {
		select {
		case err := <-u.done:
			u.running = false
			if err != nil {
				u.err = err.Error()
				logf("actualización: %s", u.err)
			}
		default:
		}
	}
	if !u.running && u.target != "" && u.err == "" {
		if e := checkResult(u.target, u.since); e != "" {
			u.err = e
			logf("actualización: %s", e)
		}
	}
	return u.err
}
