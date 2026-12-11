package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

// notice es un aviso para mandar: una alerta que disparó o que se resolvió.
type notice struct {
	Alert    Alert
	Resolved bool
}

// message es lo que se manda por un canal: uno o varios avisos juntos.
type message struct {
	Title    string
	Text     string // cuerpo sin el link
	Link     string // a la pantalla de Sentinel ("" si no se sabe la dirección)
	Severity string // la más alta
	Test     bool
	Items    []notice
}

// full es título, cuerpo y link en un solo texto (WhatsApp, Telegram).
func (msg message) full() string {
	s := msg.Title
	if msg.Text != "" {
		s += "\n" + msg.Text
	}
	if msg.Link != "" {
		s += "\n" + msg.Link
	}
	return s
}

// channelDef es un canal de aviso.
type channelDef struct {
	ID    string
	Label string
	// check dice qué falta configurar ("" = listo).
	check func(s *core.Store) string
	send  func(ctx context.Context, n *notifier, msg message) error
}

var channels = []channelDef{
	{ID: "ha", Label: "Home Assistant", check: checkHA, send: sendHA},
	{ID: "ntfy", Label: "ntfy", check: checkURL("alerts.ntfy.url", "la URL del topic"), send: sendNtfy},
	{ID: "webhook", Label: "Webhook", check: checkURL("alerts.webhook.url", "la URL"), send: sendWebhook},
	{ID: "waha", Label: "WhatsApp (WAHA)", check: checkWAHA, send: sendWAHA},
	{ID: "telegram", Label: "Telegram", check: checkTelegram, send: sendTelegram},
}

func channelByID(id string) *channelDef {
	for i := range channels {
		if channels[i].ID == id {
			return &channels[i]
		}
	}
	return nil
}

// sendResult es lo último que pasó con un canal.
type sendResult struct {
	TS    int64  `json:"ts"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Test  bool   `json:"test,omitempty"`
}

// notifier junta los avisos durante alerts.group_wait y los manda por cada canal.
type notifier struct {
	m      *Module
	client *http.Client
	ch     chan notice

	mu     sync.Mutex
	last   map[string]sendResult
	sentTo map[int64]map[string]bool // alerta -> canales por los que se avisó que disparó

	telegramAPI string // para los tests
}

func newNotifier(m *Module) *notifier {
	return &notifier{m: m, client: &http.Client{Timeout: 15 * time.Second}, ch: make(chan notice, 1000),
		last: map[string]sendResult{}, sentTo: map[int64]map[string]bool{}, telegramAPI: "https://api.telegram.org"}
}

func (n *notifier) enqueue(x notice) {
	select {
	case n.ch <- x:
	default:
		n.m.log("warn", "cola de avisos llena: se descarta uno", "alert", x.Alert.Key)
	}
}

func (n *notifier) run(ctx context.Context) {
	var batch []notice
	var timer <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case x := <-n.ch:
			batch = append(batch, x)
			if timer == nil {
				timer = time.After(time.Duration(max(store.Float(n.m.env.Settings, "alerts.group_wait", 20), 0) * float64(time.Second)))
			}
		case <-timer:
			timer = nil
			b := batch
			batch = nil
			n.flush(ctx, b)
		}
	}
}

// coalesce saca los pares disparó + se resolvió de la misma alerta en una misma tanda: no
// hace falta avisar de algo que ya pasó.
func coalesce(batch []notice) []notice {
	resolved := map[int64]bool{}
	fired := map[int64]bool{}
	for _, x := range batch {
		if x.Resolved {
			resolved[x.Alert.ID] = true
		} else {
			fired[x.Alert.ID] = true
		}
	}
	out := []notice{}
	for _, x := range batch {
		if fired[x.Alert.ID] && resolved[x.Alert.ID] {
			continue
		}
		out = append(out, x)
	}
	return out
}

// chanConfig son los settings comunes de un canal.
type chanConfig struct {
	enabled   bool
	minSev    string
	quietFrom int
	quietTo   int
	quietCrit bool
}

func (n *notifier) config(id string) chanConfig {
	s := n.m.env.Settings
	p := "alerts." + id + "."
	return chanConfig{
		enabled: store.Bool(s, p+"enabled", false), minSev: store.String(s, p+"min_severity", "warn"),
		quietFrom: store.Int(s, p+"quiet_from", 0), quietTo: store.Int(s, p+"quiet_to", 0), quietCrit: store.Bool(s, p+"quiet_crit", true),
	}
}

// inQuiet: la hora h está en el horario silencioso [from, to) (puede pasar la medianoche).
func inQuiet(h, from, to int) bool {
	switch {
	case from == to:
		return false
	case from < to:
		return h >= from && h < to
	}
	return h >= from || h < to
}

// filter deja los avisos que este canal manda ahora.
func (n *notifier) filter(id string, cfg chanConfig, batch []notice, now time.Time) []notice {
	quiet := inQuiet(now.Hour(), cfg.quietFrom, cfg.quietTo)
	n.mu.Lock()
	defer n.mu.Unlock()
	out := []notice{}
	for _, x := range batch {
		if sevRank[x.Alert.Severity] < sevRank[cfg.minSev] {
			continue
		}
		if quiet && !(cfg.quietCrit && x.Alert.Severity == "crit") {
			continue
		}
		// Que se resolvió: solo a los canales que avisaron que disparó (si se sabe).
		if x.Resolved {
			if sent, ok := n.sentTo[x.Alert.ID]; ok && !sent[id] {
				continue
			}
		}
		out = append(out, x)
	}
	return out
}

func (n *notifier) flush(ctx context.Context, batch []notice) {
	batch = coalesce(batch)
	if len(batch) == 0 {
		return
	}
	now := n.m.now()
	base := n.m.baseURL()
	notified := map[int64]bool{}
	for _, ch := range channels {
		cfg := n.config(ch.ID)
		if !cfg.enabled || ch.check(n.m.env.Settings) != "" {
			continue
		}
		items := n.filter(ch.ID, cfg, batch, now)
		if len(items) == 0 {
			continue
		}
		msg := render(items, base)
		err := n.send(ctx, ch, msg)
		if err != nil {
			continue
		}
		n.mu.Lock()
		for _, x := range items {
			if x.Resolved {
				continue
			}
			notified[x.Alert.ID] = true
			if n.sentTo[x.Alert.ID] == nil {
				n.sentTo[x.Alert.ID] = map[string]bool{}
			}
			n.sentTo[x.Alert.ID][ch.ID] = true
		}
		n.mu.Unlock()
	}
	n.mu.Lock()
	for _, x := range batch {
		if x.Resolved {
			delete(n.sentTo, x.Alert.ID)
		}
	}
	n.mu.Unlock()
	if len(notified) > 0 {
		ids := make([]int64, 0, len(notified))
		for id := range notified {
			ids = append(ids, id)
		}
		n.m.markNotified(ids)
	}
}

// send manda por un canal y anota el resultado.
func (n *notifier) send(ctx context.Context, ch channelDef, msg message) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err := ch.send(ctx, n, msg)
	r := sendResult{TS: n.m.now().UnixMilli(), OK: err == nil, Test: msg.Test}
	if err != nil {
		r.Error = err.Error()
		n.m.log("warn", "no se pudo avisar", "canal", ch.ID, "err", err)
	}
	n.mu.Lock()
	n.last[ch.ID] = r
	n.mu.Unlock()
	return err
}

// test manda un mensaje de prueba por un canal, aunque esté apagado.
func (n *notifier) test(ctx context.Context, id string) error {
	ch := channelByID(id)
	if ch == nil {
		return errors.New("canal desconocido")
	}
	if miss := ch.check(n.m.env.Settings); miss != "" {
		return errors.New(miss)
	}
	base := n.m.baseURL()
	msg := message{Title: core.T("Prueba de Sentinel"), Text: core.Tf("Si llegó este mensaje, el canal %s anda.", ch.Label), Severity: "info", Test: true}
	if base != "" {
		msg.Link = base + "/#/alertas"
	}
	return n.send(ctx, *ch, msg)
}

// baseURL es la dirección de Sentinel para los links ("" si no se sabe).
func (m *Module) baseURL() string {
	if u := strings.TrimRight(strings.TrimSpace(store.String(m.env.Settings, "alerts.base_url", "")), "/"); u != "" {
		return u
	}
	if core.Hooks.TailnetHost != nil {
		if h := core.Hooks.TailnetHost(); h != "" {
			return "https://" + h
		}
	}
	return ""
}

// render arma el mensaje, corto, en el idioma de core.language (core.T: las alertas se
// guardan en castellano y se traducen al mandarlas).
func render(items []notice, base string) message {
	msg := message{Items: items, Severity: "info"}
	for _, x := range items {
		if sevRank[x.Alert.Severity] > sevRank[msg.Severity] {
			msg.Severity = x.Alert.Severity
		}
	}
	link := func(p string) string {
		if base == "" || p == "" {
			return ""
		}
		return base + "/" + p
	}
	if len(items) == 1 {
		a := items[0].Alert
		if items[0].Resolved {
			msg.Title = "Resolved: " + core.T(a.Title)
			msg.Text = core.Tf("Duró %s.", fmtDur((a.Ended-a.Started)/1000))
		} else {
			msg.Title = "[" + sevLabel[a.Severity] + "] " + core.T(a.Title)
			msg.Text = detail(a)
		}
		msg.Link = link(a.Link)
		return msg
	}
	fired, resolved := 0, 0
	for _, x := range items {
		if x.Resolved {
			resolved++
		} else {
			fired++
		}
	}
	var parts []string
	if fired > 0 {
		parts = append(parts, core.T(plural(fired, "alerta nueva", "alertas nuevas")))
	}
	if resolved > 0 {
		parts = append(parts, core.T(plural(resolved, "resuelta", "resueltas")))
	}
	msg.Title = "Sentinel: " + strings.Join(parts, core.T(" y "))
	// Primero las que dispararon, de la más grave a la menos; después las resueltas.
	sorted := slices.Clone(items)
	slices.SortStableFunc(sorted, func(a, b notice) int {
		if a.Resolved != b.Resolved {
			if a.Resolved {
				return 1
			}
			return -1
		}
		return sevRank[b.Alert.Severity] - sevRank[a.Alert.Severity]
	})
	var lines []string
	for i, x := range sorted {
		if i == 10 {
			lines = append(lines, core.Tf("… y %d más", len(sorted)-10))
			break
		}
		if x.Resolved {
			lines = append(lines, "• Resolved: "+core.T(x.Alert.Title))
		} else {
			l := "• [" + sevLabel[x.Alert.Severity] + "] " + core.T(x.Alert.Title)
			if d := detail(x.Alert); d != "" {
				l += ": " + d
			}
			lines = append(lines, l)
		}
	}
	msg.Text = strings.Join(lines, "\n")
	msg.Link = link("#/alertas")
	return msg
}

func detail(a Alert) string {
	switch {
	case a.Text != "" && a.Limit != "":
		return core.T(a.Text) + " (" + core.T(a.Limit) + ")"
	case a.Text != "":
		return core.T(a.Text)
	}
	return core.T(a.Limit)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// ---------- canales ----------

func checkURL(key, what string) func(s *core.Store) string {
	return func(s *core.Store) string {
		if strings.TrimSpace(store.String(s, key, "")) == "" {
			return "falta " + what
		}
		return ""
	}
}

func secret(s *core.Store, key string) string {
	if s == nil || s.Secret == nil {
		return ""
	}
	v, _ := s.Secret(key)
	return strings.TrimSpace(v)
}

// post manda JSON y devuelve error si la respuesta no es 2xx (con un pedazo del cuerpo).
func (n *notifier) post(ctx context.Context, u string, body any, headers map[string]string) ([]byte, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Sentinel/"+core.Version)
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	res, err := n.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sin respuesta: %w", err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return out, fmt.Errorf("respondió %d: %s", res.StatusCode, truncate(strings.TrimSpace(string(out)), 200))
	}
	return out, nil
}

func checkHA(s *core.Store) string {
	if len(haServices(s)) == 0 {
		return "falta al menos un servicio de notify"
	}
	if core.Hooks.HomeNotify == nil {
		return "el módulo Hogar no está"
	}
	return ""
}

func haServices(s *core.Store) []string {
	var out []string
	for _, x := range store.List(s, "alerts.ha.services") {
		if x = strings.TrimPrefix(strings.TrimSpace(x), "notify."); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func sendHA(ctx context.Context, n *notifier, msg message) error {
	var errs []string
	for _, svc := range haServices(n.m.env.Settings) {
		if err := core.Hooks.HomeNotify(ctx, svc, msg.Title, msg.Text, msg.Link); err != nil {
			errs = append(errs, "notify."+svc+": "+err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

var ntfyPriority = map[string]int{"info": 3, "warn": 4, "crit": 5}
var ntfyTags = map[string]string{"info": "information_source", "warn": "warning", "crit": "rotating_light"}

// sendNtfy publica con JSON en la raíz del server (así título y texto van en UTF-8 sin
// problemas con los headers).
func sendNtfy(ctx context.Context, n *notifier, msg message) error {
	raw := strings.TrimSpace(store.String(n.m.env.Settings, "alerts.ntfy.url", ""))
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("la URL del topic no es válida")
	}
	p := strings.Trim(u.Path, "/")
	i := strings.LastIndex(p, "/")
	topic := p[i+1:]
	if topic == "" {
		return errors.New("a la URL le falta el topic (https://ntfy.sh/mi-topic)")
	}
	u.Path = "/" + p[:max(i, 0)]
	u.RawQuery = ""
	body := map[string]any{"topic": topic, "title": msg.Title, "message": msg.Text, "priority": ntfyPriority[msg.Severity],
		"tags": []string{ntfyTags[msg.Severity]}}
	if msg.Text == "" {
		body["message"] = msg.Title
	}
	if msg.Link != "" {
		body["click"] = msg.Link
	}
	headers := map[string]string{}
	if t := secret(n.m.env.Settings, "alerts.ntfy.token"); t != "" {
		headers["Authorization"] = "Bearer " + t
	}
	_, err = n.post(ctx, u.String(), body, headers)
	return err
}

// webhookAlert es cada alerta en el JSON del webhook.
type webhookAlert struct {
	ID       int64    `json:"id"`
	Rule     string   `json:"rule"`
	Severity string   `json:"severity"`
	State    string   `json:"state"` // firing | resolved
	Title    string   `json:"title"`
	Text     string   `json:"text"`
	Limit    string   `json:"limit"`
	Value    *float64 `json:"value"`
	Started  int64    `json:"started"`
	Ended    int64    `json:"ended,omitempty"`
}

func sendWebhook(ctx context.Context, n *notifier, msg message) error {
	alerts := []webhookAlert{}
	for _, x := range msg.Items {
		a := x.Alert
		st := "firing"
		if x.Resolved {
			st = "resolved"
		}
		alerts = append(alerts, webhookAlert{a.ID, a.Rule, a.Severity, st, a.Title, a.Text, a.Limit, a.Value, a.Started, a.Ended})
	}
	body := map[string]any{"source": "sentinel", "title": msg.Title, "text": msg.Text, "link": msg.Link,
		"severity": msg.Severity, "test": msg.Test, "alerts": alerts}
	headers := map[string]string{}
	if t := secret(n.m.env.Settings, "alerts.webhook.token"); t != "" {
		headers["Authorization"] = "Bearer " + t
	}
	_, err := n.post(ctx, strings.TrimSpace(store.String(n.m.env.Settings, "alerts.webhook.url", "")), body, headers)
	return err
}

func checkWAHA(s *core.Store) string {
	switch {
	case strings.TrimSpace(store.String(s, "alerts.waha.url", "")) == "":
		return "falta la URL de WAHA"
	case strings.TrimSpace(store.String(s, "alerts.waha.chat_id", "")) == "":
		return "falta el chat"
	}
	return ""
}

func sendWAHA(ctx context.Context, n *notifier, msg message) error {
	s := n.m.env.Settings
	base := strings.TrimRight(strings.TrimSpace(store.String(s, "alerts.waha.url", "")), "/")
	session := strings.TrimSpace(store.String(s, "alerts.waha.session", "default"))
	if session == "" {
		session = "default"
	}
	body := map[string]any{"session": session, "chatId": strings.TrimSpace(store.String(s, "alerts.waha.chat_id", "")), "text": msg.full()}
	_, err := n.post(ctx, base+"/api/sendText", body, map[string]string{"X-Api-Key": secret(s, "alerts.waha.api_key")})
	return err
}

func checkTelegram(s *core.Store) string {
	switch {
	case secret(s, "alerts.telegram.bot_token") == "":
		return "falta el token del bot"
	case strings.TrimSpace(store.String(s, "alerts.telegram.chat_id", "")) == "":
		return "falta el chat id"
	}
	return ""
}

func sendTelegram(ctx context.Context, n *notifier, msg message) error {
	s := n.m.env.Settings
	u := strings.TrimRight(n.telegramAPI, "/") + "/bot" + secret(s, "alerts.telegram.bot_token") + "/sendMessage"
	body := map[string]any{"chat_id": strings.TrimSpace(store.String(s, "alerts.telegram.chat_id", "")), "text": msg.full(),
		"disable_web_page_preview": true}
	out, err := n.post(ctx, u, body, nil)
	if err != nil {
		// El token va en la URL: que no aparezca en el error.
		return errors.New(strings.ReplaceAll(err.Error(), secret(s, "alerts.telegram.bot_token"), "***"))
	}
	var r struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if json.Unmarshal(out, &r) == nil && !r.OK {
		return errors.New("Telegram: " + r.Description)
	}
	return nil
}

// status es GET /api/alerts/channels.
type channelStatus struct {
	ID        string      `json:"id"`
	Label     string      `json:"label"`
	Enabled   bool        `json:"enabled"`
	Missing   string      `json:"missing,omitempty"` // qué falta configurar
	MinSev    string      `json:"min_severity"`
	Quiet     string      `json:"quiet,omitempty"` // "0–8 h"
	QuietCrit bool        `json:"quiet_crit"`
	Last      *sendResult `json:"last"`
}

func (n *notifier) status() []channelStatus {
	out := []channelStatus{}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, ch := range channels {
		cfg := n.config(ch.ID)
		st := channelStatus{ID: ch.ID, Label: ch.Label, Enabled: cfg.enabled, Missing: ch.check(n.m.env.Settings), MinSev: cfg.minSev, QuietCrit: cfg.quietCrit}
		if cfg.quietFrom != cfg.quietTo {
			st.Quiet = fmt.Sprintf("%d–%d h", cfg.quietFrom, cfg.quietTo)
		}
		if r, ok := n.last[ch.ID]; ok {
			st.Last = &r
		}
		out = append(out, st)
	}
	return out
}
