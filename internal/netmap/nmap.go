package netmap

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

// nmapHost es un equipo en la salida XML de nmap.
type nmapHost struct {
	IP, MAC, Vendor, Hostname string
	Up                        bool
	Ports                     []Port
}

type nmapRun struct {
	Hosts []struct {
		Status struct {
			State string `xml:"state,attr"`
		} `xml:"status"`
		Addresses []struct {
			Addr     string `xml:"addr,attr"`
			AddrType string `xml:"addrtype,attr"`
			Vendor   string `xml:"vendor,attr"`
		} `xml:"address"`
		Hostnames struct {
			Names []struct {
				Name string `xml:"name,attr"`
				Type string `xml:"type,attr"`
			} `xml:"hostname"`
		} `xml:"hostnames"`
		Ports struct {
			Ports []struct {
				Protocol string `xml:"protocol,attr"`
				PortID   int    `xml:"portid,attr"`
				State    struct {
					State string `xml:"state,attr"`
				} `xml:"state"`
				Service struct {
					Name string `xml:"name,attr"`
				} `xml:"service"`
			} `xml:"port"`
		} `xml:"ports"`
	} `xml:"host"`
}

// parseNmapXML lee la salida de `nmap -oX -`. De los puertos, solo los abiertos.
func parseNmapXML(b []byte) ([]nmapHost, error) {
	var run nmapRun
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = false
	if err := dec.Decode(&run); err != nil {
		return nil, fmt.Errorf("no se entendió la salida de nmap: %w", err)
	}
	out := make([]nmapHost, 0, len(run.Hosts))
	for _, h := range run.Hosts {
		nh := nmapHost{Up: h.Status.State == "up", Ports: []Port{}}
		for _, a := range h.Addresses {
			switch a.AddrType {
			case "ipv4", "ipv6":
				if nh.IP == "" {
					nh.IP = canonIP(a.Addr)
				}
			case "mac":
				nh.MAC = normMAC(a.Addr)
				nh.Vendor = a.Vendor
			}
		}
		for _, n := range h.Hostnames.Names {
			if n.Name != "" && (nh.Hostname == "" || n.Type == "PTR") {
				nh.Hostname = strings.TrimSuffix(n.Name, ".")
			}
		}
		for _, p := range h.Ports.Ports {
			if p.State.State != "open" {
				continue
			}
			nh.Ports = append(nh.Ports, Port{Port: p.PortID, Proto: p.Protocol, Service: p.Service.Name})
		}
		sort.Slice(nh.Ports, func(i, j int) bool { return nh.Ports[i].Port < nh.Ports[j].Port })
		if nh.IP == "" {
			continue
		}
		out = append(out, nh)
	}
	return out, nil
}

// pingScanArgs: descubrimiento sin puertos (ARP en la LAN). Sin -n: el nombre inverso sirve.
func pingScanArgs(subnet string) []string {
	return []string{"-sn", "-T4", "--max-retries", "1", "-oX", "-", subnet}
}

// portScanArgs: los 100 puertos más comunes de un equipo, solo los abiertos.
func portScanArgs(ip string) []string {
	return []string{"-Pn", "-T4", "-F", "--open", "-oX", "-", ip}
}

// nmapPath es dónde está nmap ("" si no está instalado).
func nmapPath() string {
	p, err := exec.LookPath("nmap")
	if err != nil {
		return ""
	}
	return p
}

// runNmap corre nmap y devuelve su salida XML.
func runNmap(ctx context.Context, args []string) ([]byte, error) {
	p := nmapPath()
	if p == "" {
		return nil, fmt.Errorf("nmap no está instalado")
	}
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, p, args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("nmap tardó demasiado: %w", ctx.Err())
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("nmap falló: %s", firstLine(msg))
		}
		return nil, fmt.Errorf("nmap falló: %w", err)
	}
	return out, nil
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return strings.TrimSpace(s)
}
