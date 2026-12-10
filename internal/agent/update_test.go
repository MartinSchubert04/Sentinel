package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUpdate(t *testing.T) {
	nuevo := []byte("binario nuevo")
	sum := sha256.Sum256(nuevo)
	name := assetName(runtime.GOOS, runtime.GOARCH)
	sums := hex.EncodeToString(sum[:]) + "  " + name + "\n"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			http.Error(w, "sin User-Agent", 403)
			return
		}
		switch r.URL.Path {
		case "/repos/x/y/releases/latest", "/repos/x/y/releases/tags/v9.9.9":
			fmt.Fprintf(w, `{"tag_name":"v9.9.9","assets":[{"name":%q,"browser_download_url":"%s/bin"},{"name":"SHA256SUMS","browser_download_url":"%s/sums"}]}`, name, srv.URL, srv.URL)
		case "/bin":
			w.Write(nuevo)
		case "/sums":
			fmt.Fprint(w, sums)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	verified := ""
	orig := verifyBinary
	verifyBinary = func(path, want string) error { verified = want; return nil }
	defer func() { verifyBinary = orig }()

	dir := t.TempDir()
	exe := filepath.Join(dir, "sentinel.exe")
	os.WriteFile(exe, []byte("binario viejo"), 0o755)
	args := []string{"--api", srv.URL, "--repo", "x/y", "--binary", exe, "--no-restart"}
	if err := runUpdate(append(args, "--check")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "binario viejo" {
		t.Fatal("--check no tendría que cambiar nada")
	}
	if err := runUpdate(args); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != string(nuevo) || verified != "v9.9.9" {
		t.Errorf("binario %q, verificado %q", b, verified)
	}
	if _, err := os.Stat(exe + ".new"); err == nil {
		t.Error("quedó el .new")
	}

	// Un SHA-256 que no coincide no instala nada.
	sums = strings.Repeat("0", 64) + "  " + name + "\n"
	os.WriteFile(exe, []byte("binario viejo"), 0o755)
	if err := runUpdate(append(args, "--version", "9.9.9")); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Errorf("esperaba error de SHA-256: %v", err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "binario viejo" {
		t.Error("instaló un binario que no verificó")
	}
}
