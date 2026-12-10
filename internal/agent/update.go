package agent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// `sentinel agent update`: baja el binario de la última release de GitHub para este sistema
// y arquitectura, lo verifica (SHA-256 contra el SHA256SUMS de la release y que corra y diga
// la versión esperada), reemplaza el binario y reinicia el servicio (SentinelAgent en
// Windows, sentinel-agent con systemd en Linux). Se corre como administrador o root, a mano
// o desde los instaladores (install-agent.ps1 -Update, install-agent.sh --update).
//
// Nunca baja de versión (salvo --allow-downgrade, que la UI no usa) y solo acepta versiones
// X.Y.Z. El pedido que llega desde la UI pasa por selfupdate.go: en Windows lo hace el agente
// mismo (corre como LocalSystem); en Linux el agente no es root y deja un archivo de pedido
// que atiende sentinel-agent-update.service con `agent update --request` (request.go).
//
// Los assets de una release se llaman como los deja deploy/Dockerfile:
// sentinel-<os>-<arch> (sentinel-windows-amd64.exe en Windows) y SHA256SUMS con el formato
// de sha256sum.

const (
	defaultRepo = "MartinSchubert04/sentinel"
	defaultAPI  = "https://api.github.com"
	maxBinary   = 200 << 20
)

type release struct {
	Tag    string `json:"tag_name"`
	Assets []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

func (r release) asset(name string) string {
	for _, a := range r.Assets {
		if a.Name == name {
			return a.URL
		}
	}
	return ""
}

// assetName es el binario de esta plataforma en una release.
func assetName(goos, goarch string) string {
	n := "sentinel-" + goos + "-" + goarch
	if goos == "windows" {
		n += ".exe"
	}
	return n
}

// verifyBinary corre el binario nuevo y compara la versión que dice; se reemplaza en tests.
var verifyBinary = func(path, want string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return fmt.Errorf("el binario nuevo no corre: %w", err)
	}
	if got := strings.TrimSpace(string(out)); trimV(got) != trimV(want) {
		return fmt.Errorf("el binario nuevo dice ser %q y la release es %q", got, want)
	}
	return nil
}

func trimV(s string) string { return core.TrimV(s) }

// updateOpts son las opciones de una actualización (flags de `agent update`, o lo que arma
// el agente cuando el server le pide actualizarse).
type updateOpts struct {
	repo, api string
	version   string // X.Y.Z; vacía = la última release
	check     bool
	force     bool
	downgrade bool // permitir bajar de versión (solo con --allow-downgrade, a mano)
	noRestart bool
	binary    string
	out       io.Writer
}

func runUpdate(args []string) error {
	fs := flag.NewFlagSet("agent update", flag.ContinueOnError)
	o := updateOpts{out: os.Stdout}
	fs.StringVar(&o.repo, "repo", defaultRepo, "repositorio de GitHub de las releases (dueño/nombre)")
	fs.StringVar(&o.version, "version", "", "versión a instalar (X.Y.Z); por defecto, la última release")
	fs.BoolVar(&o.check, "check", false, "solo decir si hay una versión nueva")
	fs.BoolVar(&o.force, "force", false, "instalar aunque sea la misma versión")
	fs.BoolVar(&o.downgrade, "allow-downgrade", false, "permitir instalar una versión más vieja que esta")
	fs.BoolVar(&o.noRestart, "no-restart", false, "no reiniciar el servicio")
	fs.StringVar(&o.binary, "binary", "", "binario a reemplazar (por defecto, este mismo)")
	fs.StringVar(&o.api, "api", defaultAPI, "API de GitHub")
	request := fs.String("request", "", "archivo de pedido que deja el agente (lo usa sentinel-agent-update.service)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *request != "" {
		return runRequest(*request, o)
	}
	// Linux como root: instala o pone al día el camino para que el agente se actualice desde
	// la UI (units sentinel-agent-update.*). Antes de mirar la versión, así también sirve
	// cuando ya está la última.
	unitsChanged := false
	if o.binary == "" && !o.check {
		var err error
		if unitsChanged, err = ensureUpdateUnits(o.out); err != nil {
			fmt.Fprintf(o.out, "No se pudo instalar el auto-update: %v\n", err)
		}
	}
	tag, err := doUpdate(o)
	if err == nil && tag == "" && unitsChanged && !o.noRestart {
		// Misma versión pero units nuevas: el agente lo informa (self_update) al arrancar.
		return restartService()
	}
	return err
}

// doUpdate baja, verifica e instala la versión pedida (o la última). Devuelve la versión
// instalada, o "" si no hizo falta instalar nada.
func doUpdate(o updateOpts) (string, error) {
	out := o.out
	if out == nil {
		out = io.Discard
	}
	if o.repo == "" {
		o.repo = defaultRepo
	}
	if o.api == "" {
		o.api = defaultAPI
	}
	hc := &http.Client{Timeout: 5 * time.Minute}
	path := "/repos/" + o.repo + "/releases/latest"
	if o.version != "" {
		if _, ok := core.ParseSemver(o.version); !ok {
			return "", fmt.Errorf("versión inválida %q: tiene que ser X.Y.Z", o.version)
		}
		path = "/repos/" + o.repo + "/releases/tags/v" + trimV(o.version)
	}
	var rel release
	if err := getJSON(hc, strings.TrimRight(o.api, "/")+path, &rel); err != nil {
		return "", fmt.Errorf("release: %w", err)
	}
	if rel.Tag == "" {
		return "", errors.New("release: la respuesta de GitHub no trae la versión")
	}
	cur := core.Version
	if trimV(rel.Tag) == trimV(cur) && !o.force {
		fmt.Fprintf(out, "Ya está la versión %s.\n", rel.Tag)
		return "", nil
	}
	if core.CompareSemver(rel.Tag, cur) < 0 && !o.downgrade {
		return "", fmt.Errorf("la release %s es más vieja que esta (%s): no se baja de versión sin --allow-downgrade", rel.Tag, cur)
	}
	if o.check {
		fmt.Fprintf(out, "Hay una versión nueva: %s (esta es %s).\n", rel.Tag, cur)
		return "", nil
	}
	name := assetName(runtime.GOOS, runtime.GOARCH)
	binURL, sumsURL := rel.asset(name), rel.asset("SHA256SUMS")
	if binURL == "" {
		return "", fmt.Errorf("la release %s no tiene %s", rel.Tag, name)
	}
	if sumsURL == "" {
		return "", fmt.Errorf("la release %s no tiene SHA256SUMS: no se puede verificar el binario", rel.Tag)
	}
	want, err := expectedSum(hc, sumsURL, name)
	if err != nil {
		return "", err
	}

	exe := o.binary
	if exe == "" {
		if exe, err = os.Executable(); err != nil {
			return "", err
		}
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	tmp := exe + ".new"
	fmt.Fprintf(out, "Bajando %s %s…\n", name, rel.Tag)
	if err := download(hc, binURL, tmp, want); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := verifyBinary(tmp, rel.Tag); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := replaceBinary(exe, tmp); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("reemplazar %s: %w", exe, err)
	}
	fmt.Fprintf(out, "Instalada la versión %s en %s.\n", rel.Tag, exe)
	if o.noRestart {
		return rel.Tag, nil
	}
	return rel.Tag, restartService()
}

func getJSON(hc *http.Client, url string, v any) error {
	resp, err := get(hc, url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(v)
}

func get(hc *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "sentinel-agent-update")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return resp, nil
}

// expectedSum busca el SHA-256 de name en el SHA256SUMS de la release ("<hex>  <nombre>").
func expectedSum(hc *http.Client, url, name string) (string, error) {
	resp, err := get(hc, url)
	if err != nil {
		return "", fmt.Errorf("SHA256SUMS: %w", err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 64 {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("SHA256SUMS no tiene %s", name)
}

// download baja url a path y comprueba el SHA-256.
func download(hc *http.Client, url, path, sum string) error {
	resp, err := get(hc, url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxBinary+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return err
	case n > maxBinary:
		return errors.New("el binario es demasiado grande")
	case hex.EncodeToString(h.Sum(nil)) != sum:
		return errors.New("el SHA-256 del binario no coincide con SHA256SUMS: no se instala")
	}
	return nil
}
