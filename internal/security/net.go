package security

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// netDevice es lo que se usa de cada equipo del topic net.devices (la forma del JSON de Red).
type netDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	MAC       string `json:"mac"`
	RandomMAC bool   `json:"random_mac"`
	IP        string `json:"ip"`
	Vendor    string `json:"vendor"`
	Hostname  string `json:"hostname"`
	Net       string `json:"net"` // lan | tailscale
	Online    bool   `json:"online"`
	FirstSeen int64  `json:"first_seen"` // ms
	LastSeen  int64  `json:"last_seen"`
	Gateway   bool   `json:"gateway"`
	Self      bool   `json:"self"`
	HostID    string `json:"host_id"`
	Ports     []struct {
		Port    int    `json:"port"`
		Proto   string `json:"proto"`
		Service string `json:"service"`
	} `json:"ports"`
	PortsAt   int64                        `json:"ports_at"`
	Override  *struct{ Name, Kind string } `json:"override"`
	HA        *struct{}                    `json:"ha"`
	Tailscale *struct{}                    `json:"tailscale"`
}

func (d *netDevice) label() string {
	n := d.Name
	if n == "" {
		n = d.ID
	}
	if d.IP != "" && d.IP != n {
		n += " (" + d.IP + ")"
	}
	return n
}

func (d *netDevice) link() string { return "#/red/dispositivos/" + url.PathEscape(d.ID) }

// httpPorts son los puertos donde suele haber un panel web.
var httpPorts = []int{80, 8000, 8008, 8080, 8081, 8888}
var tlsPorts = []int{443, 8443, 9443}

// netRuns analiza el inventario de Red. ok=false: Red todavía no mandó la lista.
func netRuns(devs []netDevice, ready bool, now time.Time, newDays int) []*run {
	host := "lan"
	ports, newr, unk, scan, router := newRun("net_ports", catNet, host), newRun("net_new", catNet, host),
		newRun("net_unknown", catNet, host), newRun("net_scan", catNet, host), newRun("net_router", catNet, host)
	router.skip("Desde adentro de la LAN no se puede saber si el admin del router responde desde internet. Probalo desde afuera (con los datos del celular, a la IP pública) y revisá en el router que la administración remota y UPnP estén apagados.")
	if !ready {
		note := "Red todavía no mandó la lista de devices (o el módulo net no está)"
		return []*run{ports.skip(note), newr.skip(note), unk.skip(note), scan.skip(note), router}
	}
	var lan []*netDevice
	baseline := int64(0)
	for i := range devs {
		d := &devs[i]
		if d.Net != "lan" || d.Self {
			continue
		}
		lan = append(lan, d)
		if baseline == 0 || d.FirstSeen < baseline {
			baseline = d.FirstSeen
		}
	}
	scanned, oldest := 0, int64(0)
	// Lo que se arregla igual en todos (ponerle nombre en Red, prender https) va en un solo
	// hallazgo con la lista.
	var plainDevs, plainText, newDevs, newText, unkDevs, unkText []string
	for _, d := range lan {
		if d.PortsAt > 0 {
			scanned++
			if oldest == 0 || d.PortsAt < oldest {
				oldest = d.PortsAt
			}
		}
		// Puertos riesgosos según el último escaneo.
		var open []int
		for _, p := range d.Ports {
			if p.Proto == "" || p.Proto == "tcp" {
				open = append(open, p.Port)
			}
		}
		for _, p := range d.Ports {
			rp, ok := riskyPorts[p.Port]
			if !ok || rp.Proto != "" && rp.Proto != p.Proto {
				continue
			}
			key := nz(p.Proto, "tcp") + "/" + strconv.Itoa(p.Port)
			sev := rp.Sev
			if (p.Port == 139 || p.Port == 445) && (d.Kind == "pc" || d.Kind == "laptop" || d.Kind == "server") {
				sev = sevInfo // compartir archivos en una PC o un NAS es lo esperable
			}
			ports.add(sev, d.ID+"/"+key, fmt.Sprintf("%s abierto en %s", rp.Name, d.label()),
				fmt.Sprintf("El último escaneo encontró %s (%s) abierto en %s: %s.", rp.Name, key, d.label(), rp.Why),
				"Si no lo usás, apagalo en el device (o en su app). Si lo usás, que pida usuario y contraseña propios (no los de fábrica).",
				"nmap -Pn -sV -p "+strconv.Itoa(p.Port)+" "+d.IP, d.link())
		}
		// Panel web sin TLS.
		var plain []int
		for _, p := range open {
			if slices.Contains(httpPorts, p) {
				plain = append(plain, p)
			}
		}
		hasTLS := slices.ContainsFunc(open, func(p int) bool { return slices.Contains(tlsPorts, p) })
		if len(plain) > 0 && !hasTLS && !d.Gateway {
			ps := make([]string, len(plain))
			for i, p := range plain {
				ps[i] = strconv.Itoa(p)
			}
			plainDevs = append(plainDevs, d.ID)
			plainText = append(plainText, fmt.Sprintf("%s (puerto %s)", d.label(), strings.Join(ps, ", ")))
		}
		if d.Gateway && len(plain) > 0 && !hasTLS {
			ports.add(sevInfo, d.ID+"/http", "El admin del router es http sin TLS",
				"El router muestra su página de administración por http: la contraseña viaja sin cifrar por la LAN (y por wifi).",
				"Si el router tiene https para el admin, prendelo. Usá una contraseña propia, no la de la etiqueta.", "", d.link())
		}
		named := d.Override != nil && d.Override.Name != ""
		// Equipos nuevos: aparecieron después del primer inventario y hace pocos días.
		isNew := !named && newDays > 0 && d.FirstSeen > baseline+86400_000 && now.UnixMilli()-d.FirstSeen < int64(newDays)*86400_000
		if isNew {
			newDevs = append(newDevs, d.ID)
			newText = append(newText, fmt.Sprintf("%s (hace %s, fabricante: %s)", d.label(), ago(now, d.FirstSeen), nz(d.Vendor, "desconocido")))
		}
		// Uno nuevo sin datos ya figura como nuevo: no se repite como desconocido.
		if !isNew && !named && d.Kind == "other" && d.Vendor == "" && d.Hostname == "" && d.HA == nil && d.Tailscale == nil && !d.RandomMAC && d.HostID == "" {
			unkDevs = append(unkDevs, d.ID)
			unkText = append(unkText, d.label())
		}
	}
	if len(plainDevs) > 0 {
		ports.add(sevInfo, "http", listTitle(plainText, "Panel web sin TLS en ", "devices con panel web sin TLS"),
			"Tienen una página web en http y no en https: el usuario y la contraseña viajan sin cifrar por la LAN. "+listMax(plainText, 20)+".",
			"Si el device lo permite, prendé https; si no, entrá solo desde la LAN de confianza (o publicalo por tailscale serve desde el server).", "", devsLink(plainDevs))
	}
	if len(newDevs) > 0 {
		newr.add(sevInfo, "new", listTitle(newText, "Device nuevo en la red: ", "devices nuevos en la red"),
			"Aparecieron por primera vez en los últimos "+plural(newDays, "día", "días")+": "+listMax(newText, 20)+".",
			"Si son tuyos, ponele nombre en Red (así dejan de figurar como nuevos). Si alguno no lo reconocés, cambiá la contraseña del wifi.", "", devsLink(newDevs))
	}
	if len(unkDevs) > 0 {
		unk.add(sevInfo, "unknown", listTitle(unkText, "Device desconocido: ", "devices desconocidos"),
			"No tienen nombre, fabricante ni tipo: no se sabe qué son. "+listMax(unkText, 20)+".",
			"Fijate en el router qué son (por la MAC) y ponele nombre y tipo en Red. Si alguno no es tuyo, cambiá la contraseña del wifi.", "", devsLink(unkDevs))
	}
	newr.Note = plural(len(lan), "device en la LAN", "devices en la LAN")
	unk.Note = newr.Note
	if len(lan) > 0 && scanned == 0 {
		scan.add(sevInfo, "", "Nunca se escanearon los puertos de la LAN",
			"Ningún device de la LAN tiene port scan: no se sabe si alguno tiene Telnet, FTP, SMB o una base de datos abierta.",
			"Usá \"Port scan de la LAN\" acá arriba (nmap -F de a un device, tarda unos minutos).", "", "#/seguridad")
	} else if len(lan) > 0 {
		scan.Note = fmt.Sprintf("%d de %d devices con port scan; el más viejo es de hace %s", scanned, len(lan), ago(now, oldest))
	}
	ports.Note = fmt.Sprintf("%d devices con port scan", scanned)
	return []*run{ports, newr, unk, scan, router}
}

// ago: "3 h", "2 d".
func ago(now time.Time, ms int64) string {
	s := now.Unix() - ms/1000
	switch {
	case s < 3600:
		return fmt.Sprintf("%d min", max(s/60, 0))
	case s < 48*3600:
		return fmt.Sprintf("%d h", s/3600)
	}
	return fmt.Sprintf("%d días", s/86400)
}

// listTitle: con uno, prefijo + su nombre (sin lo que va entre paréntesis); con varios,
// "N <plural>".
func listTitle(items []string, one, many string) string {
	if len(items) == 1 {
		l := items[0]
		if k := strings.Index(l, " ("); k > 0 {
			l = l[:k]
		}
		return one + l
	}
	return fmt.Sprintf("%d %s", len(items), many)
}

// devsLink: el device si es uno, la lista de Red si son varios.
func devsLink(ids []string) string {
	if len(ids) == 1 {
		return "#/red/dispositivos/" + url.PathEscape(ids[0])
	}
	return "#/red/dispositivos"
}
