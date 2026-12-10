package netmap

import (
	"bytes"
	"net"
	"os"
	"strconv"
	"strings"
)

// ctTuple es un sentido de una conexión de conntrack.
type ctTuple struct {
	Src, Dst       string
	Sport, Dport   int
	Packets, Bytes int64
	HasAcct        bool // la línea trae packets= y bytes= (nf_conntrack_acct=1)
}

// ctEntry es una línea de /proc/net/nf_conntrack: Orig es como la abrió quien la abrió y
// Reply es como vuelve la respuesta (si difieren, hubo NAT).
type ctEntry struct {
	Family, Proto, State string
	Orig, Reply          ctTuple
	Assured, Unreplied   bool
}

// key identifica una conexión mientras vive (proto + tupla original).
func (e ctEntry) key() string {
	return e.Proto + "|" + e.Orig.Src + "|" + strconv.Itoa(e.Orig.Sport) + "|" + e.Orig.Dst + "|" + strconv.Itoa(e.Orig.Dport)
}

// parseConntrack lee el formato de /proc/net/nf_conntrack:
//
//	ipv4 2 tcp 6 431999 ESTABLISHED src=... dst=... sport=... dport=... [packets=.. bytes=..] src=... ... [ASSURED] mark=0 use=1
//
// Las líneas que no se entienden se saltean.
func parseConntrack(data []byte) []ctEntry {
	var out []ctEntry
	for len(data) > 0 {
		var line []byte
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i], data[i+1:]
		} else {
			line, data = data, nil
		}
		if e, ok := parseCTLine(string(line)); ok {
			out = append(out, e)
		}
	}
	return out
}

func parseCTLine(line string) (ctEntry, bool) {
	f := strings.Fields(line)
	// familia, número de familia, proto, número de proto, ttl: después vienen los pares.
	if len(f) < 6 {
		return ctEntry{}, false
	}
	e := ctEntry{Family: f[0], Proto: f[2]}
	if e.Family != "ipv4" && e.Family != "ipv6" {
		return ctEntry{}, false
	}
	rest := f[5:]
	if len(rest) > 0 && !strings.Contains(rest[0], "=") && !strings.HasPrefix(rest[0], "[") {
		e.State = rest[0]
		rest = rest[1:]
	}
	cur := &e.Orig
	seenSrc := 0
	for _, tok := range rest {
		switch tok {
		case "[ASSURED]":
			e.Assured = true
			continue
		case "[UNREPLIED]":
			e.Unreplied = true
			continue
		}
		k, v, ok := strings.Cut(tok, "=")
		if !ok {
			continue
		}
		switch k {
		case "src":
			seenSrc++
			if seenSrc == 2 {
				cur = &e.Reply
			} else if seenSrc > 2 {
				return ctEntry{}, false
			}
			cur.Src = canonIP(v)
		case "dst":
			cur.Dst = canonIP(v)
		case "sport":
			cur.Sport, _ = strconv.Atoi(v)
		case "dport":
			cur.Dport, _ = strconv.Atoi(v)
		case "packets":
			cur.Packets, _ = strconv.ParseInt(v, 10, 64)
			cur.HasAcct = true
		case "bytes":
			cur.Bytes, _ = strconv.ParseInt(v, 10, 64)
			cur.HasAcct = true
		}
	}
	if seenSrc != 2 || e.Orig.Src == "" || e.Orig.Dst == "" || e.Reply.Src == "" || e.Reply.Dst == "" {
		return ctEntry{}, false
	}
	return e, true
}

// canonIP escribe la IP en su forma canónica (las IPv6 de conntrack vienen completas).
func canonIP(s string) string {
	if ip := net.ParseIP(s); ip != nil {
		return ip.String()
	}
	return ""
}

// readConntrack lee la tabla de conexiones del kernel.
func readConntrack() ([]byte, error) {
	b, err := os.ReadFile("/proc/net/nf_conntrack")
	if err != nil {
		if b2, err2 := os.ReadFile("/proc/net/ip_conntrack"); err2 == nil {
			return b2, nil
		}
		return nil, err
	}
	return b, nil
}

// conntrackAcct dice si el kernel cuenta bytes y paquetes por conexión.
func conntrackAcct() bool {
	b, err := os.ReadFile("/proc/sys/net/netfilter/nf_conntrack_acct")
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

// conntrackMax es el tamaño máximo de la tabla (0 si no se sabe).
func conntrackMax() int {
	b, err := os.ReadFile("/proc/sys/net/netfilter/nf_conntrack_max")
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}
