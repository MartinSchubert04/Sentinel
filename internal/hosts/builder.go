package hosts

// Compilar el firmware de una placa desde su repo de GitHub. Corre en un contenedor de Docker
// (deploy/builder, la imagen la arma deploy/install.sh) que vive solo mientras compila: clona,
// corre PlatformIO y deja firmware.bin. No recibe el socket de Docker ni ningún secreto de
// Sentinel; los datos de WiFi y el token ya están guardados en la placa. Se compila de a uno.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	builderImage = "sentinel-builder"
	buildTimeout = 30 * time.Minute
	buildLines   = 200
)

// Repo es de dónde sale el código de una placa.
type Repo struct {
	URL    string `json:"url"`
	Branch string `json:"branch"` // vacía = la principal
	Dir    string `json:"dir"`    // carpeta del platformio.ini; vacía = la raíz
	Env    string `json:"env"`    // entorno de PlatformIO; vacío = el que compila por defecto
}

// Build es la última compilación de una placa desde que arrancó Sentinel.
type Build struct {
	State    string   `json:"state"` // building | done | failed
	Started  int64    `json:"started"`
	Finished int64    `json:"finished,omitempty"`
	Error    string   `json:"error,omitempty"`
	Firmware string   `json:"firmware,omitempty"`
	Log      []string `json:"log"`
}

func TopicBuild(id string) string { return "hosts.build." + id }

var (
	repoRe   = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)
	branchRe = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9._/-]*)?$`)
	dirRe    = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9 ._/-]*)?$`)
	envRe    = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_-]*)?$`)
)

func (r *Repo) check() error {
	r.URL = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(r.URL), "/"), ".git")
	r.Branch, r.Dir, r.Env = strings.TrimSpace(r.Branch), strings.Trim(strings.TrimSpace(r.Dir), "/"), strings.TrimSpace(r.Env)
	switch {
	case !repoRe.MatchString(r.URL):
		return errors.New("el repo tiene que ser https://github.com/usuario/repo")
	case !branchRe.MatchString(r.Branch):
		return errors.New("rama inválida")
	case !dirRe.MatchString(r.Dir) || strings.Contains(r.Dir, ".."):
		return errors.New("carpeta inválida")
	case !envRe.MatchString(r.Env):
		return errors.New("entorno inválido")
	}
	return nil
}

// repo es el de la placa, o nil si no se cargó.
func (m *Module) repo(host string) (*Repo, error) {
	rows, err := m.env.DB.Query(`SELECT url, branch, dir, env FROM hosts_repos WHERE host=?`, host)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	r := &Repo{}
	return r, rows.Scan(&r.URL, &r.Branch, &r.Dir, &r.Env)
}

func (m *Module) buildOf(host string) *Build {
	m.mu.Lock()
	defer m.mu.Unlock()
	return copyBuild(m.builds[host])
}

func copyBuild(b *Build) *Build {
	if b == nil {
		return nil
	}
	c := *b
	c.Log = slices.Clone(b.Log)
	return &c
}

func (m *Module) buildRoutes(handle func(string, func(http.ResponseWriter, *http.Request) error)) {
	handle("PUT /api/hosts/{id}/repo", func(w http.ResponseWriter, r *http.Request) error {
		host := r.PathValue("id")
		var in Repo
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil {
			return errUpdate{400, "JSON inválido"}
		}
		if err := in.check(); err != nil {
			return errUpdate{400, err.Error()}
		}
		if !m.isDevice(host) {
			return errUpdate{404, "no existe esa placa"}
		}
		if _, err := m.env.DB.Exec(`INSERT OR REPLACE INTO hosts_repos(host, url, branch, dir, env) VALUES(?,?,?,?,?)`,
			host, in.URL, in.Branch, in.Dir, in.Env); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, in)
		return nil
	})
	handle("POST /api/hosts/{id}/build", func(w http.ResponseWriter, r *http.Request) error {
		b, err := m.startBuild(r.PathValue("id"))
		if err == nil {
			writeJSON(w, http.StatusAccepted, b)
		}
		return err
	})
}

func (m *Module) startBuild(host string) (*Build, error) {
	repo, err := m.repo(host)
	if err != nil {
		return nil, err
	}
	if repo == nil || !m.isDevice(host) {
		return nil, errUpdate{409, "falta el repo de la placa"}
	}
	m.mu.Lock()
	for id, b := range m.builds {
		if b.State == "building" {
			name := m.nameLocked(id)
			m.mu.Unlock()
			return nil, errUpdate{409, "ya se está compilando " + name + ": esperá a que termine"}
		}
	}
	b := &Build{State: "building", Started: m.now().Unix(), Log: []string{}}
	m.builds[host] = b
	out := copyBuild(b)
	m.mu.Unlock()
	m.env.Log.Log("info", "hosts", "compilando firmware", "id", host, "repo", repo.URL)
	go m.build(host, b, *repo)
	return out, nil
}

func (m *Module) build(host string, b *Build, repo Repo) {
	ctx, cancel := context.WithTimeout(m.ctx, buildTimeout)
	defer cancel()
	var last time.Time
	fw, err := m.runBuild(ctx, host, repo, func(line string) {
		m.mu.Lock()
		b.Log = append(b.Log, line)
		if len(b.Log) > buildLines {
			b.Log = slices.Clone(b.Log[len(b.Log)-buildLines:])
		}
		var snap *Build
		if time.Since(last) > time.Second {
			last, snap = time.Now(), copyBuild(b)
		}
		m.mu.Unlock()
		if snap != nil {
			m.env.Bus.Publish(TopicBuild(host), snap)
		}
	})
	if ctx.Err() == context.DeadlineExceeded {
		err = errors.New("tardó más de 30 minutos")
	}
	m.mu.Lock()
	b.Finished = m.now().Unix()
	if err != nil {
		b.State, b.Error = "failed", err.Error()
	} else {
		b.State, b.Firmware = "done", fw.ID
	}
	snap := copyBuild(b)
	m.mu.Unlock()
	m.env.Bus.Publish(TopicBuild(host), snap)
	if err != nil {
		m.env.Log.Log("error", "hosts", "falló la compilación", "id", host, "err", err)
	}
}

func (m *Module) runBuild(ctx context.Context, host string, repo Repo, line func(string)) (Firmware, error) {
	root := filepath.Join(m.env.DataDir, "build")
	out, cache := filepath.Join(root, "out"), filepath.Join(root, "platformio")
	os.RemoveAll(out)
	defer os.RemoveAll(out)
	for _, d := range []string{out, cache} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return Firmware{}, err
		}
	}
	name := "sentinel-build-" + host
	docker := func(ctx context.Context, args ...string) *exec.Cmd {
		c := exec.CommandContext(ctx, "docker", args...)
		c.Env = append(os.Environ(), "HOME=/tmp") // el servicio no tiene HOME
		return c
	}
	if docker(ctx, "image", "inspect", builderImage).Run() != nil {
		return Firmware{}, errors.New("falta la imagen " + builderImage + " de Docker: la arma deploy/install.sh")
	}
	cmd := docker(ctx, "run", "--rm", "--name", name,
		"--memory", "3g", "--cpus", "4", "--pids-limit", "2048", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"-v", out+":/out", "-v", cache+":/root/.platformio",
		"-e", "REPO="+repo.URL, "-e", "BRANCH="+repo.Branch, "-e", "DIR="+repo.Dir, "-e", "PIOENV="+repo.Env,
		builderImage)
	// Cortar el cliente no para el contenedor.
	cmd.Cancel = func() error {
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		docker(stop, "kill", name).Run()
		return cmd.Process.Kill()
	}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return Firmware{}, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return Firmware{}, err
	}
	sc := bufio.NewScanner(pipe)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line(truncate(strings.ToValidUTF8(strings.TrimRight(sc.Text(), "\r "), "?"), 500))
	}
	if err := cmd.Wait(); err != nil {
		return Firmware{}, errors.New("PlatformIO terminó con error: mirá las últimas líneas")
	}
	bin, err := os.ReadFile(filepath.Join(out, "firmware.bin"))
	if err != nil {
		return Firmware{}, errors.New("la compilación no dejó un firmware.bin")
	}
	version, _ := os.ReadFile(filepath.Join(out, "version"))
	return m.addFirmware(host, strings.TrimSpace(string(version)), "build", bin)
}
