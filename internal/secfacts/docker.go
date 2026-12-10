package secfacts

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

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// DockerSocket es el socket de Docker que se lee (solo pedidos GET).
const DockerSocket = "/var/run/docker.sock"

// DockerInspect es la parte de GET /containers/{id}/json que se usa.
type DockerInspect struct {
	Name  string `json:"Name"`
	Image string `json:"Image"` // sha256 de la imagen
	State struct {
		Status string `json:"Status"`
		Health *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	Config struct {
		Image  string            `json:"Image"`
		User   string            `json:"User"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		Privileged    bool     `json:"Privileged"`
		NetworkMode   string   `json:"NetworkMode"`
		CapAdd        []string `json:"CapAdd"`
		RestartPolicy struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
		PortBindings map[string][]dockerBinding `json:"PortBindings"`
	} `json:"HostConfig"`
	Mounts []struct {
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
		RW          bool   `json:"RW"`
	} `json:"Mounts"`
	NetworkSettings struct {
		Ports map[string][]dockerBinding `json:"Ports"`
	} `json:"NetworkSettings"`
}

type dockerBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}

// ContainerFromInspect arma el container con lo que importa para la seguridad. created es la
// fecha de las imágenes locales por id (de GET /images/json).
func ContainerFromInspect(in *DockerInspect, created map[string]int64) core.DockerContainer {
	c := core.DockerContainer{
		Name:        strings.TrimPrefix(in.Name, "/"),
		Image:       in.Config.Image,
		State:       in.State.Status,
		Privileged:  in.HostConfig.Privileged,
		NetworkMode: in.HostConfig.NetworkMode,
		User:        in.Config.User,
		Restart:     in.HostConfig.RestartPolicy.Name,
		Project:     in.Config.Labels["com.docker.compose.project"],
		WorkingDir:  in.Config.Labels["com.docker.compose.project.working_dir"],
	}
	if in.State.Health != nil {
		c.Health = in.State.Health.Status
	}
	if created != nil {
		c.ImageCreated = created[in.Image]
	}
	for _, cp := range in.HostConfig.CapAdd {
		c.CapAdd = append(c.CapAdd, strings.TrimPrefix(strings.ToUpper(cp), "CAP_"))
	}
	for _, m := range in.Mounts {
		if m.Source == "/var/run/docker.sock" || m.Source == "/run/docker.sock" {
			c.DockerSock = true
			c.SockRO = !m.RW
		}
	}
	// Puertos: los publicados si corre; si no, los configurados.
	binds := in.NetworkSettings.Ports
	if c.State != "running" || len(binds) == 0 {
		binds = in.HostConfig.PortBindings
	}
	seen := map[string]bool{}
	for spec, list := range binds {
		priv, proto, _ := strings.Cut(spec, "/")
		pp, _ := strconv.Atoi(priv)
		if proto == "" {
			proto = "tcp"
		}
		for _, b := range list {
			hp, err := strconv.Atoi(b.HostPort)
			if err != nil || hp == 0 {
				continue
			}
			k := b.HostIP + "|" + strconv.Itoa(hp) + "|" + proto
			if seen[k] {
				continue
			}
			seen[k] = true
			c.Ports = append(c.Ports, core.DockerPort{IP: b.HostIP, Port: hp, Private: pp, Proto: proto})
		}
	}
	sort.Slice(c.Ports, func(i, j int) bool {
		if c.Ports[i].Port != c.Ports[j].Port {
			return c.Ports[i].Port < c.Ports[j].Port
		}
		return c.Ports[i].IP < c.Ports[j].IP
	})
	return c
}

// dockerClient habla con dockerd por el socket unix, solo con GET.
type dockerClient struct{ http *http.Client }

func newDockerClient(socket string) *dockerClient {
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socket)
	}}
	return &dockerClient{http: &http.Client{Transport: tr, Timeout: 15 * time.Second}}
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

// readDocker lista los containers (también los parados) con su inspect y la fecha de su imagen.
func readDocker(ctx context.Context, socket string) (*core.DockerFacts, error) {
	d := newDockerClient(socket)
	defer d.http.CloseIdleConnections()
	var list []struct {
		ID string `json:"Id"`
	}
	if err := d.get(ctx, "/containers/json?all=1", &list); err != nil {
		return nil, err
	}
	var imgs []struct {
		ID      string `json:"Id"`
		Created int64  `json:"Created"`
	}
	created := map[string]int64{}
	if d.get(ctx, "/images/json", &imgs) == nil {
		for _, im := range imgs {
			created[im.ID] = im.Created
		}
	}
	out := &core.DockerFacts{Containers: []core.DockerContainer{}}
	for _, it := range list {
		var in DockerInspect
		if err := d.get(ctx, "/containers/"+it.ID+"/json", &in); err != nil {
			continue // se borró entre la lista y el inspect
		}
		out.Containers = append(out.Containers, ContainerFromInspect(&in, created))
	}
	sort.Slice(out.Containers, func(i, j int) bool { return out.Containers[i].Name < out.Containers[j].Name })
	return out, nil
}
