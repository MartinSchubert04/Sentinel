//go:build !agentnethttp

package agent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// client es un cliente HTTP/1.1 mínimo sobre net (y crypto/tls para https) que hace una sola
// cosa: POST del push con keep-alive. No usa net/http: importarlo suma inicialización y
// memoria que en el hub se notan (ver docs/agent-performance.md). Con -tags agentnethttp se
// compila la versión con net/http (client_nethttp.go), para comparar.
type client struct {
	target
	conn net.Conn
	br   *bufio.Reader
	hdr  []byte
	body []byte
	resp []byte
}

func newClient(rawURL, token, caFile string) (*client, error) {
	t, err := parseTarget(rawURL, token, caFile)
	if err != nil {
		return nil, err
	}
	return &client{target: t}, nil
}

func (c *client) close() {
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
}

// push manda el payload y devuelve la respuesta del server. Si la conexión reutilizada se
// había cerrado del otro lado, reintenta una vez con una nueva.
func (c *client) push(p *core.AgentPayload) (core.AgentResponse, error) {
	var err error
	c.body, err = appendPayload(c.body[:0], p)
	if err != nil {
		return core.AgentResponse{}, err
	}
	// Si un push con detalle agrandó mucho el buffer, se suelta para que el GC lo devuelva.
	defer func() {
		if cap(c.body) > 64<<10 {
			c.body = nil
		}
	}()
	for attempt := 0; ; attempt++ {
		reused := c.conn != nil
		if !reused {
			if err := c.dial(); err != nil {
				return core.AgentResponse{}, err
			}
		}
		code, body, err := c.roundTrip(c.body)
		if err != nil {
			c.close()
			if reused && attempt == 0 {
				continue
			}
			return core.AgentResponse{}, err
		}
		return checkResponse(code, body)
	}
}

func (c *client) dial() error {
	d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 60 * time.Second}
	conn, err := d.Dial("tcp", c.hostport)
	if err != nil {
		return err
	}
	if c.tls != nil {
		tc := tls.Client(conn, c.tls)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := tc.HandshakeContext(ctx)
		cancel()
		if err != nil {
			conn.Close()
			return err
		}
		conn = tc
	}
	c.conn = conn
	if c.br == nil {
		c.br = bufio.NewReaderSize(conn, 4096)
	} else {
		c.br.Reset(conn)
	}
	return nil
}

func (c *client) roundTrip(body []byte) (int, []byte, error) {
	c.conn.SetDeadline(time.Now().Add(30 * time.Second))
	h := c.hdr[:0]
	h = append(h, "POST "...)
	h = append(h, c.path...)
	h = append(h, " HTTP/1.1\r\nHost: "...)
	h = append(h, c.host...)
	h = append(h, "\r\nUser-Agent: sentinel-agent/"...)
	h = append(h, core.Version...)
	h = append(h, "\r\nAuthorization: Bearer "...)
	h = append(h, c.token...)
	h = append(h, "\r\nContent-Type: application/json\r\nContent-Length: "...)
	h = strconv.AppendInt(h, int64(len(body)), 10)
	h = append(h, "\r\n\r\n"...)
	c.hdr = h
	bufs := net.Buffers{h, body} // writev en TCP: un solo paquete si entra
	if _, err := bufs.WriteTo(c.conn); err != nil {
		return 0, nil, err
	}
	return c.readResponse()
}

// readResponse lee el estado, los encabezados que importan y el cuerpo (Content-Length o
// chunked). Cuerpo de hasta 1 MB.
func (c *client) readResponse() (int, []byte, error) {
	line, err := c.br.ReadSlice('\n')
	if err != nil {
		return 0, nil, err
	}
	if len(line) < 12 || !bytes.HasPrefix(line, []byte("HTTP/1.")) {
		return 0, nil, errors.New("respuesta HTTP inválida")
	}
	code, _ := strconv.Atoi(string(line[9:12]))
	length, chunked, closeConn := -1, false, false
	for {
		line, err := c.br.ReadSlice('\n')
		if err != nil {
			return 0, nil, err
		}
		line = bytes.TrimRight(line, "\r\n")
		if len(line) == 0 {
			break
		}
		k, v, ok := bytes.Cut(line, []byte(":"))
		if !ok {
			continue
		}
		v = bytes.TrimSpace(v)
		switch {
		case bytes.EqualFold(k, []byte("Content-Length")):
			length, _ = strconv.Atoi(string(v))
		case bytes.EqualFold(k, []byte("Transfer-Encoding")):
			chunked = bytes.EqualFold(v, []byte("chunked"))
		case bytes.EqualFold(k, []byte("Connection")):
			closeConn = bytes.EqualFold(v, []byte("close"))
		}
	}
	c.resp = c.resp[:0]
	switch {
	case chunked:
		for {
			line, err := c.br.ReadSlice('\n')
			if err != nil {
				return 0, nil, err
			}
			line = bytes.TrimSpace(line)
			if i := bytes.IndexByte(line, ';'); i >= 0 {
				line = line[:i]
			}
			n, err := strconv.ParseInt(string(line), 16, 32)
			if err != nil || n < 0 || len(c.resp)+int(n) > 1<<20 {
				return 0, nil, errors.New("chunked inválido")
			}
			if n == 0 {
				// trailers hasta la línea vacía
				for {
					l, err := c.br.ReadSlice('\n')
					if err != nil {
						return 0, nil, err
					}
					if len(bytes.TrimSpace(l)) == 0 {
						break
					}
				}
				break
			}
			if c.resp, err = readN(c.br, c.resp, int(n)); err != nil {
				return 0, nil, err
			}
			if _, err := c.br.Discard(2); err != nil { // \r\n
				return 0, nil, err
			}
		}
	case length >= 0:
		if length > 1<<20 {
			return 0, nil, fmt.Errorf("respuesta de %d bytes", length)
		}
		if c.resp, err = readN(c.br, c.resp, length); err != nil {
			return 0, nil, err
		}
	default: // sin largo: hasta que cierre
		b, err := io.ReadAll(io.LimitReader(c.br, 1<<20))
		if err != nil {
			return 0, nil, err
		}
		c.resp, closeConn = append(c.resp, b...), true
	}
	if closeConn {
		c.close()
	}
	return code, c.resp, nil
}

func readN(r io.Reader, dst []byte, n int) ([]byte, error) {
	l := len(dst)
	if cap(dst)-l < n {
		nd := make([]byte, l, l+n)
		copy(nd, dst)
		dst = nd
	}
	dst = dst[:l+n]
	_, err := io.ReadFull(r, dst[l:])
	return dst, err
}
