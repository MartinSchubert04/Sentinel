package agent

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/sysinfo"
)

// dockerLogs lee los logs de los contenedores que corren (ver docker.go). No guarda nada en
// disco: al arrancar (o al volver a pedir logs el server) sigue desde ese momento, y un
// contenedor que arranca después se lee desde su arranque.
type dockerLogs struct {
	host     string
	on       bool
	since    int64 // ns: cuándo se empezó a leer
	ctrs     map[string]*ctrLog
	queue    []core.LogLine
	lastPoll time.Time
	warned   bool
}

type ctrLog struct {
	name, image string
	tty         bool
	read        bool  // el driver se puede leer por la API (json-file, local)
	last        int64 // ns de la última línea leída
}

func newDockerLogs(host string) *dockerLogs { return &dockerLogs{host: host} }

func (d *dockerLogs) start() {
	if d.on {
		return
	}
	d.on, d.since, d.ctrs, d.lastPoll = true, time.Now().UnixNano(), map[string]*ctrLog{}, time.Time{}
}

func (d *dockerLogs) stop() {
	d.on, d.ctrs = false, nil
	clear(d.queue)
	d.queue = d.queue[:0]
}

// available: hay Docker en este equipo.
func (d *dockerLogs) available() bool {
	_, ok := sysinfo.DockerGet("/_ping")
	return ok
}

// drain agrega a dst lo que espera, hasta que dst tenga max líneas; si toca, antes le pide
// a Docker lo nuevo.
func (d *dockerLogs) drain(dst []core.LogLine, max int) []core.LogLine {
	if !d.on {
		return dst
	}
	if now := time.Now(); now.Sub(d.lastPoll) >= dockerEvery {
		d.lastPoll = now
		d.poll()
	}
	n := min(len(d.queue), max-len(dst))
	if n <= 0 {
		return dst
	}
	dst = append(dst, d.queue[:n]...)
	rest := copy(d.queue, d.queue[n:])
	clear(d.queue[rest:])
	d.queue = d.queue[:rest]
	return dst
}

func (d *dockerLogs) poll() {
	body, ok := sysinfo.DockerGet("/containers/json")
	if !ok {
		return
	}
	var list []struct {
		ID    string `json:"Id"`
		Names []string
		Image string
	}
	if json.Unmarshal(body, &list) != nil {
		return
	}
	seen := make(map[string]bool, len(list))
	for _, c := range list {
		seen[c.ID] = true
		cl := d.ctrs[c.ID]
		if cl == nil {
			cl = d.inspect(c.ID)
			if cl == nil {
				continue
			}
			cl.image = c.Image
			d.ctrs[c.ID] = cl
		}
		if cl.read {
			d.read(c.ID, cl)
		}
	}
	for id := range d.ctrs {
		if !seen[id] {
			delete(d.ctrs, id)
		}
	}
}

func (d *dockerLogs) inspect(id string) *ctrLog {
	body, ok := sysinfo.DockerGet("/containers/" + id + "/json")
	if !ok {
		return nil
	}
	var in struct {
		Name       string
		Config     struct{ Tty bool }
		State      struct{ StartedAt string }
		HostConfig struct {
			LogConfig struct{ Type string }
		}
	}
	if json.Unmarshal(body, &in) != nil {
		return nil
	}
	cl := &ctrLog{name: strings.TrimPrefix(in.Name, "/"), tty: in.Config.Tty, last: d.since}
	switch in.HostConfig.LogConfig.Type {
	case "json-file", "local", "":
		cl.read = true
	}
	// Arrancó después de que empezamos a leer: desde su arranque.
	if t, err := time.Parse(time.RFC3339Nano, in.State.StartedAt); err == nil && t.UnixNano() > d.since {
		cl.last = t.UnixNano() - 1
	}
	return cl
}

func (d *dockerLogs) read(id string, cl *ctrLog) {
	since := strconv.FormatInt(cl.last/1e9, 10) + "." + strconv.FormatInt(cl.last%1e9+1e9, 10)[1:]
	body, ok := sysinfo.DockerGet("/containers/" + id + "/logs?stdout=1&stderr=1&timestamps=1&tail=" +
		strconv.Itoa(dockerTail) + "&since=" + since)
	if !ok {
		return
	}
	parseDockerLogs(body, cl.tty, func(ts int64, stderr bool, msg string) {
		if ts <= cl.last {
			return // since incluye la última que ya se leyó
		}
		cl.last = ts
		if len(d.queue) >= dockerQueueMax {
			if !d.warned {
				logf("logs: demasiadas líneas de Docker esperando; se descartan las que sobran")
				d.warned = true
			}
			return
		}
		d.queue = append(d.queue, dockerLine(d.host, cl.name, cl.image, ts, stderr, msg))
	})
}
