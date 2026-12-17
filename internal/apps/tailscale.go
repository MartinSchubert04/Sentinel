package apps

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

// tsInfo es lo que se sabe de Tailscale en este equipo: el nombre MagicDNS, las IPs y qué
// puertos locales publica `tailscale serve`.
type tsInfo struct {
	DNSName string   // nombre MagicDNS del equipo, sin el punto final
	Suffix  string   // sufijo del tailnet
	IPs     []string // IPs de Tailscale del equipo
	// Web: puerto local → URL https (o http) servida por tailscale serve.
	Web map[int]string
	// TCP: puerto local → puerto del tailnet que lo reenvía tal cual (TCPForward).
	TCP map[int]tcpFwd
}

type tcpFwd struct {
	Port int  // puerto en el tailnet
	TLS  bool // tailscale termina TLS (TerminateTLS): del lado del tailnet es https
}

// tsStatus es la parte de `tailscale status --json` que usamos.
type tsStatus struct {
	BackendState   string `json:"BackendState"`
	MagicDNSSuffix string `json:"MagicDNSSuffix"`
	Self           *struct {
		DNSName      string   `json:"DNSName"`
		HostName     string   `json:"HostName"`
		TailscaleIPs []string `json:"TailscaleIPs"`
	} `json:"Self"`
}

// tsServe es `tailscale serve status --json` (ipn.ServeConfig).
type tsServe struct {
	TCP map[string]struct {
		HTTPS        bool   `json:"HTTPS"`
		HTTP         bool   `json:"HTTP"`
		TCPForward   string `json:"TCPForward"`
		TerminateTLS string `json:"TerminateTLS"`
	} `json:"TCP"`
	Web map[string]struct {
		Handlers map[string]struct {
			Proxy string `json:"Proxy"`
		} `json:"Handlers"`
	} `json:"Web"`
	// Foreground: sesiones de `tailscale serve` en primer plano, con la misma forma.
	Foreground map[string]json.RawMessage `json:"Foreground"`
}

// parseTailscale arma tsInfo con las salidas de status y serve (cualquiera puede faltar).
func parseTailscale(statusJSON, serveJSON []byte) tsInfo {
	ti := tsInfo{Web: map[int]string{}, TCP: map[int]tcpFwd{}}
	var st tsStatus
	if json.Unmarshal(statusJSON, &st) == nil && st.Self != nil {
		ti.DNSName = strings.TrimSuffix(st.Self.DNSName, ".")
		ti.Suffix = strings.TrimSuffix(st.MagicDNSSuffix, ".")
		ti.IPs = st.Self.TailscaleIPs
	}
	var sv tsServe
	if len(serveJSON) == 0 || json.Unmarshal(serveJSON, &sv) != nil {
		return ti
	}
	ti.addServe(&sv)
	for _, raw := range sv.Foreground {
		var fg tsServe
		if json.Unmarshal(raw, &fg) == nil {
			ti.addServe(&fg)
		}
	}
	return ti
}

func (ti *tsInfo) addServe(sv *tsServe) {
	// HTTP(S): host:puerto → handlers por ruta. Se prefiere la ruta "/" y, entre varias
	// publicaciones del mismo puerto local, la de 443 (sin puerto en la URL).
	type cand struct {
		url      string
		rootPath bool
		port     int
	}
	best := map[int]cand{}
	hostPorts := make([]string, 0, len(sv.Web))
	for hp := range sv.Web {
		hostPorts = append(hostPorts, hp)
	}
	sort.Strings(hostPorts)
	for _, hp := range hostPorts {
		web := sv.Web[hp]
		host, portStr, err := net.SplitHostPort(hp)
		if err != nil {
			continue
		}
		sport, _ := strconv.Atoi(portStr)
		scheme := "https"
		if t, ok := sv.TCP[portStr]; ok && t.HTTP && !t.HTTPS {
			scheme = "http"
		}
		paths := make([]string, 0, len(web.Handlers))
		for p := range web.Handlers {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			lp := localPort(web.Handlers[p].Proxy)
			if lp == 0 {
				continue
			}
			u := scheme + "://" + host
			if !(scheme == "https" && sport == 443) && !(scheme == "http" && sport == 80) {
				u += ":" + portStr
			}
			if p != "/" {
				u += p
			}
			c := cand{url: u, rootPath: p == "/", port: sport}
			old, ok := best[lp]
			if !ok || (c.rootPath && !old.rootPath) || (c.rootPath == old.rootPath && c.port == 443 && old.port != 443) {
				best[lp] = c
			}
		}
	}
	for lp, c := range best {
		ti.Web[lp] = c.url
	}
	for portStr, t := range sv.TCP {
		if t.TCPForward == "" {
			continue
		}
		lp := localPort(t.TCPForward)
		sport, _ := strconv.Atoi(portStr)
		if lp == 0 || sport == 0 {
			continue
		}
		if old, ok := ti.TCP[lp]; !ok || sport < old.Port {
			ti.TCP[lp] = tcpFwd{Port: sport, TLS: t.TerminateTLS != ""}
		}
	}
}

// localPort devuelve el puerto si el destino es este mismo equipo (localhost o 127.0.0.1).
// Acepta "http://127.0.0.1:8123", "https+insecure://localhost:8443", "127.0.0.1:3000" o "3000".
func localPort(target string) int {
	target = strings.TrimSpace(target)
	if target == "" {
		return 0
	}
	if n, err := strconv.Atoi(target); err == nil {
		return n
	}
	hostport := target
	if strings.Contains(target, "://") {
		u, err := url.Parse(target)
		if err != nil {
			return 0
		}
		hostport = u.Host
		if u.Port() == "" {
			switch {
			case strings.HasPrefix(u.Scheme, "https"):
				hostport += ":443"
			default:
				hostport += ":80"
			}
		}
	}
	host, p, err := net.SplitHostPort(hostport)
	if err != nil {
		return 0
	}
	switch host {
	case "127.0.0.1", "localhost", "::1", "0.0.0.0", "":
	default:
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// shortName es el nombre del equipo sin el sufijo del tailnet ("server"): MagicDNS lo
// resuelve igual en los equipos del tailnet.
func (ti *tsInfo) shortName() string {
	s, _, _ := strings.Cut(ti.DNSName, ".")
	return s
}

// hasIP dice si ip es una de las IPs de Tailscale del equipo.
func (ti *tsInfo) hasIP(ip string) bool {
	for _, x := range ti.IPs {
		if x == ip {
			return true
		}
	}
	return false
}

// readTailscale corre los dos comandos de la CLI. Si tailscale no está, devuelve vacío.
func readTailscale(ctx context.Context, bin string) tsInfo {
	if bin == "" {
		bin = "tailscale"
	}
	if _, err := exec.LookPath(bin); err != nil {
		return parseTailscale(nil, nil)
	}
	run := func(args ...string) []byte {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		out, err := exec.CommandContext(c, bin, args...).Output()
		if err != nil {
			return nil
		}
		return out
	}
	return parseTailscale(run("status", "--json", "--peers=false"), run("serve", "status", "--json"))
}
