package netmap

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Routes registra las rutas del módulo.
func (m *Module) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/net/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.Status())
	})
	mux.HandleFunc("GET /api/net/devices", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.Devices())
	})
	mux.HandleFunc("GET /api/net/device/{id}", m.handleDevice)
	mux.HandleFunc("PUT /api/net/device/{id}", m.handlePutDevice)
	mux.HandleFunc("POST /api/net/device/{id}/scan", m.handleScanDevice)
	mux.HandleFunc("POST /api/net/scan", func(w http.ResponseWriter, r *http.Request) {
		if m.nmapBin() == "" {
			writeErr(w, http.StatusServiceUnavailable, errNoNmap.Error())
			return
		}
		m.requestScan()
		writeJSON(w, http.StatusAccepted, m.Status())
	})
	mux.HandleFunc("GET /api/net/connections", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.Connections(r.Context()))
	})
	mux.HandleFunc("GET /api/net/dns", m.handleDNS)
	mux.HandleFunc("GET /api/net/map", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.Map(r.Context()))
	})
}

func (m *Module) handleDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	d, ok := m.device(id)
	if !ok {
		writeErr(w, http.StatusNotFound, errNotFound.Error())
		return
	}
	ctx := r.Context()
	now := m.now()
	out := DeviceDetail{Device: d, Presence: []PresenceHour{}, DNSHours: []DNSHour{}, Queries: []Query{},
		TopDomains: []DomainCount{}, TopBlocked: []DomainCount{}, Conns: []Conn{}}
	if m.env.DB != nil {
		if p, err := m.db.presence(ctx, id, now.Add(-7*24*time.Hour)); err == nil {
			out.Presence = p
		}
		if h, err := m.db.dnsHours(ctx, id, now.Add(-24*time.Hour)); err == nil {
			out.DNSHours = h
		}
	}
	// DNS: lo ya leído del registro de AdGuard (no se le pide nada a AdGuard en cada click).
	if m.adguard() != nil && d.Net == "lan" {
		if since := m.dnsSince(now); since > now.Add(-24*time.Hour).UnixMilli() {
			out.DNSFrom = since
		}
		out.Queries, out.TopDomains, out.TopBlocked = m.deviceQueries(d, 100)
		m.mu.RLock()
		info := m.agInfo
		m.mu.RUnlock()
		if info.State == "error" || info.State == "auth_invalid" {
			out.DNSError = "Sin conexión con AdGuard Home: " + info.Error
		}
	}
	// Conexiones vivas que tocan al equipo (solo si se pueden leer).
	if snap := m.Connections(ctx); snap.Available {
		for _, c := range snap.Conns {
			if c.Src.DeviceID == id || c.Dst.DeviceID == id {
				out.Conns = append(out.Conns, c)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// deviceQueries son las últimas consultas ya leídas de las IPs del equipo (hasta n) y sus
// dominios más pedidos y bloqueados entre todas las guardadas.
func (m *Module) deviceQueries(d Device, n int) (recent []Query, top, blocked []DomainCount) {
	ips := map[string]bool{}
	for _, ip := range append([]string{d.IP}, d.IPs...) {
		if ip != "" {
			ips[ip] = true
		}
	}
	all := m.recent(func(c string) bool { return ips[c] }, 0)
	t, b := map[string]int{}, map[string]int{}
	recent = []Query{}
	for _, q := range all {
		if q.Blocked {
			b[q.Domain]++
		} else {
			t[q.Domain]++
		}
		if len(recent) < n {
			q.DeviceID = d.ID
			recent = append(recent, q)
		}
	}
	return recent, topN(t, 15), topN(b, 15)
}

func topN(m map[string]int, n int) []DomainCount {
	out := make([]DomainCount, 0, len(m))
	for d, c := range m {
		out = append(out, DomainCount{Domain: d, N: c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].N != out[j].N {
			return out[i].N > out[j].N
		}
		return out[i].Domain < out[j].Domain
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

func (m *Module) handlePutDevice(w http.ResponseWriter, r *http.Request) {
	var body Override
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	body.Kind = strings.TrimSpace(body.Kind)
	errs := map[string]string{}
	if utf8.RuneCountInString(body.Name) > 60 {
		errs["name"] = "El nombre puede tener hasta 60 letras."
	}
	if body.Kind != "" && !validKind(body.Kind) {
		errs["kind"] = "Tipo desconocido."
	}
	if len(errs) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Hay campos con errores", "errors": errs})
		return
	}
	d, err := m.setOverride(r.Context(), r.PathValue("id"), body)
	if errors.Is(err, errNotFound) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (m *Module) handleScanDevice(w http.ResponseWriter, r *http.Request) {
	d, err := m.scanPorts(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, errNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, errBusy):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, errNoNmap):
		writeErr(w, http.StatusServiceUnavailable, err.Error())
	case err != nil:
		writeErr(w, http.StatusBadGateway, err.Error())
	default:
		writeJSON(w, http.StatusOK, d)
	}
}

// GET /api/net/dns?device=<id>
//
// Toda la red: los totales y la serie por hora de las últimas 24 h salen de /control/stats
// de AdGuard (cacheado un minuto), igual que los top. Si AdGuard no da la serie por hora
// (estadísticas de más de 7 días), salen de lo que Sentinel leyó del registro, con from si
// cubre menos de 24 h. Un equipo: lo leído del registro (net_dns_hour y el buffer en memoria).
func (m *Module) handleDNS(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := m.now()
	dev := r.URL.Query().Get("device")
	m.mu.RLock()
	info := m.agInfo
	m.mu.RUnlock()
	cfg := m.config()
	info.URL, info.Configured = cfg.adguardURL, cfg.adguardURL != ""
	if !info.Configured {
		info.State = "unconfigured"
	}
	out := DNSReport{AdGuard: info, TopDomains: []DomainCount{}, TopBlocked: []DomainCount{}, TopClients: []ClientCount{},
		Hours: []DNSHour{}, Recent: []Query{}}
	var d Device
	if dev != "" {
		var ok bool
		if d, ok = m.device(dev); !ok {
			writeErr(w, http.StatusNotFound, errNotFound.Error())
			return
		}
	}
	if a := m.adguard(); a != nil && dev == "" {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		st, err := m.adStats(c, a)
		cancel()
		if err != nil {
			out.Error = "No se pudieron leer las estadísticas de AdGuard: " + err.Error()
		} else {
			out.Period = st.Period
			out.TopDomains, out.TopBlocked = nonNil(st.TopDomains), nonNil(st.TopBlocked)
			for _, cl := range st.TopClients {
				cl.DeviceID = m.deviceForIP(cl.IP)
				if strings.HasPrefix(cl.DeviceID, "ip:") {
					cl.DeviceID = ""
				} else if d, ok := m.device(cl.DeviceID); ok && cl.Name == "" {
					cl.Name = d.Name
				}
				out.TopClients = append(out.TopClients, cl)
			}
			if hours, q, b, ok := st.Last24(); ok {
				out.Hours, out.Queries, out.Blocked, out.HoursFrom = hours, q, b, "adguard"
			}
		}
	}
	if out.HoursFrom == "" && m.env.DB != nil {
		if h, err := m.db.dnsHours(ctx, dev, now.Add(-24*time.Hour)); err == nil {
			out.Hours = h
		}
		out.Queries, out.Blocked = 0, 0
		for _, h := range out.Hours {
			out.Queries += h.Queries
			out.Blocked += h.Blocked
		}
		out.HoursFrom = "sentinel"
		if since := m.dnsSince(now); since > now.Add(-24*time.Hour).UnixMilli() {
			out.From = since
		}
	}
	if dev != "" {
		out.Recent, out.TopDomains, out.TopBlocked = m.deviceQueries(d, 100)
		out.Period = "últimas consultas"
	} else {
		out.Recent = m.recent(nil, 100)
		for i, q := range out.Recent {
			if id := m.deviceForIP(q.Client); !strings.HasPrefix(id, "ip:") {
				out.Recent[i].DeviceID = id
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func nonNil(l []DomainCount) []DomainCount {
	if l == nil {
		return []DomainCount{}
	}
	return l
}

// Map arma el grafo: internet → router → equipos de la LAN; el server con sus contenedores;
// el tailnet aparte con sus equipos (y una línea a los de la LAN que también están ahí).
func (m *Module) Map(ctx context.Context) NetMap {
	devs := m.Devices()
	out := NetMap{Nodes: []MapNode{{ID: "internet", Kind: "internet", Name: "Internet", Online: true, Group: "internet"}},
		Edges: []MapEdge{}}
	routerID := ""
	selfID := ""
	hasTS := false
	for _, d := range devs {
		if d.Gateway && routerID == "" {
			routerID = "d:" + d.ID
		}
		if d.Self {
			selfID = "d:" + d.ID
		}
		if d.Tailscale != nil {
			hasTS = true
		}
	}
	if routerID == "" {
		routerID = "router"
		out.Nodes = append(out.Nodes, MapNode{ID: routerID, Kind: KindRouter, Name: "Router", Online: true, Group: "lan"})
	}
	out.Edges = append(out.Edges, MapEdge{From: "internet", To: routerID, Kind: "uplink"})
	if hasTS {
		out.Nodes = append(out.Nodes, MapNode{ID: "tailnet", Kind: "tailnet", Name: "Tailscale", Online: true, Group: "tailnet"})
	}
	for _, d := range devs {
		id := "d:" + d.ID
		group := "lan"
		switch {
		case d.Self:
			group = "server"
		case d.Net == "tailscale":
			group = "tailnet"
		}
		out.Nodes = append(out.Nodes, MapNode{ID: id, Kind: d.Kind, Name: d.Name, DeviceID: d.ID, Online: d.Online, IP: d.IP, Group: group})
		switch {
		case id == routerID:
		case d.Net == "tailscale":
			out.Edges = append(out.Edges, MapEdge{From: "tailnet", To: id, Kind: "tailnet"})
		default:
			kind, lbl := "lan", ""
			if d.HA != nil {
				kind, lbl = linkKind(d.HA.Attrs)
			}
			out.Edges = append(out.Edges, MapEdge{From: routerID, To: id, Kind: kind, Label: lbl})
			if d.Tailscale != nil {
				out.Edges = append(out.Edges, MapEdge{From: "tailnet", To: id, Kind: "tailnet"})
			}
		}
	}
	if selfID != "" {
		if ctrs, err := m.side.list(ctx); err == nil {
			sort.Slice(ctrs, func(i, j int) bool { return ctrs[i].Name < ctrs[j].Name })
			for _, c := range ctrs {
				cid := "c:" + c.Name
				ip := ""
				if len(c.IPs) > 0 {
					ip = c.IPs[0]
				}
				out.Nodes = append(out.Nodes, MapNode{ID: cid, Kind: "container", Name: c.Name, Online: true, IP: ip, Group: "server",
					Project: c.Project, Service: c.Service})
				out.Edges = append(out.Edges, MapEdge{From: selfID, To: cid, Kind: "container"})
			}
		}
	}
	return out
}

// linkKind dice si el router ve al equipo por cable o Wi-Fi (según lo que publique la
// integración del router en HA).
func linkKind(attrs map[string]any) (string, string) {
	get := func(k string) string {
		if v, ok := attrs[k].(string); ok {
			return strings.ToLower(v)
		}
		return ""
	}
	if w, ok := attrs["is_wired"].(bool); ok && w {
		return "wired", "cable"
	}
	c := get("connection") + " " + get("connection_type") + " " + get("band")
	switch {
	case strings.Contains(c, "wired") || strings.Contains(c, "lan") || strings.Contains(c, "ethernet"):
		return "wired", "cable"
	case strings.Contains(c, "5g") || strings.Contains(c, "5 g") || strings.Contains(c, "5ghz"):
		return "wifi", "5 GHz"
	case strings.Contains(c, "2g") || strings.Contains(c, "2.4") || strings.Contains(c, "2,4"):
		return "wifi", "2,4 GHz"
	case strings.Contains(c, "6g"):
		return "wifi", "6 GHz"
	case strings.Contains(c, "wifi") || strings.Contains(c, "wireless") || strings.Contains(c, "host_") || strings.Contains(c, "guest"):
		return "wifi", "Wi-Fi"
	}
	return "lan", ""
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
