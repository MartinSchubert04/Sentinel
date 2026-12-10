package netmap

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"sort"
	"strings"
	"time"
)

type tsNode struct {
	ID             string   `json:"ID"`
	HostName       string   `json:"HostName"`
	DNSName        string   `json:"DNSName"`
	OS             string   `json:"OS"`
	TailscaleIPs   []string `json:"TailscaleIPs"`
	Online         bool     `json:"Online"`
	ExitNode       bool     `json:"ExitNode"`
	ExitNodeOption bool     `json:"ExitNodeOption"`
	RxBytes        int64    `json:"RxBytes"`
	TxBytes        int64    `json:"TxBytes"`
	Relay          string   `json:"Relay"`
	CurAddr        string   `json:"CurAddr"`
	LastSeen       string   `json:"LastSeen"`
}

func (n *tsNode) peer() TSPeer {
	p := TSPeer{
		ID: n.ID, HostName: n.HostName, DNSName: strings.TrimSuffix(n.DNSName, "."), OS: n.OS,
		IPs: append([]string{}, n.TailscaleIPs...), Online: n.Online, ExitNode: n.ExitNode,
		ExitNodeOption: n.ExitNodeOption, RxBytes: n.RxBytes, TxBytes: n.TxBytes, Relay: n.Relay,
		Direct: n.CurAddr != "",
	}
	if t, err := time.Parse(time.RFC3339Nano, n.LastSeen); err == nil && t.Year() > 1 {
		p.LastSeen = t.UnixMilli()
	}
	return p
}

// parseTSStatus lee `tailscale status --json`: el equipo propio, los demás del tailnet
// (ordenados por nombre) y el sufijo MagicDNS.
func parseTSStatus(b []byte) (self *TSPeer, peers []TSPeer, suffix string) {
	var st struct {
		MagicDNSSuffix string             `json:"MagicDNSSuffix"`
		Self           *tsNode            `json:"Self"`
		Peer           map[string]*tsNode `json:"Peer"`
	}
	if json.Unmarshal(b, &st) != nil {
		return nil, nil, ""
	}
	if st.Self != nil {
		p := st.Self.peer()
		p.Self, p.Online = true, true
		self = &p
	}
	peers = make([]TSPeer, 0, len(st.Peer))
	for _, n := range st.Peer {
		if n != nil {
			peers = append(peers, n.peer())
		}
	}
	sort.Slice(peers, func(i, j int) bool {
		a, b := strings.ToLower(peers[i].HostName), strings.ToLower(peers[j].HostName)
		if a != b {
			return a < b
		}
		return peers[i].ID < peers[j].ID
	})
	return self, peers, strings.TrimSuffix(st.MagicDNSSuffix, ".")
}

// readTSStatus corre `tailscale status --json`.
func readTSStatus(ctx context.Context) ([]byte, error) {
	bin, err := exec.LookPath("tailscale")
	if err != nil {
		return nil, errors.New("tailscale no está instalado")
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return exec.CommandContext(c, bin, "status", "--json").Output()
}
