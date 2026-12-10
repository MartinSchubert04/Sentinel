package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// container es lo que nos importa de un contenedor (lista + inspect).
type container struct {
	ID            string
	Name          string // sin la "/" inicial
	Image         string
	Labels        map[string]string
	State         string // running, exited, restarting, paused, created, dead
	Health        string // healthy, unhealthy, starting o ""
	ExitCode      int
	RestartPolicy string
	StartedAt     time.Time
	Pid           int
	NetworkMode   string
	Ports         []portBind // publicados (si corre) o configurados (si está parado)
}

// portBind es un puerto del host que lleva a un contenedor (o en el que escucha un proceso).
type portBind struct {
	IP      string // dirección del host ("" o 0.0.0.0 o :: = todas)
	Port    int    // puerto del host
	Private int    // puerto dentro del contenedor
	Proto   string // tcp, udp
}

func (c *container) project() string { return c.Labels["com.docker.compose.project"] }

// service es el nombre del servicio de compose, o el del contenedor si no es de compose.
func (c *container) service() string {
	if s := c.Labels["com.docker.compose.service"]; s != "" {
		return s
	}
	return c.Name
}

// dependsOn lee el label de compose "svc:condición:reinicio,svc2:...".
func (c *container) dependsOn() []string {
	var out []string
	for _, d := range strings.Split(c.Labels["com.docker.compose.depends_on"], ",") {
		if n, _, _ := strings.Cut(strings.TrimSpace(d), ":"); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// oneShot: terminó bien y no se reinicia solo (un "init" de compose): no cuenta como caído.
func (c *container) oneShot() bool {
	return c.State == "exited" && c.ExitCode == 0 && (c.RestartPolicy == "" || c.RestartPolicy == "no" || c.RestartPolicy == "on-failure")
}

// dockerClient habla con dockerd por el socket unix con HTTP mínimo.
type dockerClient struct {
	http *http.Client
}

func newDockerClient(socket string) *dockerClient {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns:    2,
		IdleConnTimeout: 90 * time.Second,
	}
	return &dockerClient{http: &http.Client{Transport: tr, Timeout: 10 * time.Second}}
}

func (d *dockerClient) get(ctx context.Context, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("docker %s: %s: %s", path, resp.Status, strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(v)
}

// Formatos de la API de Docker (solo los campos que usamos).
type dockerListItem struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Labels  map[string]string `json:"Labels"`
	Ports   []dockerListPort  `json:"Ports"`
	Created int64             `json:"Created"`
	Host    struct {
		NetworkMode string `json:"NetworkMode"`
	} `json:"HostConfig"`
}

type dockerListPort struct {
	IP          string `json:"IP"`
	PrivatePort int    `json:"PrivatePort"`
	PublicPort  int    `json:"PublicPort"`
	Type        string `json:"Type"`
}

type dockerInspect struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	State struct {
		Status    string `json:"Status"`
		ExitCode  int    `json:"ExitCode"`
		StartedAt string `json:"StartedAt"`
		Pid       int    `json:"Pid"`
		Health    *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	Config struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		NetworkMode   string `json:"NetworkMode"`
		RestartPolicy struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
		PortBindings map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"PortBindings"`
	} `json:"HostConfig"`
}

// containers lista todos los contenedores (también los parados) con su inspect.
func (d *dockerClient) containers(ctx context.Context) ([]container, error) {
	var list []dockerListItem
	if err := d.get(ctx, "/containers/json?all=1", &list); err != nil {
		return nil, err
	}
	out := make([]container, 0, len(list))
	for _, it := range list {
		var in dockerInspect
		if err := d.get(ctx, "/containers/"+it.ID+"/json", &in); err != nil {
			// se borró entre la lista y el inspect: se saltea
			continue
		}
		out = append(out, mergeContainer(it, &in))
	}
	return out, nil
}

// mergeContainer junta la lista y el inspect en un container.
func mergeContainer(it dockerListItem, in *dockerInspect) container {
	c := container{
		ID:          it.ID,
		Image:       it.Image,
		Labels:      it.Labels,
		State:       it.State,
		NetworkMode: it.Host.NetworkMode,
	}
	if len(it.Names) > 0 {
		c.Name = strings.TrimPrefix(it.Names[0], "/")
	}
	if in != nil {
		if in.Config.Image != "" {
			c.Image = in.Config.Image
		}
		if c.Labels == nil {
			c.Labels = in.Config.Labels
		}
		if in.State.Status != "" {
			c.State = in.State.Status
		}
		if in.State.Health != nil {
			c.Health = in.State.Health.Status
		}
		c.ExitCode = in.State.ExitCode
		c.Pid = in.State.Pid
		c.RestartPolicy = in.HostConfig.RestartPolicy.Name
		if in.HostConfig.NetworkMode != "" {
			c.NetworkMode = in.HostConfig.NetworkMode
		}
		if t, err := time.Parse(time.RFC3339Nano, in.State.StartedAt); err == nil && t.Year() > 1970 {
			c.StartedAt = t
		}
		if c.Name == "" {
			c.Name = strings.TrimPrefix(in.Name, "/")
		}
	}
	if c.Health == "" {
		c.Health = healthFromStatus(it.Status)
	}
	if c.Labels == nil {
		c.Labels = map[string]string{}
	}
	if c.State == "running" {
		for _, p := range it.Ports {
			if p.PublicPort > 0 {
				c.Ports = append(c.Ports, portBind{IP: p.IP, Port: p.PublicPort, Private: p.PrivatePort, Proto: protoOr(p.Type)})
			}
		}
	} else if in != nil {
		for spec, binds := range in.HostConfig.PortBindings {
			priv, proto, _ := strings.Cut(spec, "/")
			pp, _ := strconv.Atoi(priv)
			for _, b := range binds {
				hp, err := strconv.Atoi(b.HostPort)
				if err != nil || hp == 0 {
					continue
				}
				c.Ports = append(c.Ports, portBind{IP: b.HostIP, Port: hp, Private: pp, Proto: protoOr(proto)})
			}
		}
		sort.Slice(c.Ports, func(i, j int) bool { return c.Ports[i].Port < c.Ports[j].Port })
	}
	return c
}

func protoOr(p string) string {
	if p == "" {
		return "tcp"
	}
	return strings.ToLower(p)
}

// healthFromStatus saca el health del texto "Up 3 hours (healthy)".
func healthFromStatus(s string) string {
	switch {
	case strings.Contains(s, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(s, "(healthy)"):
		return "healthy"
	case strings.Contains(s, "(health: starting)"):
		return "starting"
	}
	return ""
}

// appState traduce el estado de Docker a los de la API: running, stopped, unhealthy, restarting.
func (c *container) appState() string {
	switch c.State {
	case "running":
		if c.Health == "unhealthy" {
			return "unhealthy"
		}
		return "running"
	case "restarting":
		return "restarting"
	}
	return "stopped"
}
