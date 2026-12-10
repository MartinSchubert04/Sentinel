package secfacts

import (
	"encoding/json"

	"io/fs"
	"os"
	"path"
	"reflect"
	"slices"
	"testing"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseSS(t *testing.T) {
	got := ParseSS(read(t, "ss.txt"))
	want := []core.ListenSock{
		{Proto: "udp", Addr: "127.0.0.53", Port: 53, Process: "systemd-resolve", PID: 612},
		{Proto: "udp", Addr: "0.0.0.0", Port: 5353, Process: "avahi-daemon", PID: 700},
		{Proto: "udp", Addr: "fe80::1", Port: 546, Process: "systemd-network", PID: 590},
		{Proto: "tcp", Addr: "0.0.0.0", Port: 22, Process: "sshd", PID: 1001},
		{Proto: "tcp", Addr: "::", Port: 22, Process: "sshd", PID: 1001},
		{Proto: "tcp", Addr: "127.0.0.1", Port: 8787, Process: "sentinel", PID: 1200},
		{Proto: "tcp", Addr: "172.17.0.1", Port: 8787, Process: "sentinel", PID: 1200},
		{Proto: "tcp", Addr: "0.0.0.0", Port: 5432, Process: "docker-proxy", PID: 1500},
		{Proto: "tcp", Addr: "::", Port: 80, Process: "nginx", PID: 1600},
		{Proto: "tcp", Addr: "100.64.1.2", Port: 443, Process: "tailscaled", PID: 800},
		{Proto: "tcp", Addr: "0.0.0.0", Port: 445, Process: "smbd", PID: 1700},
	}
	if !reflect.DeepEqual(got, want) {
		b, _ := json.MarshalIndent(got, "", " ")
		t.Fatalf("ss:\n%s", b)
	}
}

func TestParseProcNet(t *testing.T) {
	tcp := "  sl  local_address rem_address   st\n" +
		"   0: 00000000:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1 1\n" +
		"   1: 0100007F:2253 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 2 1\n" +
		"   2: 0A0200C0:0016 320200C0:C738 01 00000000:00000000 00:00000000 00000000     0        0 3 1\n"
	got := ParseProcNet([]byte(tcp), "tcp")
	want := []core.ListenSock{{Proto: "tcp", Addr: "0.0.0.0", Port: 22}, {Proto: "tcp", Addr: "127.0.0.1", Port: 8787}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tcp: %+v", got)
	}
	tcp6 := "  sl  local_address rem_address st\n" +
		"   0: 00000000000000000000000000000000:0016 00000000000000000000000000000000:0000 0A 0 0 0 0 0 1 1\n"
	if got := ParseProcNet([]byte(tcp6), "tcp"); len(got) != 1 || got[0].Addr != "::" {
		t.Fatalf("tcp6: %+v", got)
	}
}

func TestParseSSHDT(t *testing.T) {
	s := ParseSSHDT(read(t, "sshd_t.txt"))
	want := &core.SSHFacts{Source: "sshd -T", Ports: []int{22, 2222}, PasswordAuth: "yes", PermitRootLogin: "prohibit-password",
		KbdInteractive: "no", PubkeyAuth: "yes", PermitEmptyPw: "no"}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("sshd -T: %+v", s)
	}
	if ParseSSHDT([]byte("sshd: no hostkeys available -- exiting.\n")) != nil {
		t.Fatal("aceptó un error como configuración")
	}
}

// memFS es un sistema de archivos en memoria para sshd_config.
type memFS map[string]string

func (m memFS) reader() SSHConfigReader {
	return SSHConfigReader{
		ReadFile: func(n string) ([]byte, error) {
			if s, ok := m[n]; ok {
				return []byte(s), nil
			}
			return nil, fs.ErrNotExist
		},
		Glob: func(p string) ([]string, error) {
			var out []string
			for n := range m {
				if ok, _ := path.Match(p, n); ok {
					out = append(out, n)
				}
			}
			return out, nil
		},
	}
}

func TestParseSSHDConfig(t *testing.T) {
	files := memFS{
		"/etc/ssh/sshd_config": "Include /etc/ssh/sshd_config.d/*.conf\n" +
			"# PasswordAuthentication no\n" +
			"PasswordAuthentication no\n" +
			"KbdInteractiveAuthentication no\n" +
			"PermitRootLogin yes\n" +
			"Port 22\n" +
			"Match User backup\n" +
			"  PasswordAuthentication yes\n" +
			"  PermitEmptyPasswords yes\n",
		// Como en las imágenes de cloud-init: gana porque se incluye antes.
		"/etc/ssh/sshd_config.d/50-cloud-init.conf": "PasswordAuthentication yes\n",
		"/etc/ssh/sshd_config.d/10-port.conf":       "Port=2222\n",
	}
	s, ok := ParseSSHDConfig("/etc/ssh/sshd_config", files.reader())
	if !ok {
		t.Fatal("no leyó el archivo")
	}
	want := &core.SSHFacts{Source: "sshd_config", Ports: []int{2222, 22}, PasswordAuth: "yes", PermitRootLogin: "yes",
		KbdInteractive: "no", PubkeyAuth: "yes", PermitEmptyPw: "no"}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("sshd_config: %+v", s)
	}
	// Vacío: los valores por defecto de OpenSSH.
	s, _ = ParseSSHDConfig("/x", memFS{"/x": ""}.reader())
	if s.PasswordAuth != "yes" || s.PermitRootLogin != "prohibit-password" || !slices.Equal(s.Ports, []int{22}) {
		t.Fatalf("defaults: %+v", s)
	}
	if _, ok := ParseSSHDConfig("/no", memFS{}.reader()); ok {
		t.Fatal("ok sin archivo")
	}
}

func TestParseApt(t *testing.T) {
	p, s, pkgs := ParseAptUpgradable(read(t, "apt_upgradable.txt"))
	if p != 5 || s != 3 || !slices.Equal(pkgs, []string{"openssl", "libssl3", "tzdata"}) {
		t.Fatalf("apt: %d %d %v", p, s, pkgs)
	}
	un := "\n12 updates can be applied immediately.\n5 of these updates are standard security updates.\nTo see these additional updates run: apt list --upgradable\n"
	if p, s, ok := ParseUpdateNotifier([]byte(un)); !ok || p != 12 || s != 5 {
		t.Fatalf("update-notifier: %d %d %v", p, s, ok)
	}
	if _, _, ok := ParseUpdateNotifier([]byte("Se pueden aplicar 3 actualizaciones\n")); ok {
		t.Fatal("entendió otro idioma")
	}
	conf := "APT::Periodic::Update-Package-Lists \"1\";\nAPT::Periodic::Unattended-Upgrade \"1\";\n// APT::Periodic::Unattended-Upgrade \"0\";\n"
	if v := ParseAptPeriodic([]byte(conf)); v != "1" {
		t.Fatalf("periodic: %q", v)
	}
}

func TestUsers(t *testing.T) {
	passwd := "root:x:0:0:root:/root:/bin/bash\n" +
		"daemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin\n" +
		"toor:x:0:0::/root:/bin/sh\n" +
		"ana:x:1000:1000::/home/ana:/bin/bash\n" +
		"svc:x:999:999::/var/lib/svc:/bin/false\n" +
		"guest:x:1001:1001::/home/guest:\n"
	extra, login := ParsePasswd([]byte(passwd))
	if !slices.Equal(extra, []string{"toor"}) || !login["ana"] || login["daemon"] || login["svc"] || !login["guest"] {
		t.Fatalf("passwd: %v %v", extra, login)
	}
	// Hashes inventados: lo único que importa es si el campo está vacío.
	shadow := "root:!:19000:0:99999:7:::\nana:$y$j9T$inventado$inventado:19000::::::\nguest::19000::::::\nsvc:*:19000::::::\n"
	if got := ShadowEmpty([]byte(shadow)); !slices.Equal(got, []string{"guest"}) {
		t.Fatalf("shadow: %v", got)
	}
}

func TestFirewallParsers(t *testing.T) {
	rules, pol, found := ParseNftRuleset(read(t, "nft.txt"))
	if !found || rules != 3 || pol != "drop" {
		t.Fatalf("nft: %d %q %v", rules, pol, found)
	}
	if _, _, found := ParseNftRuleset([]byte("table ip nat {\n}\n")); found {
		t.Fatal("encontró input sin cadena")
	}
	r, p := ParseIptables([]byte("-P INPUT ACCEPT\n-A INPUT -i lo -j ACCEPT\n-A INPUT -p tcp --dport 22 -j ACCEPT\n"))
	if r != 2 || p != "accept" {
		t.Fatalf("iptables: %d %q", r, p)
	}
	if !ParseUFWConf([]byte("# comentario\nENABLED=yes\nLOGLEVEL=low\n")) || ParseUFWConf([]byte("ENABLED=no\n")) {
		t.Fatal("ufw.conf")
	}
	if ParseUFWDefault([]byte(`DEFAULT_INPUT_POLICY="DROP"`)) != "drop" {
		t.Fatal("ufw default")
	}
}

func TestMisc(t *testing.T) {
	if s, ok := ParseChrony([]byte("Reference ID    : C0000201 (192.0.2.1)\nLeap status     : Normal\n")); !ok || !s {
		t.Fatal("chrony")
	}
	if CompareVersions("6.8.0-51-generic", "6.8.0-49-generic") != 1 || CompareVersions("1.1.2", "1.2.0") != -1 || CompareVersions("1.1", "1.1") != 0 {
		t.Fatal("versiones")
	}
	if k := NewestKernel([]string{"vmlinuz-6.8.0-49-generic", "vmlinuz-6.8.0-51-generic", "vmlinuz-6.8.0-49-generic.old", "vmlinuz", "initrd.img"}); k != "6.8.0-51-generic" {
		t.Fatalf("kernel: %q", k)
	}
	if i := IntrusionFromComms([]string{"bash\n", "fail2ban-server\n"}); !i.Fail2ban || i.CrowdSec {
		t.Fatalf("intrusion: %+v", i)
	}
	if p := permOf("/x/.env", "env", 0o644); p.Mode != "0644" || !p.Other || !p.Group {
		t.Fatalf("perm: %+v", p)
	}
	if p := permOf("/x/secrets.json", "secrets", 0o600); p.Other || p.Group {
		t.Fatalf("perm 600: %+v", p)
	}
}

func TestContainerFromInspect(t *testing.T) {
	var in DockerInspect
	if err := json.Unmarshal(read(t, "docker_inspect.json"), &in); err != nil {
		t.Fatal(err)
	}
	c := ContainerFromInspect(&in, map[string]int64{"sha256:1111": 1700000000})
	want := core.DockerContainer{Name: "db", Image: "postgres:latest", ImageCreated: 1700000000, State: "running", Health: "unhealthy",
		Privileged: true, NetworkMode: "app_default", CapAdd: []string{"SYS_ADMIN", "NET_BIND_SERVICE"}, DockerSock: true, SockRO: true,
		Ports:   []core.DockerPort{{IP: "0.0.0.0", Port: 5432, Private: 5432, Proto: "tcp"}, {IP: "::", Port: 5432, Private: 5432, Proto: "tcp"}},
		Project: "app", WorkingDir: "/srv/app"}
	if !reflect.DeepEqual(c, want) {
		b, _ := json.MarshalIndent(c, "", " ")
		t.Fatalf("container:\n%s", b)
	}
	// Parado: los puertos configurados.
	in.State.Status = "exited"
	if c := ContainerFromInspect(&in, nil); len(c.Ports) != 1 || c.Ports[0].IP != "" || c.Ports[0].Port != 5432 {
		t.Fatalf("parado: %+v", c.Ports)
	}
}

func TestParseWindows(t *testing.T) {
	f := &core.SecurityFacts{Errors: map[string]string{}}
	if err := ParseWindows(read(t, "windows.json"), f); err != nil {
		t.Fatal(err)
	}
	if len(f.Listen) != 4 || f.Listen[0].Port != 3389 || f.Listen[0].Process != "svchost" || f.ListenSrc != "powershell" {
		t.Fatalf("listen: %+v", f.Listen)
	}
	fw := f.Firewall
	if fw == nil || fw.Active || fw.InputPolicy != "accept" || len(fw.Profiles) != 3 || fw.Profiles[2].Enabled {
		t.Fatalf("firewall: %+v", fw)
	}
	if d := f.Defender; d == nil || !d.Enabled || d.RealTime || d.SignatureAge != 2 {
		t.Fatalf("defender: %+v", d)
	}
	if !f.Updates.RebootRequired || f.Kernel.Running != "24H2 (26100.2033)" {
		t.Fatalf("updates/kernel: %+v %+v", f.Updates, f.Kernel)
	}
	if err := ParseWindows([]byte("no es json"), f); err == nil {
		t.Fatal("aceptó basura")
	}

}
