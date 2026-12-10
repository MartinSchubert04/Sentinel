package netmap

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Quién es quién del lado del server: los contenedores de Docker (por IP y por id) y los
// procesos dueños de cada puerto local (por /proc/net/{tcp,udp}{,6} y /proc/<pid>/fd, como
// hace apps). Se lee solo mientras alguien mira las conexiones o el mapa, con caché corta.

// container es un contenedor corriendo.
type container struct {
	ID      string
	Name    string
	IPs     []string
	HostNet bool
	Project string // com.docker.compose.project
	Service string // com.docker.compose.service
}

const dockerSocket = "/var/run/docker.sock"

// listContainers le pide a Docker la lista por su socket (solo lee).
func listContainers(ctx context.Context) ([]container, error) {
	hc := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", dockerSocket)
		},
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/json", nil)
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Docker respondió %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	return parseContainers(raw)
}

// parseContainers lee la respuesta de GET /containers/json.
func parseContainers(b []byte) ([]container, error) {
	var list []struct {
		ID         string            `json:"Id"`
		Names      []string          `json:"Names"`
		Labels     map[string]string `json:"Labels"`
		HostConfig struct {
			NetworkMode string `json:"NetworkMode"`
		} `json:"HostConfig"`
		NetworkSettings struct {
			Networks map[string]struct {
				IPAddress         string `json:"IPAddress"`
				GlobalIPv6Address string `json:"GlobalIPv6Address"`
			} `json:"Networks"`
		} `json:"NetworkSettings"`
	}
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	out := make([]container, 0, len(list))
	for _, c := range list {
		ct := container{ID: c.ID, Name: c.ID, HostNet: c.HostConfig.NetworkMode == "host",
			Project: c.Labels["com.docker.compose.project"], Service: c.Labels["com.docker.compose.service"]}
		if len(c.Names) > 0 {
			ct.Name = strings.TrimPrefix(c.Names[0], "/")
		}
		for _, n := range c.NetworkSettings.Networks {
			for _, ip := range []string{n.IPAddress, n.GlobalIPv6Address} {
				if ip != "" {
					ct.IPs = append(ct.IPs, ip)
				}
			}
		}
		out = append(out, ct)
	}
	return out, nil
}

// owner es el dueño de un puerto local.
type owner struct {
	Name      string // proceso o contenedor
	Container bool
}

// portOwners devuelve "tcp/puerto" o "udp/puerto" → dueño, para los sockets del espacio de red
// del host. byID traduce ids de contenedor a nombres (procesos de contenedores con red del host).
func portOwners(procRoot string, byID map[string]string) map[string]owner {
	type sk struct {
		proto string
		port  int
	}
	inodes := map[uint64]sk{}
	for _, f := range []string{"tcp", "tcp6", "udp", "udp6"} {
		b, err := os.ReadFile(path.Join(procRoot, "net", f))
		if err != nil {
			continue
		}
		for _, s := range parseProcSockets(b) {
			if s.inode != 0 {
				inodes[s.inode] = sk{strings.TrimSuffix(f, "6"), s.port}
			}
		}
	}
	out := map[string]owner{}
	if len(inodes) == 0 {
		return out
	}
	pids, err := os.ReadDir(procRoot)
	if err != nil {
		return out
	}
	names := map[string]owner{}
	for _, d := range pids {
		pid := d.Name()
		if _, err := strconv.Atoi(pid); err != nil {
			continue
		}
		fdDir := path.Join(procRoot, pid, "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			l, err := os.Readlink(path.Join(fdDir, fd.Name()))
			if err != nil || !strings.HasPrefix(l, "socket:[") {
				continue
			}
			ino, _ := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(l, "socket:["), "]"), 10, 64)
			s, ok := inodes[ino]
			if !ok {
				continue
			}
			key := s.proto + "/" + strconv.Itoa(s.port)
			if _, done := out[key]; done {
				continue
			}
			o, ok := names[pid]
			if !ok {
				o = procOwner(procRoot, pid, byID)
				names[pid] = o
			}
			if o.Name != "" {
				out[key] = o
			}
		}
	}
	return out
}

var reCtrID = regexp.MustCompile(`[0-9a-f]{64}`)

func procOwner(procRoot, pid string, byID map[string]string) owner {
	comm, err := os.ReadFile(path.Join(procRoot, pid, "comm"))
	if err != nil {
		return owner{}
	}
	o := owner{Name: strings.TrimSpace(string(comm))}
	if cg, err := os.ReadFile(path.Join(procRoot, pid, "cgroup")); err == nil {
		s := string(cg)
		if strings.Contains(s, "docker") || strings.Contains(s, "containerd") {
			if id := reCtrID.FindString(s); id != "" {
				if n, ok := byID[id]; ok {
					return owner{Name: n, Container: true}
				}
			}
		}
	}
	return o
}

type procSock struct {
	port  int
	inode uint64
}

// parseProcSockets lee /proc/net/tcp y compañía: puerto local e inodo de cada socket.
func parseProcSockets(data []byte) []procSock {
	var out []procSock
	sc := bufio.NewScanner(bytes.NewReader(data))
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		f := strings.Fields(sc.Text())
		if len(f) < 10 {
			continue
		}
		_, portHex, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseUint(portHex, 16, 16)
		if err != nil {
			continue
		}
		inode, _ := strconv.ParseUint(f[9], 10, 64)
		out = append(out, procSock{port: int(port), inode: inode})
	}
	return out
}

// serverSide es la caché de contenedores y dueños de puertos.
type serverSide struct {
	mu         sync.Mutex
	ctrs       []container
	ctrErr     error
	ctrAt      time.Time
	owners     map[string]owner
	ownersAt   time.Time
	procRoot   string
	containers func(ctx context.Context) ([]container, error)
}

func newServerSide() *serverSide {
	return &serverSide{procRoot: "/proc", containers: listContainers}
}

// list devuelve los contenedores (caché de 30 s).
func (s *serverSide) list(ctx context.Context) ([]container, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.ctrAt) > 30*time.Second {
		s.ctrs, s.ctrErr = s.containers(ctx)
		s.ctrAt = time.Now()
	}
	return s.ctrs, s.ctrErr
}

// ports devuelve los dueños de los puertos locales (caché de 15 s).
func (s *serverSide) ports(ctx context.Context) map[string]owner {
	ctrs, _ := s.list(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owners == nil || time.Since(s.ownersAt) > 15*time.Second {
		byID := map[string]string{}
		for _, c := range ctrs {
			byID[c.ID] = c.Name
		}
		s.owners = portOwners(s.procRoot, byID)
		s.ownersAt = time.Now()
	}
	return s.owners
}
