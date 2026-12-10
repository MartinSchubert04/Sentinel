package agent

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// target es a dónde se empuja: lo comparten el cliente mínimo y el de net/http.
type target struct {
	url      string // URL completa del push
	host     string // para el encabezado Host
	hostport string // para conectar
	path     string
	token    string
	tls      *tls.Config // nil = http
}

func parseTarget(rawURL, token, caFile string) (target, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return target{}, fmt.Errorf("--server inválido: %q (ejemplo: https://sentinel.example.ts.net)", rawURL)
	}
	t := target{host: u.Host, token: token, path: strings.TrimRight(u.Path, "/") + "/api/hosts/push"}
	port := u.Port()
	switch u.Scheme {
	case "http":
		if port == "" {
			port = "80"
		}
	case "https":
		if port == "" {
			port = "443"
		}
		t.tls = &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12,
			ClientSessionCache: tls.NewLRUClientSessionCache(1)}
		if caFile != "" {
			pem, err := os.ReadFile(caFile)
			if err != nil {
				return target{}, err
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pem) {
				return target{}, errors.New("--ca-file: no hay certificados PEM")
			}
			t.tls.RootCAs = pool
		}
	default:
		return target{}, fmt.Errorf("--server: esquema %q (va http o https)", u.Scheme)
	}
	t.hostport = net.JoinHostPort(u.Hostname(), port)
	t.url = u.Scheme + "://" + u.Host + t.path
	return t, nil
}

// errAuth: el server rechazó el token. No tiene sentido reintentar seguido.
var errAuth = errors.New("el server rechazó el token (401/403): revisar el token del equipo en Settings → Equipos")

func checkResponse(code int, body []byte) (core.AgentResponse, error) {
	switch {
	case code == 401 || code == 403:
		return core.AgentResponse{}, errAuth
	case code < 200 || code > 299:
		msg := strings.TrimSpace(string(body[:min(len(body), 200)]))
		return core.AgentResponse{}, fmt.Errorf("el server respondió %d: %s", code, msg)
	}
	r, err := decodeResponse(body)
	if err != nil {
		return r, fmt.Errorf("respuesta del server: %w", err)
	}
	return r, nil
}
