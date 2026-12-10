package netmap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// errAdGuardAuth: AdGuard Home rechazó el usuario o la clave.
var errAdGuardAuth = errors.New("AdGuard Home rechazó el usuario o la clave")

// adguard es un cliente de solo lectura de la API de AdGuard Home (/control/...).
type adguard struct {
	base, user, pass string
	hc               *http.Client
}

func newAdGuard(base, user, pass string) *adguard {
	return &adguard{base: strings.TrimRight(base, "/"), user: user, pass: pass, hc: &http.Client{Timeout: 10 * time.Second}}
}

func (a *adguard) get(ctx context.Context, path string, q url.Values, v any) error {
	u := a.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	if a.user != "" || a.pass != "" {
		req.SetBasicAuth(a.user, a.pass)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := a.hc.Do(req)
	if err != nil {
		return fmt.Errorf("AdGuard Home no responde: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return errAdGuardAuth
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("AdGuard Home respondió %s en %s", resp.Status, path)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("AdGuard Home mandó algo que no se entiende en %s: %w", path, err)
	}
	return nil
}

// status devuelve la versión de AdGuard Home (y sirve para probar usuario y clave).
func (a *adguard) status(ctx context.Context) (string, error) {
	var st struct {
		Version string `json:"version"`
		Running bool   `json:"running"`
	}
	if err := a.get(ctx, "/control/status", nil, &st); err != nil {
		return "", err
	}
	return strings.TrimPrefix(st.Version, "v"), nil
}

// adQuery es una consulta del registro con lo que hace falta para nombrar IPs remotas.
type adQuery struct {
	Query
	Answers    []string // IPs y CNAMEs de la respuesta
	ClientName string
	TimeRaw    string // como lo manda AdGuard, para paginar con older_than
}

// blockedReasons son los motivos que significan "no se respondió lo pedido".
var blockedReasons = map[string]bool{
	"FilteredBlackList": true, "FilteredSafeBrowsing": true, "FilteredParental": true,
	"FilteredBlockedService": true, "FilteredInvalid": true,
}

// querylog pide el registro de consultas, de la más nueva a la más vieja. olderThan es el
// "oldest" de la página anterior (vacío = desde ahora); search filtra por cliente o dominio.
func (a *adguard) querylog(ctx context.Context, olderThan, search string, limit int) ([]adQuery, string, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if olderThan != "" {
		q.Set("older_than", olderThan)
	}
	if search != "" {
		q.Set("search", search)
	}
	var raw struct {
		Data []struct {
			Answer []struct {
				Type  string `json:"type"`
				Value any    `json:"value"`
			} `json:"answer"`
			Cached     bool   `json:"cached"`
			Client     string `json:"client"`
			ClientInfo *struct {
				Name string `json:"name"`
			} `json:"client_info"`
			Elapsed  any `json:"elapsedMs"`
			Question struct {
				Name string `json:"name"`
				Type string `json:"type"`
			} `json:"question"`
			Reason string `json:"reason"`
			Time   string `json:"time"`
		} `json:"data"`
		Oldest string `json:"oldest"`
	}
	if err := a.get(ctx, "/control/querylog", q, &raw); err != nil {
		return nil, "", err
	}
	out := make([]adQuery, 0, len(raw.Data))
	for _, d := range raw.Data {
		t, err := time.Parse(time.RFC3339Nano, d.Time)
		if err != nil {
			continue
		}
		it := adQuery{
			Query: Query{
				T: t.UnixMilli(), Domain: strings.TrimSuffix(d.Question.Name, "."), Type: d.Question.Type,
				Client: d.Client, Blocked: blockedReasons[d.Reason], Reason: d.Reason, Ms: anyFloat(d.Elapsed),
				Cached: d.Cached,
			},
			TimeRaw: d.Time,
		}
		if d.ClientInfo != nil {
			it.ClientName = d.ClientInfo.Name
		}
		for _, ans := range d.Answer {
			s, ok := ans.Value.(string)
			if !ok || s == "" {
				continue
			}
			it.Answers = append(it.Answers, strings.TrimSuffix(s, "."))
		}
		if len(it.Answers) > 0 {
			it.Answer = it.Answers[0]
		}
		out = append(out, it)
	}
	return out, raw.Oldest, nil
}

func anyFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return f
	}
	return 0
}

// adStats es /control/stats resumido.
type adStats struct {
	Queries, Blocked int
	TopDomains       []DomainCount
	TopBlocked       []DomainCount
	TopClients       []ClientCount
	Period           string // lo que cubren las estadísticas, en castellano ("" si no se sabe)
	// Hours son las series por hora (la última es la hora en curso), si AdGuard las da por
	// hora (estadísticas de hasta 7 días); vacío si las da por día.
	Hours []DNSHour
}

// Last24 suma las últimas 24 horas de la serie por hora. ok = false si no hay serie por hora.
func (s adStats) Last24() (hours []DNSHour, queries, blocked int, ok bool) {
	if len(s.Hours) == 0 {
		return nil, 0, 0, false
	}
	hours = s.Hours
	if len(hours) > 24 {
		hours = hours[len(hours)-24:]
	}
	for _, h := range hours {
		queries += h.Queries
		blocked += h.Blocked
	}
	return hours, queries, blocked, true
}

// stats pide las estadísticas de AdGuard (los top son listas de objetos de una sola clave).
func (a *adguard) stats(ctx context.Context) (adStats, error) {
	return a.statsAt(ctx, time.Now())
}

func (a *adguard) statsAt(ctx context.Context, now time.Time) (adStats, error) {
	var raw struct {
		NumQueries int               `json:"num_dns_queries"`
		NumBlocked int               `json:"num_blocked_filtering"`
		TopQueried []map[string]any  `json:"top_queried_domains"`
		TopBlocked []map[string]any  `json:"top_blocked_domains"`
		TopClients []map[string]any  `json:"top_clients"`
		TimeUnits  string            `json:"time_units"`
		DNSQueries []json.RawMessage `json:"dns_queries"`
		BlockedSer []json.RawMessage `json:"blocked_filtering"`
		Interval   *float64          `json:"interval"`
	}
	if err := a.get(ctx, "/control/stats", nil, &raw); err != nil {
		return adStats{}, err
	}
	s := adStats{
		Queries: raw.NumQueries, Blocked: raw.NumBlocked,
		TopDomains: domainCounts(raw.TopQueried), TopBlocked: domainCounts(raw.TopBlocked),
		TopClients: []ClientCount{},
	}
	for _, m := range raw.TopClients {
		for k, v := range m {
			s.TopClients = append(s.TopClients, ClientCount{IP: k, N: int(anyFloat(v))})
		}
	}
	sort.SliceStable(s.TopClients, func(i, j int) bool { return s.TopClients[i].N > s.TopClients[j].N })
	if raw.TimeUnits == "hours" && len(raw.DNSQueries) > 0 {
		// Un punto por hora; el último es la hora en curso.
		end := now.Truncate(time.Hour)
		n := len(raw.DNSQueries)
		s.Hours = make([]DNSHour, n)
		for i, v := range raw.DNSQueries {
			h := DNSHour{T: end.Add(-time.Duration(n-1-i) * time.Hour).UnixMilli(), Queries: rawInt(v)}
			if i < len(raw.BlockedSer) {
				h.Blocked = rawInt(raw.BlockedSer[i])
			}
			s.Hours[i] = h
		}
	}
	// Período: dns_queries tiene un punto por unidad (horas o días).
	n := len(raw.DNSQueries)
	switch {
	case raw.TimeUnits == "hours" && n > 0 && n <= 24:
		s.Period = "24 horas"
	case raw.TimeUnits == "hours" && n > 24:
		s.Period = fmt.Sprintf("%d horas", n)
	case raw.TimeUnits == "days" && n == 1:
		s.Period = "1 día"
	case raw.TimeUnits == "days" && n > 1:
		s.Period = fmt.Sprintf("%d días", n)
	}
	if s.Period == "" {
		// Versiones nuevas: GET /control/stats/config → {"interval": ms}.
		var cfg struct {
			Interval float64 `json:"interval"`
		}
		if a.get(ctx, "/control/stats/config", nil, &cfg) == nil && cfg.Interval > 0 {
			s.Period = periodText(time.Duration(cfg.Interval) * time.Millisecond)
		}
	}
	return s, nil
}

func rawInt(b json.RawMessage) int {
	var f float64
	if json.Unmarshal(b, &f) != nil {
		return 0
	}
	return int(f)
}

func periodText(d time.Duration) string {
	h := int(d.Hours())
	switch {
	case h <= 0:
		return ""
	case h < 48 && h%24 != 0:
		return fmt.Sprintf("%d horas", h)
	case h == 24:
		return "24 horas"
	default:
		days := h / 24
		if days == 1 {
			return "1 día"
		}
		return fmt.Sprintf("%d días", days)
	}
}

func domainCounts(list []map[string]any) []DomainCount {
	out := make([]DomainCount, 0, len(list))
	for _, m := range list {
		for k, v := range m {
			out = append(out, DomainCount{Domain: k, N: int(anyFloat(v))})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].N > out[j].N })
	return out
}

// adClient es un cliente que AdGuard conoce: los cargados a mano (con sus ids: IPs, MACs o
// rangos) y los automáticos (de DHCP, rDNS, /etc/hosts o ARP).
type adClient struct {
	Name   string
	IDs    []string
	Auto   bool
	Source string
}

// clients pide los clientes conocidos.
func (a *adguard) clients(ctx context.Context) ([]adClient, error) {
	var raw struct {
		Clients []struct {
			Name string   `json:"name"`
			IDs  []string `json:"ids"`
		} `json:"clients"`
		Auto []struct {
			Name   string `json:"name"`
			IP     string `json:"ip"`
			Source string `json:"source"`
		} `json:"auto_clients"`
	}
	if err := a.get(ctx, "/control/clients", nil, &raw); err != nil {
		return nil, err
	}
	out := make([]adClient, 0, len(raw.Clients)+len(raw.Auto))
	for _, c := range raw.Clients {
		out = append(out, adClient{Name: c.Name, IDs: c.IDs, Source: "persistent"})
	}
	for _, c := range raw.Auto {
		if c.IP == "" {
			continue
		}
		out = append(out, adClient{Name: c.Name, IDs: []string{c.IP}, Auto: true, Source: c.Source})
	}
	return out, nil
}
