package netmap

import (
	"fmt"
	"regexp"
	"strings"
)

// kindInput es todo lo que se sabe de un equipo para adivinar qué es.
type kindInput struct {
	Vendor           string
	Names            []string // nombres de las fuentes (HA, AdGuard, DNS, Tailscale...)
	Ports            []Port
	TSOS             string // OS según Tailscale
	Gateway, Self    bool
	HostOS, HostArch string // si es un equipo de Sentinel
	RandomMAC        bool
	HAAttrs          map[string]any
}

// kindLabels son los nombres de los tipos en castellano.
var kindLabels = map[string]string{
	KindRouter: "Router", KindServer: "Server", KindRaspberry: "Raspberry Pi", KindPC: "PC",
	KindLaptop: "Notebook", KindPhone: "Celular o tablet", KindTV: "Tele o media", KindConsole: "Consola",
	KindIoT: "IoT / enchufe", KindCamera: "Cámara", KindPrinter: "Impresora", KindOther: "Otro",
}

func kindLabel(kind string) string {
	if l, ok := kindLabels[kind]; ok {
		return l
	}
	return kindLabels[KindOther]
}

func validKind(k string) bool {
	_, ok := kindLabels[k]
	return ok
}

// vendorRule: si el fabricante contiene alguno de los textos, suma al tipo.
type vendorRule struct {
	match  []string
	kind   string
	weight float64
}

// Fuerte (45): el fabricante casi solo hace eso. Débil (15): pista, se gana con cualquier otra.
var vendorRules = []vendorRule{
	{[]string{"raspberry"}, KindRaspberry, 50},
	{[]string{"espressif", "tuya", "shelly", "allterco", "itead", "sonoff", "signify", "philips lighting", "lifx", "meross", "broadlink", "wiz connected"}, KindIoT, 45},
	{[]string{"xiaomi", "amazon", "google"}, KindIoT, 12},
	{[]string{"hikvision", "dahua", "reolink", "amcrest", "wyze", "ezviz", "axis comm", "foscam", "imou"}, KindCamera, 45},
	{[]string{"sony interactive", "nintendo"}, KindConsole, 45},
	{[]string{"brother", "canon", "seiko epson", "epson", "lexmark", "xerox", "kyocera", "ricoh"}, KindPrinter, 45},
	{[]string{"roku", "tcl", "hisense", "vizio", "vestel", "skyworth"}, KindTV, 40},
	{[]string{"lg electronics", "samsung"}, KindTV, 14},
	{[]string{"samsung"}, KindPhone, 13},
	{[]string{"intel corporate", "realtek", "micro-star", "msi", "asustek", "asus", "gigabyte", "giga-byte", "asrock", "dell", "lenovo"}, KindPC, 20},
	{[]string{"azurewave", "liteon", "lite-on", "hon hai", "foxconn", "intel wireless", "chicony", "quanta"}, KindLaptop, 15},
	{[]string{"apple"}, KindPhone, 15},
	{[]string{"synology", "qnap", "supermicro"}, KindServer, 45},
	{[]string{"tp-link", "tplink", "ubiquiti", "mikrotik", "routerboard", "netgear", "cisco", "linksys"}, KindRouter, 15},
	// Los que fabrican lo que instala el proveedor de internet: módems y routers, pero también
	// decodificadores. Solos dicen poco: cualquier otra pista (el nombre) gana.
	{[]string{"huawei", "zte", "sagemcom", "arris", "commscope", "technicolor", "askey", "mitrastar", "kaonmedia", "kaon media"}, KindRouter, 8},
	{[]string{"arris", "commscope", "technicolor", "sagemcom", "kaonmedia", "kaon media"}, KindTV, 6},
}

// nameRule: palabras en el nombre. prefix: alcanza con que la palabra empiece ahí
// ("macbookpro"); si no, tiene que estar sola (que "pc" no aparezca en "epcos").
type nameRule struct {
	kind   string
	prefix []string
	whole  []string
}

var nameRules = []nameRule{
	{KindPhone, []string{"iphone", "ipad", "android", "galaxy", "redmi", "celular", "phone", "tablet", "oneplus", "poco"}, []string{"pixel", "moto", "tab"}},
	// Teles y lo que se enchufa a la tele: decodificadores del cable o la fibra, set-top boxes y
	// streamers. "deco" solo es también el mesh Deco de TP-Link: ver classify.
	{KindTV, []string{"chromecast", "roku", "firetv", "fire-tv", "firestick", "bravia", "webos", "tizen", "google-tv", "googletv", "androidtv", "android-tv",
		"smarttv", "smart-tv", "lgwebos", "decodificador", "settopbox", "set-top", "settop", "appletv", "apple-tv", "mibox", "iptv", "mediabox", "nvidia-shield"},
		[]string{"tv", "tele", "lgtv", "stb", "deco"}},
	{KindConsole, []string{"playstation", "xbox", "nintendo"}, []string{"ps3", "ps4", "ps5", "switch"}},
	{KindLaptop, []string{"laptop", "notebook", "macbook", "thinkpad", "ideapad", "zenbook", "vivobook"}, []string{"nb"}},
	{KindPC, []string{"desktop", "workstation"}, []string{"pc"}},
	{KindPrinter, []string{"printer", "impresora", "epson", "brother", "laserjet", "deskjet", "officejet"}, nil},
	{KindCamera, []string{"camera", "camara", "cámara", "ipcam", "reolink", "hikvision", "doorbell", "timbre"}, []string{"cam", "ipc"}},
	{KindIoT, []string{"esp", "tasmota", "shelly", "sonoff", "tuya", "plug", "enchufe", "bulb", "lampara", "lámpara", "wled", "tapo", "kasa", "echo", "alexa", "homepod", "zigbee", "smartthings", "aspiradora", "roborock"}, []string{"nest", "hue", "led"}},
	{KindRaspberry, []string{"raspberry", "raspberrypi"}, []string{"rpi", "pi", "pi3", "pi4", "pi5"}},
	{KindServer, []string{"server", "proxmox", "truenas", "unraid", "homeserver"}, []string{"nas", "srv"}},
	// Sin marcas de proveedores de internet: "movistar" o "personal" en el nombre no dicen qué
	// equipo es (puede ser el módem, el deco o el celular).
	{KindRouter, []string{"router", "gateway", "archer", "mesh", "openwrt", "fritz", "repetidor", "repeater", "extender", "modem", "módem"}, []string{"ap"}},
}

var nameREs = func() map[string]*regexp.Regexp {
	out := map[string]*regexp.Regexp{}
	for _, r := range nameRules {
		var alts []string
		for _, w := range r.prefix {
			alts = append(alts, regexp.QuoteMeta(w))
		}
		var parts []string
		if len(alts) > 0 {
			parts = append(parts, `(?:^|[^\pL])(`+strings.Join(alts, "|")+`)`)
		}
		alts = alts[:0]
		for _, w := range r.whole {
			alts = append(alts, regexp.QuoteMeta(w))
		}
		if len(alts) > 0 {
			parts = append(parts, `(?:^|[^\pL])(`+strings.Join(alts, "|")+`)(?:[^\pL]|$)`)
		}
		out[r.kind] = regexp.MustCompile(strings.Join(parts, "|"))
	}
	return out
}()

// hp seguido de 6 hex: el nombre por defecto de las impresoras HP.
var reHPPrinter = regexp.MustCompile(`(?:^|[^a-z])hp[0-9a-f]{6}(?:[^a-z0-9]|$)`)

type scoreBoard struct {
	score map[string]float64
	why   map[string]string
	best  map[string]float64 // peso de la mejor razón de cada tipo
}

func (s *scoreBoard) add(kind string, w float64, why string) {
	s.score[kind] += w
	if w > s.best[kind] {
		s.best[kind], s.why[kind] = w, why
	}
}

// classify adivina el tipo de un equipo sumando puntos por cada pista. Devuelve el tipo y
// la pista que más pesó, en castellano.
func classify(in kindInput) (kind, why string) {
	sb := &scoreBoard{score: map[string]float64{}, why: map[string]string{}, best: map[string]float64{}}
	if in.Gateway {
		sb.add(KindRouter, 100, "Es la puerta de enlace")
	}
	if in.Self {
		sb.add(KindServer, 100, "Es el server donde corre Sentinel")
	}
	vendor := strings.ToLower(in.Vendor)
	hostOS, arch := strings.ToLower(in.HostOS), strings.ToLower(in.HostArch)
	switch {
	case hostOS == "windows":
		sb.add(KindPC, 60, "Host de Sentinel con Windows")
	case hostOS == "linux" && (arch == "arm64" || arch == "arm") && strings.Contains(vendor, "raspberry"):
		sb.add(KindRaspberry, 70, "Host de Sentinel en una Raspberry Pi")
	case hostOS == "linux" && (arch == "arm64" || arch == "arm"):
		sb.add(KindRaspberry, 30, "Host de Sentinel con Linux en ARM")
	case hostOS == "linux":
		sb.add(KindServer, 40, "Host de Sentinel con Linux")
	case hostOS == "darwin":
		sb.add(KindLaptop, 40, "Host de Sentinel con macOS")
	}
	if vendor != "" {
		for _, r := range vendorRules {
			for _, m := range r.match {
				if strings.Contains(vendor, m) {
					sb.add(r.kind, r.weight, "Fabricante "+in.Vendor)
					break
				}
			}
		}
	}
	seen := map[string]bool{}
	for _, n := range in.Names {
		low := strings.ToLower(strings.TrimSpace(n))
		if low == "" {
			continue
		}
		for _, r := range nameRules {
			if seen[r.kind] {
				continue
			}
			if m := nameREs[r.kind].FindStringSubmatch(low); m != nil {
				word := ""
				for _, g := range m[1:] {
					if g != "" {
						word = g
						break
					}
				}
				seen[r.kind] = true
				sb.add(r.kind, 60, fmt.Sprintf("El nombre dice %q", word))
			}
		}
		// "Deco" a secas de TP-Link es su mesh Wi-Fi, no un decodificador.
		if seen[KindTV] && strings.Contains(vendor, "tp-link") && sb.why[KindTV] == `El nombre dice "deco"` {
			sb.score[KindTV] -= 60
			delete(sb.best, KindTV)
			seen[KindRouter] = true
			sb.add(KindRouter, 60, "Deco de TP-Link: es su mesh Wi-Fi")
		}
		if !seen[KindPrinter] && reHPPrinter.MatchString(low) {
			seen[KindPrinter] = true
			sb.add(KindPrinter, 60, "El nombre es el de una impresora HP")
		}
	}
	classifyPorts(sb, in.Ports)
	switch os := strings.ToLower(in.TSOS); os {
	case "ios":
		sb.add(KindPhone, 40, "Tailscale dice que es iOS")
	case "android":
		sb.add(KindPhone, 40, "Tailscale dice que es Android")
	case "windows":
		sb.add(KindPC, 40, "Tailscale dice que es Windows")
	case "macos":
		sb.add(KindLaptop, 30, "Tailscale dice que es macOS")
	case "linux":
		sb.add(KindServer, 15, "Tailscale dice que es Linux")
	}
	if in.RandomMAC {
		sb.add(KindPhone, 15, "MAC privada: suele ser un celular")
	}
	best, bestScore := KindOther, 0.0
	for _, k := range Kinds {
		if s := sb.score[k]; s > bestScore {
			best, bestScore = k, s
		}
	}
	if bestScore == 0 {
		return KindOther, "Sin pistas"
	}
	return best, sb.why[best]
}

func classifyPorts(sb *scoreBoard, ports []Port) {
	if len(ports) == 0 {
		return
	}
	has := map[int]bool{}
	for _, p := range ports {
		has[p.Port] = true
	}
	for _, p := range []int{9100, 631, 515} {
		if has[p] {
			sb.add(KindPrinter, 50, fmt.Sprintf("Tiene abierto el puerto %d (impresión)", p))
			break
		}
	}
	if has[554] {
		sb.add(KindCamera, 50, "Tiene abierto el puerto 554 (video RTSP)")
	}
	if has[8008] || has[8009] {
		sb.add(KindTV, 45, "Tiene abierto el puerto de Chromecast (8008/8009)")
	}
	if has[62078] {
		sb.add(KindPhone, 50, "Tiene abierto el puerto 62078 (sincronización de iPhone)")
	}
	if has[3389] {
		sb.add(KindPC, 45, "Tiene abierto el puerto 3389 (escritorio remoto)")
	} else if has[135] && has[445] {
		sb.add(KindPC, 40, "Tiene abiertos los puertos 135 y 445 (Windows)")
	}
	if has[6668] {
		sb.add(KindIoT, 45, "Tiene abierto el puerto 6668 (Tuya)")
	}
	if has[5000] || has[5001] {
		sb.add(KindServer, 20, "Tiene abierto el puerto 5000/5001 (NAS)")
	}
	if has[22] && (has[80] || has[443]) && len(ports) >= 4 {
		sb.add(KindServer, 35, "Tiene SSH, web y otros servicios")
	}
	if has[53] && (has[80] || has[443]) {
		sb.add(KindRouter, 35, "Responde DNS y web, como un router")
	}
}
