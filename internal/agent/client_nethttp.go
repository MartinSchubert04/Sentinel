//go:build agentnethttp

package agent

import (
	"bytes"
	"io"
	"net/http"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Cliente con net/http, solo para comparar consumo con el mínimo (client.go):
//
//	go build -tags agentnethttp ./cmd/sentinel
type client struct {
	target
	hc   *http.Client
	body []byte
}

func newClient(rawURL, token, caFile string) (*client, error) {
	t, err := parseTarget(rawURL, token, caFile)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{TLSClientConfig: t.tls, MaxIdleConns: 1, IdleConnTimeout: 5 * time.Minute, DisableCompression: true}
	return &client{target: t, hc: &http.Client{Transport: tr, Timeout: 30 * time.Second}}, nil
}

func (c *client) close() { c.hc.CloseIdleConnections() }

func (c *client) push(p *core.AgentPayload) (core.AgentResponse, error) {
	var err error
	if c.body, err = appendPayload(c.body[:0], p); err != nil {
		return core.AgentResponse{}, err
	}
	req, err := http.NewRequest("POST", c.url, bytes.NewReader(c.body))
	if err != nil {
		return core.AgentResponse{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "sentinel-agent/"+core.Version)
	resp, err := c.hc.Do(req)
	if err != nil {
		return core.AgentResponse{}, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return core.AgentResponse{}, err
	}
	return checkResponse(resp.StatusCode, b)
}
