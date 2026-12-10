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
// Los assets de una release se llaman como los deja deploy/Dockerfile:
// sentinel-<os>-<arch> (sentinel-windows-amd64.exe en Windows) y SHA256SUMS con el formato
// de sha256sum.

const (
	defaultRepo = "MartinSchubert04/sentinel"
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

func trimV(s string) string { return strings.TrimPrefix(strings.TrimSpace(s), "v") }

func runUpdate(args []string) error {
	fs := flag.NewFlagSet("agent update", flag.ContinueOnError)
	repo := fs.String("repo", defaultRepo, "repositorio de GitHub de las releases (dueño/nombre)")
	version := fs.String("version", "", "versión a instalar (vX.Y.Z); por defecto, la última release")
	check := fs.Bool("check", false, "solo decir si hay una versión nueva")
	force := fs.Bool("force", false, "instalar aunque sea la misma versión")
	noRestart := fs.Bool("no-restart", false, "no reiniciar el servicio")
	binary := fs.String("binary", "", "binario a reemplazar (por defecto, este mismo)")
	api := fs.String("api", "https://api.github.com", "API de GitHub")
	if err := fs.Parse(args); err != nil {
		return err
	}
	hc := &http.Client{Timeout: 5 * time.Minute}
	path := "/repos/" + *repo + "/releases/latest"
	if *version != "" {
		path = "/repos/" + *repo + "/releases/tags/v" + trimV(*version)
	}
	var rel release
	if err := getJSON(hc, strings.TrimRight(*api, "/")+path, &rel); err != nil {
		return fmt.Errorf("release: %w", err)
	}
	if rel.Tag == "" {
		return errors.New("release: la respuesta de GitHub no trae la versión")
	}
	cur := core.Version
	if trimV(rel.Tag) == trimV(cur) && !*force {
		fmt.Printf("Ya está la versión %s.\n", rel.Tag)
		return nil
	}
	if *check {
		fmt.Printf("Hay una versión nueva: %s (esta es %s).\n", rel.Tag, cur)
		return nil
	}
	name := assetName(runtime.GOOS, runtime.GOARCH)
	binURL, sumsURL := rel.asset(name), rel.asset("SHA256SUMS")
	if binURL == "" {
		return fmt.Errorf("la release %s no tiene %s", rel.Tag, name)
	}
	if sumsURL == "" {
		return fmt.Errorf("la release %s no tiene SHA256SUMS: no se puede verificar el binario", rel.Tag)
	}
	want, err := expectedSum(hc, sumsURL, name)
	if err != nil {
		return err
	}

	exe := *binary
	if exe == "" {
		if exe, err = os.Executable(); err != nil {
			return err
		}
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	tmp := exe + ".new"
	fmt.Printf("Bajando %s %s…\n", name, rel.Tag)
	if err := download(hc, binURL, tmp, want); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := verifyBinary(tmp, rel.Tag); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := replaceBinary(exe, tmp); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("reemplazar %s: %w", exe, err)
	}
	fmt.Printf("Instalada la versión %s en %s.\n", rel.Tag, exe)
	if *noRestart {
		return nil
	}
	return restartService()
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
