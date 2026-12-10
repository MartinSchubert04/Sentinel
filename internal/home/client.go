package home

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// Cliente del WebSocket de Home Assistant (/api/websocket). El protocolo:
//
//	HA → {"type":"auth_required","ha_version":"…"}
//	nos → {"type":"auth","access_token":"…"}
//	HA → {"type":"auth_ok"} | {"type":"auth_invalid","message":"…"}
//	nos → {"id":N,"type":"<comando>",…}
//	HA → {"id":N,"type":"result","success":true,"result":…} | {…,"success":false,"error":{"code","message"}}
//	HA → {"id":N,"type":"event","event":…}      (de una suscripción hecha con el id N)
//	nos → {"id":N,"type":"ping"} → HA {"id":N,"type":"pong"}

// errAuth: el token no sirve. No tiene sentido reintentar seguido.
var errAuth = errors.New("Home Assistant rechazó el token")

// haError es un error que devolvió un comando ("unauthorized", "unknown_command"...).
type haError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *haError) Error() string { return e.Code + ": " + e.Message }

func isUnauthorized(err error) bool {
	var he *haError
	return errors.As(err, &he) && he.Code == "unauthorized"
}

func isUnknownCommand(err error) bool {
	var he *haError
	return errors.As(err, &he) && he.Code == "unknown_command"
}

type wsMsg struct {
	ID      int64           `json:"id"`
	Type    string          `json:"type"`
	Success bool            `json:"success"`
	Result  json.RawMessage `json:"result"`
	Error   *haError        `json:"error"`
	Event   json.RawMessage `json:"event"`
	Message string          `json:"message"`
	Version string          `json:"ha_version"`
}

type reply struct {
	result json.RawMessage
	err    error
}

// conn es una conexión autenticada. Los eventos de cada suscripción se atienden en la
// goroutine que lee, en orden: el handler no puede llamar a call (se trabaría).
type conn struct {
	ws      *websocket.Conn
	version string
	nextID  atomic.Int64

	mu      sync.Mutex
	pending map[int64]chan reply
	subs    map[int64]func(json.RawMessage)

	done   chan struct{}
	errMu  sync.Mutex
	closeE error
}

// wsURL pasa http(s)://host[:puerto][/base] a ws(s)://…/api/websocket.
func wsURL(base string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("URL de Home Assistant inválida: %q", base)
	}
	switch u.Scheme {
	case "http", "ws":
		u.Scheme = "ws"
	case "https", "wss":
		u.Scheme = "wss"
	default:
		return "", fmt.Errorf("URL de Home Assistant inválida: %q", base)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/websocket"
	u.RawQuery, u.Fragment = "", ""
	return u.String(), nil
}

// dial conecta y se autentica. Lo que tarde más de 15 s cuenta como error.
func dial(ctx context.Context, base, token string) (*conn, error) {
	addr, err := wsURL(base)
	if err != nil {
		return nil, err
	}
	hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(hctx, addr, &websocket.DialOptions{HTTPClient: &http.Client{Timeout: 15 * time.Second}})
	if err != nil {
		return nil, fmt.Errorf("no se pudo abrir el WebSocket de Home Assistant: %w", err)
	}
	// get_states y los registros de una casa grande pesan varios MB.
	ws.SetReadLimit(64 << 20)
	c := &conn{ws: ws, pending: map[int64]chan reply{}, subs: map[int64]func(json.RawMessage){}, done: make(chan struct{})}

	read := func() (wsMsg, error) {
		var m wsMsg
		_, b, err := ws.Read(hctx)
		if err == nil {
			err = json.Unmarshal(b, &m)
		}
		return m, err
	}
	m, err := read()
	if err != nil || m.Type != "auth_required" {
		ws.CloseNow()
		if err == nil {
			err = fmt.Errorf("respuesta inesperada %q", m.Type)
		}
		return nil, fmt.Errorf("Home Assistant no pidió autenticación: %w", err)
	}
	c.version = m.Version
	auth, _ := json.Marshal(map[string]string{"type": "auth", "access_token": token})
	if err := ws.Write(hctx, websocket.MessageText, auth); err != nil {
		ws.CloseNow()
		return nil, err
	}
	if m, err = read(); err != nil {
		ws.CloseNow()
		return nil, err
	}
	switch m.Type {
	case "auth_ok":
		if m.Version != "" {
			c.version = m.Version
		}
	case "auth_invalid":
		ws.CloseNow()
		if m.Message != "" {
			return nil, fmt.Errorf("%w: %s", errAuth, m.Message)
		}
		return nil, errAuth
	default:
		ws.CloseNow()
		return nil, fmt.Errorf("respuesta inesperada a la autenticación: %q", m.Type)
	}
	go c.readLoop()
	return c, nil
}

func (c *conn) readLoop() {
	ctx := context.Background()
	for {
		_, b, err := c.ws.Read(ctx)
		if err != nil {
			c.fail(err)
			return
		}
		b = bytes.TrimSpace(b)
		// Con coalesce_messages HA manda listas; no lo pedimos, pero no cuesta entenderlas.
		if len(b) > 0 && b[0] == '[' {
			var list []json.RawMessage
			if json.Unmarshal(b, &list) == nil {
				for _, x := range list {
					c.dispatch(x)
				}
			}
			continue
		}
		c.dispatch(b)
	}
}

func (c *conn) dispatch(b []byte) {
	var m wsMsg
	if json.Unmarshal(b, &m) != nil {
		return
	}
	switch m.Type {
	case "result", "pong":
		c.mu.Lock()
		ch := c.pending[m.ID]
		delete(c.pending, m.ID)
		c.mu.Unlock()
		if ch == nil {
			return
		}
		r := reply{result: m.Result}
		if m.Type == "result" && !m.Success {
			r.err = m.Error
			if m.Error == nil {
				r.err = &haError{Code: "unknown_error", Message: "el comando falló sin decir por qué"}
			}
		}
		ch <- r
	case "event":
		c.mu.Lock()
		fn := c.subs[m.ID]
		c.mu.Unlock()
		if fn != nil {
			fn(m.Event)
		}
	}
}

// fail cierra la conexión y destraba a todos los que esperan.
func (c *conn) fail(err error) {
	c.errMu.Lock()
	if c.closeE != nil {
		c.errMu.Unlock()
		return
	}
	if err == nil {
		err = errors.New("conexión cerrada")
	}
	c.closeE = err
	c.errMu.Unlock()
	c.ws.CloseNow()
	c.mu.Lock()
	for id, ch := range c.pending {
		ch <- reply{err: err}
		delete(c.pending, id)
	}
	c.mu.Unlock()
	close(c.done)
}

func (c *conn) err() error {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return c.closeE
}

func (c *conn) close() { c.fail(errors.New("conexión cerrada por Sentinel")) }

// send manda un comando con id nuevo y devuelve el canal de la respuesta. Si onEvent no es
// nil, queda anotado antes de mandar, así no se pierde el primer evento.
func (c *conn) send(ctx context.Context, cmd map[string]any, onEvent func(json.RawMessage)) (int64, chan reply, error) {
	id := c.nextID.Add(1)
	cmd["id"] = id
	b, err := json.Marshal(cmd)
	if err != nil {
		return 0, nil, err
	}
	ch := make(chan reply, 1)
	c.mu.Lock()
	if e := c.err(); e != nil {
		c.mu.Unlock()
		return 0, nil, e
	}
	c.pending[id] = ch
	if onEvent != nil {
		c.subs[id] = onEvent
	}
	c.mu.Unlock()
	if err := c.ws.Write(ctx, websocket.MessageText, b); err != nil {
		c.fail(err)
		return 0, nil, err
	}
	return id, ch, nil
}

// call manda un comando y espera el resultado (60 s como mucho).
func (c *conn) call(ctx context.Context, cmd map[string]any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	id, ch, err := c.send(ctx, cmd, nil)
	if err != nil {
		return nil, err
	}
	select {
	case r := <-ch:
		return r.result, r.err
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("%s: Home Assistant no respondió a tiempo", cmd["type"])
	}
}

// subscribe manda un comando de suscripción; los eventos llegan a fn.
func (c *conn) subscribe(ctx context.Context, cmd map[string]any, fn func(json.RawMessage)) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	id, ch, err := c.send(ctx, cmd, fn)
	if err == nil {
		select {
		case r := <-ch:
			err = r.err
		case <-ctx.Done():
			err = fmt.Errorf("%s: Home Assistant no respondió a tiempo", cmd["type"])
		}
	}
	if err != nil && id != 0 {
		c.mu.Lock()
		delete(c.subs, id)
		delete(c.pending, id)
		c.mu.Unlock()
	}
	return err
}

func (c *conn) ping(ctx context.Context) error {
	_, err := c.call(ctx, map[string]any{"type": "ping"})
	return err
}
