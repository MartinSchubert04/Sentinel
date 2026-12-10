package netmap

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// neighEntry es un vecino de la tabla ARP/NDP del server.
type neighEntry struct {
	IP, MAC, Dev, State string
}

// neighActive: el kernel habló con ese equipo hace poco (o es una entrada fija).
func neighActive(state string) bool {
	switch state {
	case "REACHABLE", "DELAY", "PROBE", "PERMANENT":
		return true
	}
	return false
}

// keepNeigh descarta lo que no sirve para el inventario.
func keepNeigh(e *neighEntry) bool {
	if e.MAC == "" || e.State == "FAILED" || e.State == "INCOMPLETE" {
		return false
	}
	ip := net.ParseIP(e.IP)
	if ip == nil || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLoopback() || ip.IsUnspecified() {
		return false
	}
	e.IP = ip.String()
	return true
}

// parseIPNeighJSON lee `ip -j neigh show`.
func parseIPNeighJSON(b []byte) ([]neighEntry, error) {
	var raw []struct {
		Dst    string   `json:"dst"`
		Dev    string   `json:"dev"`
		LLAddr string   `json:"lladdr"`
		State  []string `json:"state"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	out := make([]neighEntry, 0, len(raw))
	for _, r := range raw {
		e := neighEntry{IP: r.Dst, MAC: normMAC(r.LLAddr), Dev: r.Dev}
		if len(r.State) > 0 {
			e.State = strings.ToUpper(r.State[0])
		}
		if keepNeigh(&e) {
			out = append(out, e)
		}
	}
	return out, nil
}

// parseProcARP lee /proc/net/arp (solo IPv4 y sin el estado: las completas quedan STALE).
func parseProcARP(b []byte) []neighEntry {
	var out []neighEntry
	sc := bufio.NewScanner(bytes.NewReader(b))
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		f := strings.Fields(sc.Text())
		if len(f) < 6 {
			continue
		}
		flags, err := strconv.ParseUint(strings.TrimPrefix(f[2], "0x"), 16, 32)
		if err != nil || flags&0x2 == 0 {
			continue
		}
		e := neighEntry{IP: f[0], MAC: normMAC(f[3]), Dev: f[5], State: "STALE"}
		if flags&0x4 != 0 {
			e.State = "PERMANENT"
		}
		if keepNeigh(&e) {
			out = append(out, e)
		}
	}
	return out
}

// readNeigh lee la tabla de vecinos: `ip -j neigh show` y, si no está, /proc/net/arp.
func readNeigh(ctx context.Context) ([]neighEntry, error) {
	if path, err := exec.LookPath("ip"); err == nil {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		out, err := exec.CommandContext(c, path, "-j", "neigh", "show").Output()
		cancel()
		if err == nil {
			if list, err := parseIPNeighJSON(out); err == nil {
				return list, nil
			}
		}
	}
	b, err := os.ReadFile("/proc/net/arp")
	if err != nil {
		return nil, fmt.Errorf("no se pudo leer la tabla de vecinos: %w", err)
	}
	return parseProcARP(b), nil
}

// parseRoute lee /proc/net/route y devuelve la interfaz y el gateway de la ruta por defecto
// (la de menor métrica).
func parseRoute(b []byte) (iface, gateway string) {
	best := -1
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err != nil || flags&0x1 == 0 { // RTF_UP
			continue
		}
		metric, _ := strconv.Atoi(f[6])
		if best >= 0 && metric >= best {
			continue
		}
		gw, err := hex.DecodeString(f[2])
		if err != nil || len(gw) != 4 {
			continue
		}
		best = metric
		iface = f[0]
		gateway = net.IPv4(gw[3], gw[2], gw[1], gw[0]).String()
		if binary.BigEndian.Uint32(gw) == 0 {
			gateway = ""
		}
	}
	return iface, gateway
}

// mainIface encuentra la interfaz principal del server: la de la ruta por defecto o, si no
// se puede leer (fuera de Linux), la primera con una IPv4 privada que no sea de Docker,
// un bridge, un veth ni Tailscale.
func mainIface() (iface, gateway string, ipnet *net.IPNet, mac string) {
	if b, err := os.ReadFile("/proc/net/route"); err == nil {
		iface, gateway = parseRoute(b)
	}
	if iface != "" {
		if it, err := net.InterfaceByName(iface); err == nil {
			if n := ifaceIPv4(it); n != nil {
				return iface, gateway, n, normMAC(it.HardwareAddr.String())
			}
		}
	}
	list, err := net.Interfaces()
	if err != nil {
		return "", gateway, nil, ""
	}
	for i := range list {
		it := &list[i]
		name := strings.ToLower(it.Name)
		if it.Flags&net.FlagUp == 0 || it.Flags&net.FlagLoopback != 0 || strings.HasPrefix(name, "docker") ||
			strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "tailscale") ||
			strings.HasPrefix(name, "virbr") || strings.HasPrefix(name, "vethernet") {
			continue
		}
		if n := ifaceIPv4(it); n != nil && n.IP.IsPrivate() {
			return it.Name, gateway, n, normMAC(it.HardwareAddr.String())
		}
	}
	return "", gateway, nil, ""
}

func ifaceIPv4(it *net.Interface) *net.IPNet {
	addrs, err := it.Addrs()
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
			return &net.IPNet{IP: n.IP.To4(), Mask: n.Mask}
		}
	}
	return nil
}

// subnetSize es cuántas direcciones tiene un rango CIDR.
func subnetSize(cidr string) (int, error) {
	_, n, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil {
		return 0, errors.New("la subred tiene que estar en formato CIDR, por ejemplo 192.0.2.0/24")
	}
	ones, bits := n.Mask.Size()
	size := new(big.Int).Lsh(big.NewInt(1), uint(bits-ones))
	if !size.IsInt64() || size.Int64() > 1<<30 {
		return 1 << 30, nil
	}
	return int(size.Int64()), nil
}
