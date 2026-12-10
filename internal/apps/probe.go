package apps

import (
	"context"
	"crypto/tls"
	"errors"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// probeResult es lo que devuelve un GET rápido a "/" de un puerto local.
type probeResult struct {
	HTTP    bool   // respondió HTTP (cualquier código)
	TLS     bool   // habló HTTPS en vez de HTTP
	HTML    bool   // la respuesta es una página
	Title   string // <title> de la página
	Favicon string // URL absoluta (local) del ícono que declara la página
	At      time.Time

	wantsTLS bool // contestó 400 "mandaste HTTP a un puerto HTTPS" (Go, nginx...)
}

const probeTimeout = 1500 * time.Millisecond

// prober hace los GET de prueba y recuerda el resultado un rato por dirección.
type prober struct {
	mu    sync.Mutex
	cache map[string]probeResult
	do    func(ctx context.Context, addr string) probeResult // reemplazable en tests
}

func newProber() *prober {
	return &prober{cache: map[string]probeResult{}, do: probeHTTP}
}

// get devuelve el resultado cacheado si tiene menos de ttl; si no, prueba de nuevo.
func (p *prober) get(ctx context.Context, addr string, ttl time.Duration) probeResult {
	p.mu.Lock()
	r, ok := p.cache[addr]
	p.mu.Unlock()
	if ok && time.Since(r.At) < ttl {
		return r
	}
	r = p.do(ctx, addr)
	r.At = time.Now()
	p.mu.Lock()
	p.cache[addr] = r
	p.mu.Unlock()
	return r
}

// forget borra del cache las direcciones que ya no se usan.
func (p *prober) forget(keep map[string]bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for a := range p.cache {
		if !keep[a] {
			delete(p.cache, a)
		}
	}
}

// probeHTTP prueba http:// y, si del otro lado habla TLS, https:// (sin verificar el certificado).
func probeHTTP(ctx context.Context, addr string) probeResult {
	r, err := probeURL(ctx, "http://"+addr+"/")
	if err == nil && !r.wantsTLS {
		return r
	}
	if r.wantsTLS || looksTLS(err) {
		if rs, err := probeURL(ctx, "https://"+addr+"/"); err == nil {
			rs.TLS = true
			return rs
		}
	}
	r.wantsTLS = false
	return r // si el GET falló, es el resultado vacío: no es HTTP
}

// looksTLS: un servidor TLS que recibe texto plano contesta con un alert (0x15 0x03...)
// o corta la conexión.
func looksTLS(err error) bool {
	s := err.Error()
	return strings.Contains(s, `\x15\x03`) || strings.Contains(s, "malformed HTTP") || errors.Is(err, io.EOF) || strings.Contains(s, "EOF") || strings.Contains(s, "connection reset")
}

var probeTransport = &http.Transport{
	TLSClientConfig:        &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // solo para ver si es web, en la máquina local
	DisableKeepAlives:      true,
	TLSHandshakeTimeout:    probeTimeout,
	DialContext:            (&net.Dialer{Timeout: probeTimeout}).DialContext,
	MaxResponseHeaderBytes: 64 << 10,
}

func probeURL(ctx context.Context, u string) (probeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	start, _ := url.Parse(u)
	client := &http.Client{
		Transport: probeTransport,
		// sigue redirecciones dentro del mismo host:puerto (/ → /login); si se va a otro
		// lado, se queda con la respuesta de redirección (igual es HTTP).
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || req.URL.Host != start.Host {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return probeResult{}, err
	}
	req.Header.Set("User-Agent", "Sentinel")
	req.Header.Set("Accept", "text/html,*/*")
	resp, err := client.Do(req)
	if err != nil {
		return probeResult{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	r := probeResult{HTTP: true}
	if resp.StatusCode == http.StatusBadRequest && strings.Contains(strings.ToLower(string(body)), "https") {
		r.wantsTLS = true
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	head := strings.ToLower(strings.TrimSpace(string(body[:min(len(body), 512)])))
	if strings.Contains(ct, "text/html") || strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html") {
		r.HTML = true
		r.Title, r.Favicon = parseHTML(string(body), resp.Request.URL)
	}
	return r, nil
}

var (
	reTitle = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reLink  = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	reAttr  = regexp.MustCompile(`(?is)\b(rel|href|type|sizes)\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)`)
)

// parseHTML saca el título y el mejor ícono declarado. Sin ícono declarado: /favicon.ico.
func parseHTML(body string, base *url.URL) (title, favicon string) {
	if m := reTitle.FindStringSubmatch(body); m != nil {
		title = strings.Join(strings.Fields(html.UnescapeString(m[1])), " ")
		if r := []rune(title); len(r) > 80 {
			title = string(r[:80])
		}
	}
	bestScore := 0
	for _, tag := range reLink.FindAllString(body, -1) {
		attrs := map[string]string{}
		for _, a := range reAttr.FindAllStringSubmatch(tag, -1) {
			attrs[strings.ToLower(a[1])] = html.UnescapeString(strings.Trim(a[2], `"'`))
		}
		rel := strings.ToLower(attrs["rel"])
		href := attrs["href"]
		if href == "" || !strings.Contains(rel, "icon") || strings.Contains(rel, "mask") {
			continue
		}
		score := 1
		switch {
		case strings.Contains(rel, "apple-touch-icon"):
			score = 4
		case strings.HasSuffix(strings.ToLower(href), ".svg") || strings.Contains(attrs["type"], "svg"):
			score = 3
		case strings.HasSuffix(strings.ToLower(href), ".png"):
			score = 2
		}
		if score > bestScore {
			if u, err := base.Parse(href); err == nil && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "data") {
				bestScore, favicon = score, u.String()
			}
		}
	}
	if favicon == "" && base != nil {
		favicon = (&url.URL{Scheme: base.Scheme, Host: base.Host, Path: "/favicon.ico"}).String()
	}
	return title, favicon
}
