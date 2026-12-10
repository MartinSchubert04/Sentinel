package netmap

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
)

// normMAC lleva una MAC a aa:bb:cc:dd:ee:ff. Acepta ":", "-", "." o sin separadores, en
// mayúsculas o minúsculas. Devuelve "" si no es una MAC de 6 bytes.
func normMAC(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == ':' || r == '-' || r == '.':
		case (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F'):
			b.WriteRune(unicode.ToLower(r))
		default:
			return ""
		}
	}
	h := b.String()
	if len(h) != 12 {
		// "a:b:c:d:e:f" (octetos sin cero adelante)
		parts := strings.FieldsFunc(s, func(r rune) bool { return r == ':' || r == '-' })
		if len(parts) != 6 {
			return ""
		}
		h = ""
		for _, p := range parts {
			if len(p) == 0 || len(p) > 2 {
				return ""
			}
			if len(p) == 1 {
				p = "0" + p
			}
			h += strings.ToLower(p)
		}
	}
	if _, err := hex.DecodeString(h); err != nil {
		return ""
	}
	if h == "000000000000" {
		return ""
	}
	out := make([]string, 6)
	for i := range out {
		out[i] = h[i*2 : i*2+2]
	}
	return strings.Join(out, ":")
}

// randomMAC: el bit de administración local (0x02 del primer octeto) prendido. Los celulares
// lo usan para las MACs privadas por red; esas no tienen fabricante.
func randomMAC(mac string) bool {
	mac = normMAC(mac)
	if mac == "" {
		return false
	}
	b, _ := hex.DecodeString(mac[:2])
	return b[0]&0x02 != 0
}

// macKey son los primeros 24 bits (el OUI) de una MAC. 0 si no es válida.
func macKey(mac string) uint32 {
	mac = normMAC(mac)
	if mac == "" {
		return 0
	}
	b, _ := hex.DecodeString(strings.ReplaceAll(mac[:8], ":", ""))
	return uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])
}

// ouiDB es la tabla de fabricantes por prefijo de MAC.
type ouiDB struct {
	mu     sync.RWMutex
	m      map[uint32]string
	source string // ieee | nmap | ""
	state  string // ready | downloading | missing | error
	err    string
}

func newOUIDB() *ouiDB { return &ouiDB{state: "missing"} }

// lookup devuelve el fabricante (ya acortado para mostrar) o "".
func (d *ouiDB) lookup(mac string) string {
	if mac == "" || randomMAC(mac) {
		return ""
	}
	k := macKey(mac)
	if k == 0 {
		return ""
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.m[k]
}

// set reemplaza la tabla. Los nombres se guardan ya acortados.
func (d *ouiDB) set(m map[uint32]string, source string) {
	short := make(map[uint32]string, len(m))
	for k, v := range m {
		short[k] = shortVendor(v)
	}
	d.mu.Lock()
	d.m, d.source, d.state, d.err = short, source, "ready", ""
	d.mu.Unlock()
}

func (d *ouiDB) setDownloading() {
	d.mu.Lock()
	if d.state != "ready" {
		d.state = "downloading"
	}
	d.mu.Unlock()
}

// setError anota un fallo. Si ya había una tabla, se sigue usando.
func (d *ouiDB) setError(err error) {
	d.mu.Lock()
	d.err = err.Error()
	if d.state != "ready" {
		d.state = "error"
	}
	d.mu.Unlock()
}

func (d *ouiDB) setMissing() {
	d.mu.Lock()
	if d.state != "ready" {
		d.state = "missing"
	}
	d.mu.Unlock()
}

func (d *ouiDB) info() OUIInfo {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return OUIInfo{State: d.state, Source: d.source, Entries: len(d.m), Error: d.err}
}

// parseOUICSV lee oui.csv de la IEEE (Registry,Assignment,Organization Name,Organization
// Address). Solo los MA-L (prefijos de 24 bits).
func parseOUICSV(r io.Reader) (map[uint32]string, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	out := map[uint32]string{}
	first := true
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, err
		}
		if first {
			first = false
			if len(rec) > 0 && strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(rec[0], "\ufeff")), "Registry") {
				continue
			}
		}
		if len(rec) < 3 || strings.TrimSpace(rec[0]) != "MA-L" {
			continue
		}
		k, ok := hexKey(rec[1])
		name := strings.TrimSpace(rec[2])
		if !ok || name == "" {
			continue
		}
		out[k] = name
	}
	return out, nil
}

// parseNmapPrefixes lee nmap-mac-prefixes ("B827EB Raspberry Pi Foundation").
func parseNmapPrefixes(r io.Reader) map[uint32]string {
	out := map[uint32]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		pfx, name, ok := strings.Cut(line, " ")
		name = strings.TrimSpace(name)
		if !ok || len(pfx) != 6 || name == "" {
			continue
		}
		if k, ok := hexKey(pfx); ok {
			out[k] = name
		}
	}
	return out
}

func hexKey(s string) (uint32, bool) {
	s = strings.TrimSpace(s)
	if len(s) != 6 {
		return 0, false
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return 0, false
	}
	return uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2]), true
}

// sufijos societarios y palabras de relleno que no aportan al mostrar el fabricante.
var vendorNoise = []string{
	"co.,ltd.", "co.,ltd", "co., ltd.", "co., ltd", "co ltd", "co.ltd", "company limited", "limited", "ltd.", "ltd",
	"incorporated", "inc.", "inc", "corporation", "corp.", "corp", "gmbh", "s.a.", "s.p.a.", "b.v.", "a/s", "ag",
	"llc", "l.l.c.", "pte.", "pte", "plc", "co.", "technologies", "technology", "electronics co", "international",
	"(shenzhen)", "(hk)", "shenzhen", "intelligent", ",", ".",
}

// vendorFix: nombres que conviene escribir como los escribe la marca.
var vendorFix = map[string]string{
	"tp-link": "TP-Link", "tp link": "TP-Link", "asustek computer": "ASUS", "asustek": "ASUS", "hp": "HP",
	"hewlett packard": "HP", "lg": "LG", "lg electronics": "LG Electronics", "zte": "ZTE", "avm": "AVM",
	"micro-star": "MSI", "micro-star intl": "MSI", "hon hai precision ind": "Foxconn", "hon hai precision": "Foxconn",
	"ieee registration authority": "", "private": "",
}

// shortVendor acorta el nombre de la organización para mostrarlo: saca "Co.,Ltd", "Inc.",
// "Technologies"... y pasa a Title case los nombres escritos todo en mayúsculas.
func shortVendor(org string) string {
	s := strings.Join(strings.Fields(org), " ")
	if s == "" {
		return ""
	}
	for changed := true; changed; {
		changed = false
		low := asciiLower(s)
		for _, n := range vendorNoise {
			if !strings.HasSuffix(low, n) || len(low) == len(n) {
				continue
			}
			prev := low[len(low)-len(n)-1]
			if n != "," && n != "." && prev != ' ' && prev != ',' {
				continue
			}
			s = strings.TrimRight(s[:len(s)-len(n)], " ,.")
			changed = true
			break
		}
	}
	if fix, ok := vendorFix[asciiLower(s)]; ok {
		return fix
	}
	if s == strings.ToUpper(s) && len(s) > 4 {
		words := strings.Fields(strings.ToLower(s))
		for i, w := range words {
			rs := []rune(w)
			rs[0] = unicode.ToUpper(rs[0])
			for j := 1; j < len(rs); j++ {
				if rs[j-1] == '-' {
					rs[j] = unicode.ToUpper(rs[j])
				}
			}
			words[i] = string(rs)
		}
		s = strings.Join(words, " ")
	}
	return s
}

// asciiLower pasa a minúsculas solo las letras ASCII (no cambia el largo en bytes).
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

const maxOUIBytes = 16 << 20

// downloadOUI baja la lista de la IEEE a dest (pasando por dest.tmp) y verifica que tenga
// sentido antes de reemplazar la anterior.
func downloadOUI(ctx context.Context, url, dest string) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Sentinel)")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("la lista de fabricantes respondió %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxOUIBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxOUIBytes {
		return errors.New("la lista de fabricantes pesa más de 16 MB")
	}
	m, err := parseOUICSV(strings.NewReader(string(data)))
	if err != nil && len(m) == 0 {
		return fmt.Errorf("la lista de fabricantes no se pudo leer: %w", err)
	}
	if len(m) < 1000 {
		return fmt.Errorf("la lista de fabricantes tiene solo %d prefijos: no parece la de la IEEE", len(m))
	}
	tmp := dest + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, dest)
}

// loadOUIFile lee un oui.csv ya bajado.
func loadOUIFile(path string) (map[uint32]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseOUICSV(f)
}
