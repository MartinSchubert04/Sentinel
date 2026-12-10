package sysinfo

import (
	"io"
	"net"
	"strconv"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Contenedores: la lista (nombre, imagen, estado, salud) se le pide a Docker por su socket
// con un GET mínimo, cada 30 s y solo en el detalle. CPU, memoria y red salen de los cgroups
// de cada contenedor, que es mucho más barato que GET /containers/{id}/stats (tarda ~1 s por
// contenedor porque Docker espera dos muestras).

const dockerSock = "/var/run/docker.sock"

type dockerCache struct {
	list []dockerInfo
	byID map[string]int
	at   time.Time
	ok   bool
}

func (c *dockerCache) refresh(now time.Time) {
	if now.Sub(c.at) < 30*time.Second {
		return
	}
	c.at = now
	list, ok := dockerGet("/containers/json?all=1")
	c.ok = ok
	if !ok {
		c.list, c.byID = nil, nil
		return
	}
	c.list, ok = parseDockerList(list)
	c.ok = ok
	c.byID = make(map[string]int, len(c.list))
	for i, x := range c.list {
		c.byID[x.ID] = i
	}
}

// name devuelve el nombre de un contenedor, o su id corto si Docker no contestó.
func (c *dockerCache) name(id string) string {
	if i, ok := c.byID[id]; ok {
		return c.list[i].Name
	}
	return id[:12]
}

// dockerGet hace un GET por el socket de Docker con HTTP/1.0: Docker contesta sin chunked
// y cierra al terminar, así alcanza con leer hasta el final.
func dockerGet(path string) ([]byte, bool) {
	c, err := net.DialTimeout("unix", dockerSock, 2*time.Second)
	if err != nil {
		return nil, false
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, "GET "+path+" HTTP/1.0\r\nHost: docker\r\n\r\n"); err != nil {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(c, 8<<20))
	if err != nil {
		return nil, false
	}
	code, body := splitHTTP(b)
	return body, code == 200
}

// ctrDirs devuelve id -> carpeta del cgroup de los contenedores corriendo.
func (r *Reader) ctrDirs() map[string]string {
	dirs := map[string]string{}
	for _, base := range []string{cgRoot + "system.slice/", cgRoot + "docker/"} {
		scanDir(base, r.dirBuf, func(name []byte, isDir bool) {
			if !isDir {
				return
			}
			if id := containerID(base + string(name)); id != "" {
				dirs[id] = base + string(name)
			}
		})
	}
	return dirs
}

func (r *Reader) collectContainers(d *detail, out *core.HostDetail, dt float64, now time.Time) {
	dirs := r.ctrDirs()
	if out != nil && (len(dirs) > 0 || exists(dockerSock)) {
		d.docker.refresh(now)
	}
	clear(d.ctrsCur)
	stats := map[string]core.Container{}
	for id, dir := range dirs {
		var cur ctrPrev
		var c core.Container
		if b, ok := readOnce(dir+"/cpu.stat", &r.buf); ok {
			cur.usec = parseCPUStatUsage(b)
		}
		pid := 0
		if b, ok := readOnce(dir+"/cgroup.procs", &r.buf); ok {
			f, _ := field(b, 0)
			pid = int(atou(f))
		}
		hostNet := false
		if i, ok := d.docker.byID[id]; ok {
			hostNet = d.docker.list[i].HostNet
		}
		if pid > 0 && !hostNet {
			if b, ok := readOnce("/proc/"+strconv.Itoa(pid)+"/net/dev", &r.buf); ok {
				parseNetDev(b, func(name []byte, rx, tx uint64) {
					if string(name) != "lo" {
						cur.rx += rx
						cur.tx += tx
					}
				})
			}
		}
		d.ctrsCur[id] = cur
		if out == nil {
			continue
		}
		if prev, ok := d.ctrs[id]; ok && dt > 0 {
			c.CPU = round1(rate(cur.usec, prev.usec, dt) / 1e6 * 100)
			c.NetRX, c.NetTX = rate(cur.rx, prev.rx, dt), rate(cur.tx, prev.tx, dt)
		}
		// Memoria como la muestra docker stats: memory.current menos la caché inactiva.
		if b, ok := readOnce(dir+"/memory.current", &r.buf); ok {
			c.Mem = atou(b)
			if b, ok := readOnce(dir+"/memory.stat", &r.buf); ok {
				c.Mem -= min(parseMemStat(b).InactiveFile, c.Mem)
			}
		}
		if pid > 0 && d.btime > 0 {
			if b, ok := readOnce("/proc/"+strconv.Itoa(pid)+"/stat", &r.buf); ok {
				if s, ok := parsePidStat(b); ok {
					c.Uptime = max(now.Unix()-int64(d.btime+s.Start/clkTck), 0)
				}
			}
		}
		stats[id] = c
	}
	d.ctrs, d.ctrsCur = d.ctrsCur, d.ctrs
	if out == nil {
		return
	}
	if d.docker.ok {
		for _, x := range d.docker.list {
			c := stats[x.ID]
			c.ID, c.Name, c.Image, c.State, c.Health = x.ID[:min(12, len(x.ID))], x.Name, x.Image, x.State, x.Health
			out.Containers = append(out.Containers, c)
			delete(stats, x.ID)
		}
	}
	// Corriendo pero sin datos de Docker (socket sin permiso o contenedor recién creado).
	for id, c := range stats {
		c.ID, c.Name, c.State = id[:12], id[:12], "running"
		out.Containers = append(out.Containers, c)
	}
}

// DockerGet es dockerGet para otros paquetes (el agente lee los logs de los contenedores).
// ok=false si Docker no está o no contestó 200.
func DockerGet(path string) ([]byte, bool) {
	if !exists(dockerSock) {
		return nil, false
	}
	return dockerGet(path)
}
