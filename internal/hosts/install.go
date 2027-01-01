package hosts

// El paso a paso de una instalación, para verla en vivo. La placa no puede contar cómo va mientras
// baja el firmware (y al reiniciarse pierde sus logs), así que los pasos los pone el server: cuándo
// lo pidió, cuánto bajó, cuándo volvió. Entre medio van los logs que manda la placa.

import (
	"cmp"
	"slices"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// installTail: segundos de logs de la placa que se suman después de terminar (el arranque).
const installTail = 30

// Install es la última instalación de una placa desde que arrancó Sentinel.
type Install struct {
	State    string        `json:"state"` // updating | done | failed
	Firmware string        `json:"firmware"`
	Version  string        `json:"version"`
	Started  int64         `json:"started"`
	Finished int64         `json:"finished,omitempty"`
	Error    string        `json:"error,omitempty"`
	Log      []InstallLine `json:"log"`

	offered, fetched, waiting bool // qué ya se contó
}

type InstallLine struct {
	TS     int64  `json:"ts"` // milisegundos
	Level  string `json:"level"`
	Msg    string `json:"msg"`
	Device bool   `json:"device,omitempty"` // la escribió la placa
}

func TopicInstall(id string) string { return "hosts.install." + id }

func (in *Install) add(l InstallLine) {
	in.Log = append(in.Log, l)
	// Los logs de la placa llegan atrasados: cada línea va en el momento en que pasó.
	slices.SortStableFunc(in.Log, func(a, b InstallLine) int { return cmp.Compare(a.TS, b.TS) })
	if n := len(in.Log) - buildLines; n > 0 {
		in.Log = slices.Clone(in.Log[n:])
	}
}

func copyInstall(in *Install) *Install {
	if in == nil {
		return nil
	}
	c := *in
	c.Log = slices.Clone(in.Log)
	return &c
}

func (m *Module) installOf(host string) *Install {
	m.mu.Lock()
	defer m.mu.Unlock()
	return copyInstall(m.installs[host])
}

// installStep cambia la instalación de ese firmware, si es la última de la placa, y la publica.
func (m *Module) installStep(host, firmware string, fn func(in *Install, say func(level, msg string))) {
	now := m.now().UnixMilli()
	m.mu.Lock()
	in := m.installs[host]
	if in == nil || in.Firmware != firmware {
		m.mu.Unlock()
		return
	}
	changed := false
	fn(in, func(level, msg string) {
		in.add(InstallLine{TS: now, Level: level, Msg: msg})
		changed = true
	})
	snap := copyInstall(in)
	m.mu.Unlock()
	if changed {
		m.env.Bus.Publish(TopicInstall(host), snap)
	}
}

// installEnd anota cómo terminó un pedido.
func (m *Module) installEnd(host string, u AgentUpdate) {
	m.installStep(host, u.Firmware, func(in *Install, say func(level, msg string)) {
		in.State, in.Error, in.Finished = u.State, u.Error, u.Finished
		if u.State == updFailed {
			say("error", u.Error)
		} else {
			say("info", "la placa volvió con el firmware nuevo: instalado")
		}
	})
}

// installPush suma lo que trajo un envío de la placa; offered es si se le volvió a ofrecer el firmware.
func (m *Module) installPush(host string, logs []core.LogLine, offered bool) {
	now := m.now().Unix()
	m.mu.Lock()
	in := m.installs[host]
	if in == nil || (in.State != updUpdating && now > in.Finished+installTail) {
		m.mu.Unlock()
		return
	}
	changed := false
	for _, l := range logs {
		if l.TS >= in.Started*1000 {
			in.add(InstallLine{TS: l.TS, Level: l.Level, Msg: l.Msg, Device: true})
			changed = true
		}
	}
	say := func(msg string) {
		in.add(InstallLine{TS: m.now().UnixMilli(), Level: "info", Msg: msg})
		changed = true
	}
	switch {
	case offered && !in.offered:
		in.offered = true
		say("la placa recibió el pedido")
	case offered && !in.fetched && !in.waiting:
		in.waiting = true
		say("la placa todavía no empezó a bajarlo: puede estar ocupada")
	}
	snap := copyInstall(in)
	m.mu.Unlock()
	if changed {
		m.env.Bus.Publish(TopicInstall(host), snap)
	}
}
