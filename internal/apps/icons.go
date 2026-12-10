package apps

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// DefaultIconBase es de donde salen los logos (dashboard-icons por jsDelivr).
const DefaultIconBase = "https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons"

const (
	maxIconBytes = 512 << 10
	iconRetry    = time.Hour // tras un fallo, no se reintenta antes de esto
)

var iconExts = []string{".svg", ".png", ".webp", ".ico", ".jpg", ".gif"}

// iconStore baja cada logo una vez y lo guarda en DataDir/apps/icons, para que la UI
// funcione aunque el navegador no tenga internet.
type iconStore struct {
	dir    string
	client *http.Client // internet (certificado verificado)
	local  *http.Client // favicons de la misma máquina (certificados propios)
	mu     sync.Mutex
	files  map[string]string    // clave → nombre de archivo
	failed map[string]time.Time // clave → último fallo
}

func newIconStore(dir string) *iconStore {
	return &iconStore{
		dir:    dir,
		client: &http.Client{Timeout: 8 * time.Second},
		local:  &http.Client{Timeout: 3 * time.Second, Transport: probeTransport},
		files:  map[string]string{},
		failed: map[string]time.Time{},
	}
}

// iconKey: nombre de archivo (sin extensión) para un candidato.
func iconKey(c iconCand, appID string) string {
	switch c.kind {
	case "slug":
		return "slug-" + slugify(c.value)
	case "url":
		return "url-" + shortHash(c.value)
	default:
		return "fav-" + slugify(appID) + "-" + shortHash(c.value)
	}
}

func shortHash(s string) string {
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:6])
}

// cached devuelve el archivo de una clave si ya está en disco.
func (s *iconStore) cached(key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f, ok := s.files[key]; ok {
		return f, true
	}
	for _, ext := range iconExts {
		if st, err := os.Stat(filepath.Join(s.dir, key+ext)); err == nil && st.Size() > 0 {
			s.files[key] = key + ext
			return key + ext, true
		}
	}
	return "", false
}

// ensure se asegura de tener el logo del candidato en disco. online=false: solo los
// favicons (que vienen de la misma máquina).
func (s *iconStore) ensure(ctx context.Context, c iconCand, appID, base string, online bool) (string, bool) {
	key := iconKey(c, appID)
	if _, ok := s.cached(key); ok {
		return key, true
	}
	if c.kind != "fav" && !online {
		return "", false
	}
	s.mu.Lock()
	t, failed := s.failed[key]
	s.mu.Unlock()
	if failed && time.Since(t) < iconRetry {
		return "", false
	}
	var urls []string
	switch c.kind {
	case "slug":
		if base == "" {
			base = DefaultIconBase
		}
		base = strings.TrimRight(base, "/")
		urls = []string{base + "/svg/" + c.value + ".svg", base + "/png/" + c.value + ".png"}
	default:
		urls = []string{c.value}
	}
	client := s.client
	if c.kind == "fav" {
		client = s.local
	}
	for _, u := range urls {
		data, ext, err := fetchIcon(ctx, client, u)
		if err != nil {
			continue
		}
		if s.save(key, ext, data) != nil {
			break
		}
		return key, true
	}
	s.mu.Lock()
	s.failed[key] = time.Now()
	s.mu.Unlock()
	return "", false
}

func fetchIcon(ctx context.Context, client *http.Client, u string) ([]byte, string, error) {
	var data []byte
	if strings.HasPrefix(u, "data:") {
		meta, payload, ok := strings.Cut(strings.TrimPrefix(u, "data:"), ",")
		if !ok {
			return nil, "", errors.New("data URI inválida")
		}
		if strings.HasSuffix(meta, ";base64") {
			b, err := base64.StdEncoding.DecodeString(payload)
			if err != nil {
				return nil, "", err
			}
			data = b
		} else {
			p, err := url.PathUnescape(payload)
			if err != nil {
				return nil, "", err
			}
			data = []byte(p)
		}
	} else {
		pu, err := url.Parse(u)
		if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") {
			return nil, "", fmt.Errorf("URL de ícono inválida: %q", u)
		}
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("User-Agent", "Sentinel")
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, "", fmt.Errorf("%s: %s", u, resp.Status)
		}
		data, err = io.ReadAll(io.LimitReader(resp.Body, maxIconBytes+1))
		if err != nil {
			return nil, "", err
		}
	}
	if len(data) == 0 || len(data) > maxIconBytes {
		return nil, "", errors.New("ícono vacío o muy grande")
	}
	ext := sniffIcon(data)
	if ext == "" {
		return nil, "", errors.New("no es una imagen")
	}
	return data, ext, nil
}

// sniffIcon devuelve la extensión según el contenido, o "" si no es una imagen.
func sniffIcon(b []byte) string {
	switch ct := http.DetectContentType(b); {
	case ct == "image/png":
		return ".png"
	case ct == "image/x-icon" || ct == "image/vnd.microsoft.icon":
		return ".ico"
	case ct == "image/webp":
		return ".webp"
	case ct == "image/jpeg":
		return ".jpg"
	case ct == "image/gif":
		return ".gif"
	}
	head := bytes.ToLower(b[:min(len(b), 1024)])
	if bytes.Contains(head, []byte("<svg")) && !bytes.Contains(head, []byte("<html")) {
		return ".svg"
	}
	// .ico con cabecera 00 00 01 00
	if len(b) > 4 && b[0] == 0 && b[1] == 0 && b[2] == 1 && b[3] == 0 {
		return ".ico"
	}
	return ""
}

func (s *iconStore) save(key, ext string, data []byte) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, key+".*.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	tmp.Close()
	if err := os.Rename(tmp.Name(), filepath.Join(s.dir, key+ext)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	s.mu.Lock()
	s.files[key] = key + ext
	s.mu.Unlock()
	return nil
}

// serve manda el archivo de una clave con su tipo y una CSP que no deja correr nada
// (un SVG abierto directo podría traer scripts).
func (s *iconStore) serve(w http.ResponseWriter, r *http.Request, key string) bool {
	f, ok := s.cached(key)
	if !ok {
		return false
	}
	types := map[string]string{".svg": "image/svg+xml", ".png": "image/png", ".webp": "image/webp",
		".ico": "image/x-icon", ".jpg": "image/jpeg", ".gif": "image/gif"}
	w.Header().Set("Content-Type", types[filepath.Ext(f)])
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, filepath.Join(s.dir, f))
	return true
}
