package netmap

import (
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		name string
		in   kindInput
		kind string
		why  string // parte del motivo
	}{
		{"sin pistas", kindInput{}, KindOther, "Sin pistas"},
		{"gateway", kindInput{Gateway: true, Vendor: "Espressif"}, KindRouter, "puerta de enlace"},
		{"el server", kindInput{Self: true, Vendor: "Intel Corporate"}, KindServer, "Sentinel"},
		{"raspberry por fabricante", kindInput{Vendor: "Raspberry Pi Trading"}, KindRaspberry, "Raspberry"},
		{"agente windows", kindInput{HostOS: "windows", Vendor: "Micro-Star"}, KindPC, "Windows"},
		{"agente arm64 en raspberry", kindInput{HostOS: "linux", HostArch: "arm64", Vendor: "Raspberry Pi Trading"}, KindRaspberry, "Raspberry"},
		{"esp32", kindInput{Vendor: "Espressif"}, KindIoT, "Espressif"},
		{"enchufe por nombre", kindInput{Names: []string{"tapo-p100-cocina"}}, KindIoT, "tapo"},
		{"iphone", kindInput{Names: []string{"iPhone-de-Ana"}, RandomMAC: true}, KindPhone, "iphone"},
		{"mac privada sola", kindInput{RandomMAC: true}, KindPhone, "MAC privada"},
		{"tele chromecast", kindInput{Names: []string{"Chromecast-Living"}}, KindTV, "chromecast"},
		{"tele lg por nombre gana a fabricante", kindInput{Vendor: "LG Electronics", Names: []string{"LGwebOSTV"}}, KindTV, ""},
		{"ps5", kindInput{Names: []string{"PS5-123"}}, KindConsole, "ps5"},
		{"consola por fabricante", kindInput{Vendor: "Sony Interactive Entertainment"}, KindConsole, "Sony"},
		{"notebook", kindInput{Names: []string{"MacBookPro"}, Vendor: "Apple"}, KindLaptop, "macbook"},
		{"pc por nombre", kindInput{Names: []string{"martin-pc"}}, KindPC, `"pc"`},
		{"pc no matchea epcos", kindInput{Names: []string{"epcos-sensor"}}, KindOther, "Sin pistas"},
		{"desktop windows", kindInput{Names: []string{"DESKTOP-ABC123"}}, KindPC, "desktop"},
		{"impresora hp", kindInput{Names: []string{"HP1A2B3C"}}, KindPrinter, "HP"},
		{"impresora por puerto", kindInput{Ports: []Port{{Port: 9100, Proto: "tcp"}, {Port: 80, Proto: "tcp"}}}, KindPrinter, "9100"},
		{"cámara por puerto", kindInput{Ports: []Port{{Port: 554, Proto: "tcp"}}, Vendor: "Example"}, KindCamera, "554"},
		{"cámara por fabricante", kindInput{Vendor: "Hikvision Digital"}, KindCamera, "Hikvision"},
		{"tailscale ios", kindInput{TSOS: "iOS"}, KindPhone, "iOS"},
		{"tailscale windows", kindInput{TSOS: "windows"}, KindPC, "Windows"},
		{"tailscale macos", kindInput{TSOS: "macOS"}, KindLaptop, "macOS"},
		{"nas", kindInput{Vendor: "Synology Incorporated"}, KindServer, "Synology"},
		{"server por puertos", kindInput{Ports: []Port{{Port: 22}, {Port: 80}, {Port: 443}, {Port: 8080}}}, KindServer, "SSH"},
		{"router por fabricante débil", kindInput{Vendor: "TP-Link"}, KindRouter, "TP-Link"},
		{"tp-link con nombre de enchufe es iot", kindInput{Vendor: "TP-Link", Names: []string{"Kasa-Plug"}}, KindIoT, ""},
		{"raspberry por nombre", kindInput{Names: []string{"raspberrypi.example.lan"}}, KindRaspberry, "raspberry"},
		{"windows por puertos", kindInput{Ports: []Port{{Port: 135}, {Port: 445}}}, KindPC, "135"},
		// Decodificadores, set-top boxes y streamers son tele o media, no router.
		{"decodificador commscope", kindInput{Vendor: "CommScope", Names: []string{"movistar-decodificador"}}, KindTV, "decodificador"},
		{"deco arris", kindInput{Vendor: "ARRIS Group", Names: []string{"deco-living"}}, KindTV, "deco"},
		{"stb", kindInput{Names: []string{"STB-dormitorio"}}, KindTV, "stb"},
		{"apple tv", kindInput{Vendor: "Apple", Names: []string{"Apple-TV"}}, KindTV, ""},
		{"fire tv", kindInput{Vendor: "Amazon Technologies", Names: []string{"Fire TV Stick"}}, KindTV, ""},
		{"roku", kindInput{Names: []string{"Roku-Ultra"}}, KindTV, "roku"},
		{"deco mesh de tp-link es router", kindInput{Vendor: "TP-Link Systems", Names: []string{"Deco-M5"}}, KindRouter, "mesh"},
		{"marca de isp sola no es router", kindInput{Names: []string{"movistar-xyz"}}, KindOther, "Sin pistas"},
		{"marca de isp con celular", kindInput{Names: []string{"personal-galaxy"}, Vendor: "Huawei"}, KindPhone, "galaxy"},
		{"fabricante de isp solo, router débil", kindInput{Vendor: "Sagemcom Broadband"}, KindRouter, "Sagemcom"},
		{"repetidor por nombre", kindInput{Names: []string{"repetidor-patio"}}, KindRouter, "repetidor"},
	}
	for _, c := range cases {
		k, why := classify(c.in)
		if k != c.kind || !strings.Contains(why, c.why) {
			t.Errorf("%s: classify = %s, %q; quiero %s con %q", c.name, k, why, c.kind, c.why)
		}
	}
}

func TestKindLabels(t *testing.T) {
	for _, k := range Kinds {
		if !validKind(k) || kindLabel(k) == "" {
			t.Errorf("tipo %q sin etiqueta", k)
		}
	}
	if validKind("tostadora") || kindLabel("tostadora") != "Otro" {
		t.Error("tipo inválido")
	}
	if kindLabel(KindTV) != "Tele o media" {
		t.Error(kindLabel(KindTV))
	}
	if kindLabel(KindPhone) != "Celular o tablet" {
		t.Error(kindLabel(KindPhone))
	}
}
