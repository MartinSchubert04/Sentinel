package agent

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

func TestParseRequest(t *testing.T) {
	for in, want := range map[string]string{"1.3.0": "1.3.0", "v1.3.0\n": "1.3.0", "2.0.10\r\n": "2.0.10"} {
		if got, err := parseRequest([]byte(in)); err != nil || got != want {
			t.Errorf("parseRequest(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "\n", "1.3", "1.3.0\n\n", " 1.3.0", "1.3.0 --allow-downgrade", "1.3.0;reboot",
		"$(id)", "1.3.0-rc1", "../../etc/passwd", strings.Repeat("1", 100)} {
		got, err := parseRequest([]byte(in))
		if err == nil {
			t.Errorf("parseRequest(%q) aceptó %q", in, got)
		} else if len(in) > 3 && strings.Contains(err.Error(), in) {
			t.Errorf("el error repite el contenido: %v", err)
		}
	}
}

func TestReadRequestAndResult(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, requestFile)
	if _, ok, err := readRequest(path); ok || err != nil {
		t.Fatalf("sin pedido: ok=%v err=%v", ok, err)
	}
	os.WriteFile(path, []byte("1.4.2\n"), 0o644)
	v, ok, err := readRequest(path)
	if v != "1.4.2" || !ok || err != nil {
		t.Fatalf("pedido: %q %v %v", v, ok, err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("el pedido tiene que borrarse al leerlo")
	}
	os.WriteFile(path, []byte("1.4.2; rm -rf /"), 0o644)
	if _, ok, err := readRequest(path); !ok || err == nil {
		t.Errorf("pedido inválido: ok=%v err=%v", ok, err)
	}
	os.Mkdir(path, 0o755)
	if _, _, err := readRequest(path); err == nil {
		t.Error("una carpeta no es un pedido")
	}
	os.Remove(path)
	if runtime.GOOS != "windows" {
		secret := filepath.Join(t.TempDir(), "secreto")
		os.WriteFile(secret, []byte("1.9.9"), 0o600)
		os.Symlink(secret, path)
		if _, _, err := readRequest(path); err == nil {
			t.Error("un link no es un pedido")
		}
		if _, err := os.Stat(secret); err != nil {
			t.Error("se borró adonde apuntaba el link")
		}
	}

	// Resultado: el error del pedido de esa versión, hecho desde since.
	since := time.Now()
	if e := readResult(dir, "1.4.2", since); e != "" {
		t.Errorf("sin resultado: %q", e)
	}
	writeResult(dir, updateResult{Version: "1.4.2", Error: "release: 404", TS: since.Unix()})
	if e := readResult(dir, "1.4.2", since); e != "release: 404" {
		t.Errorf("resultado: %q", e)
	}
	if e := readResult(dir, "1.5.0", since); e != "" {
		t.Errorf("otra versión: %q", e)
	}
	if e := readResult(dir, "1.4.2", since.Add(time.Minute)); e != "" {
		t.Errorf("resultado viejo: %q", e)
	}
	writeResult(dir, updateResult{Version: "1.4.2", OK: true, TS: since.Unix()})
	if e := readResult(dir, "1.4.2", since); e != "" {
		t.Errorf("salió bien: %q", e)
	}
}

func TestRunRequest(t *testing.T) {
	// Un pedido inválido no llega a GitHub y deja el error en update-result.
	dir := t.TempDir()
	path := filepath.Join(dir, requestFile)
	os.WriteFile(path, []byte("latest"), 0o644)
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer srv.Close()
	err := runUpdate([]string{"--api", srv.URL, "--repo", "x/y", "--request", path})
	if err == nil || called {
		t.Fatalf("err=%v, llamó a GitHub=%v", err, called)
	}
	if e := readResult(dir, "", time.Now().Add(-time.Minute)); !strings.Contains(e, "X.Y.Z") {
		t.Errorf("resultado: %q", e)
	}
	// Sin archivo no hace nada.
	if err := runUpdate([]string{"--api", srv.URL, "--request", path}); err != nil || called {
		t.Errorf("sin pedido: %v", err)
	}
}

func TestUpdJob(t *testing.T) {
	var asked []string
	fail := error(nil)
	origStart, origCheck := startSelfUpdate, checkResult
	startSelfUpdate = func(v string) error { asked = append(asked, v); return fail }
	result := ""
	checkResult = func(string, time.Time) string { return result }
	defer func() { startSelfUpdate, checkResult = origStart, origCheck }()

	wait := func(u *updJob) string {
		for i := 0; i < 200 && u.running; i++ {
			u.poll()
			time.Sleep(5 * time.Millisecond)
		}
		return u.poll()
	}
	cur, _ := core.ParseSemver(core.Version)
	newer := fmt.Sprintf("%d.%d.%d", cur[0], cur[1], cur[2]+1)
	older := "0.0.1"

	u := &updJob{report: true, capable: true}
	u.handle("v" + newer)
	if e := wait(u); e != "" || len(asked) != 1 || asked[0] != newer {
		t.Fatalf("pedido: err %q, pedidos %v", e, asked)
	}
	u.handle(newer) // el server lo repite: no se vuelve a bajar
	u.handle("v" + newer)
	if len(asked) != 1 {
		t.Errorf("se repitió el pedido: %v", asked)
	}
	// El updater de systemd dejó un error.
	result = "release: 404"
	if e := u.poll(); e != "release: 404" {
		t.Errorf("resultado: %q", e)
	}
	result = ""
	u.handle("") // el server dejó de pedirlo: se olvida
	if u.target != "" || u.poll() != "" {
		t.Errorf("no se olvidó: %+v", u)
	}

	// La goroutine falla.
	fail = errors.New("el SHA-256 del binario no coincide")
	u.handle(newer)
	if e := wait(u); !strings.Contains(e, "SHA-256") {
		t.Errorf("error: %q", e)
	}
	fail = nil
	u.handle("")

	// Nada que bajar: versión inválida, más vieja o la misma; sin el camino, error.
	for v, want := range map[string]string{"1.2.3; reboot": "inválida", older: "no se baja", core.Version: "", "latest": "inválida"} {
		u := &updJob{report: true, capable: true}
		n := len(asked)
		u.handle(v)
		if e := wait(u); !strings.Contains(e, want) || want == "" && e != "" || len(asked) != n {
			t.Errorf("%q: error %q, pedidos %v", v, e, asked[n:])
		}
	}
	n := len(asked)
	u = &updJob{report: true, capable: false}
	u.handle(newer)
	if e := u.poll(); !strings.Contains(e, "una vez") || len(asked) != n {
		t.Errorf("sin auto-update: %q", e)
	}
	// RunLocal (el server mismo) no se actualiza nunca así.
	u = &updJob{}
	u.handle(newer)
	if u.poll() != "" || len(asked) != n {
		t.Error("RunLocal no tendría que actualizarse")
	}
}

func TestUnitsMatchDeploy(t *testing.T) {
	for name, content := range updateUnits {
		b, err := os.ReadFile(filepath.Join("..", "..", "deploy", name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.ReplaceAll(string(b), "\r\n", "\n") != content {
			t.Errorf("%s: deploy/ y units.go difieren", name)
		}
	}
	svc := updateUnits[updateServiceUnit]
	path := updateUnits[updatePathUnit]
	if !strings.Contains(svc, "--request /var/lib/private/sentinel-agent/"+requestFile) ||
		!strings.Contains(path, "PathExists=/var/lib/private/sentinel-agent/"+requestFile) {
		t.Error("la .path y la .service tienen que usar el mismo archivo de pedido")
	}
}

func TestUpdateNoDowngrade(t *testing.T) {
	name := assetName(runtime.GOOS, runtime.GOARCH)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/x/y/releases/latest", "/repos/x/y/releases/tags/v0.0.1":
			fmt.Fprintf(w, `{"tag_name":"v0.0.1","assets":[{"name":%q,"browser_download_url":"http://127.0.0.1:1/bin"},{"name":"SHA256SUMS","browser_download_url":"http://127.0.0.1:1/sums"}]}`, name)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	exe := filepath.Join(t.TempDir(), "sentinel")
	os.WriteFile(exe, []byte("viejo"), 0o755)
	args := []string{"--api", srv.URL, "--repo", "x/y", "--binary", exe, "--no-restart"}
	for _, extra := range [][]string{nil, {"--version", "0.0.1"}} {
		if err := runUpdate(append(args, extra...)); err == nil || !strings.Contains(err.Error(), "no se baja de versión") {
			t.Errorf("%v: %v", extra, err)
		}
	}
	if err := runUpdate(append(args, "--version", "../../latest")); err == nil || !strings.Contains(err.Error(), "inválida") {
		t.Errorf("versión inválida: %v", err)
	}
	// Con --allow-downgrade pasa la validación (y falla después, al bajar el binario).
	if err := runUpdate(append(args, "--allow-downgrade")); err == nil || strings.Contains(err.Error(), "no se baja") {
		t.Errorf("--allow-downgrade: %v", err)
	}
}
