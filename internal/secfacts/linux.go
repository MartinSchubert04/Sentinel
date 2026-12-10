//go:build linux

package secfacts

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// collectOS lee lo de Linux. Cada parte que falla deja su motivo en f.Errors y sigue.
func collectOS(ctx context.Context, f *core.SecurityFacts) {
	readListen(ctx, f)
	readSSH(ctx, f)
	readFirewall(ctx, f)
	readIntrusion(f)
	readUpdates(ctx, f)
	readKernel(f)
	readUsers(f)
	readTime(ctx, f)
	if _, err := os.Stat(DockerSocket); err == nil {
		d, err := readDocker(ctx, DockerSocket)
		if err != nil {
			f.Errors["docker"] = "no se pudo leer Docker: " + err.Error()
		} else {
			f.Docker = d
		}
	}
}

func readListen(ctx context.Context, f *core.SecurityFacts) {
	if out, err := run(ctx, 10*time.Second, "ss", "-Htulpn"); err == nil {
		f.Listen, f.ListenSrc = ParseSS(out), "ss"
		return
	}
	for _, p := range []struct{ file, proto string }{
		{"/proc/net/tcp", "tcp"}, {"/proc/net/tcp6", "tcp"}, {"/proc/net/udp", "udp"}, {"/proc/net/udp6", "udp"},
	} {
		if b, err := os.ReadFile(p.file); err == nil {
			f.Listen = append(f.Listen, ParseProcNet(b, p.proto)...)
		}
	}
	f.ListenSrc = "proc"
}

func readSSH(ctx context.Context, f *core.SecurityFacts) {
	bin, _ := exec.LookPath("sshd")
	if bin == "" {
		if _, err := os.Stat("/usr/sbin/sshd"); err == nil {
			bin = "/usr/sbin/sshd"
		}
	}
	_, cfgErr := os.Stat("/etc/ssh/sshd_config")
	if bin == "" && cfgErr != nil {
		return // no hay servidor SSH
	}
	// sshd -T muestra la configuración efectiva sin arrancar nada (como root; si no, falla
	// por las llaves del host y se lee el archivo).
	if bin != "" {
		if out, err := run(ctx, 5*time.Second, bin, "-T"); err == nil {
			if s := ParseSSHDT(out); s != nil {
				f.SSH = s
				return
			}
		}
	}
	s, ok := ParseSSHDConfig("/etc/ssh/sshd_config", SSHConfigReader{ReadFile: os.ReadFile, Glob: filepath.Glob})
	if !ok {
		f.Errors["ssh"] = "no se pudo leer /etc/ssh/sshd_config"
		return
	}
	f.SSH = s
}

func readFirewall(ctx context.Context, f *core.SecurityFacts) {
	// ufw: su config se puede leer sin root (`ufw status` pide root).
	if b, err := os.ReadFile("/etc/ufw/ufw.conf"); err == nil && ParseUFWConf(b) {
		fw := &core.FirewallFacts{Tool: "ufw", Active: true, InputPolicy: "drop"}
		if d, err := os.ReadFile("/etc/default/ufw"); err == nil {
			if p := ParseUFWDefault(d); p != "" {
				fw.InputPolicy = p
			}
		}
		fw.InputRules = -1 // no se cuentan sin root
		f.Firewall = fw
		return
	}
	var errs []string
	if _, err := exec.LookPath("nft"); err == nil {
		out, err := run(ctx, 10*time.Second, "nft", "list", "ruleset")
		if err == nil {
			rules, policy, found := ParseNftRuleset(out)
			if found {
				f.Firewall = &core.FirewallFacts{Tool: "nftables", Active: rules > 0 || policy == "drop" || policy == "reject",
					InputPolicy: policy, InputRules: rules}
				return
			}
		} else {
			errs = append(errs, "nft: "+errText(err))
		}
	}
	if _, err := exec.LookPath("iptables"); err == nil {
		out, err := run(ctx, 10*time.Second, "iptables", "-S", "INPUT")
		if err == nil {
			rules, policy := ParseIptables(out)
			f.Firewall = &core.FirewallFacts{Tool: "iptables", Active: rules > 0 || policy == "drop",
				InputPolicy: policy, InputRules: rules}
			return
		}
		errs = append(errs, "iptables: "+errText(err))
	}
	if len(errs) > 0 {
		f.Errors["firewall"] = "no se pudieron leer las reglas (hace falta root): " + strings.Join(errs, "; ")
		return
	}
	f.Firewall = &core.FirewallFacts{Tool: "none", InputPolicy: "accept"}
}

func readIntrusion(f *core.SecurityFacts) {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	var comms []string
	for _, e := range ents {
		n := e.Name()
		if n[0] < '0' || n[0] > '9' {
			continue
		}
		if b, err := os.ReadFile("/proc/" + n + "/comm"); err == nil {
			comms = append(comms, string(b))
		}
	}
	i := IntrusionFromComms(comms)
	if _, err := os.Stat("/var/run/fail2ban/fail2ban.sock"); err == nil {
		i.Fail2ban = true
	}
	f.Intrusion = &i
}

func readUpdates(ctx context.Context, f *core.SecurityFacts) {
	if _, err := exec.LookPath("apt"); err != nil {
		return // solo Debian y derivados
	}
	u := &core.UpdateFacts{Source: "apt"}
	// apt list lee la caché que ya está (no corre apt update): no cambia nada.
	if out, err := run(ctx, 90*time.Second, "apt", "list", "--upgradable"); err == nil {
		u.Pending, u.Security, u.SecurityPkgs = ParseAptUpgradable(out)
		u.Known = true
	} else if b, err2 := os.ReadFile("/var/lib/update-notifier/updates-available"); err2 == nil {
		if p, s, ok := ParseUpdateNotifier(b); ok {
			u.Source, u.Pending, u.Security, u.Known = "update-notifier", p, s, true
		}
	} else {
		f.Errors["updates"] = "apt list --upgradable: " + errText(err)
	}
	// unattended-upgrades: instalado y APT::Periodic::Unattended-Upgrade distinto de "0".
	val := ""
	names, _ := filepath.Glob("/etc/apt/apt.conf.d/*")
	for _, n := range names {
		if b, err := os.ReadFile(n); err == nil {
			if v := ParseAptPeriodic(b); v != "" {
				val = v
			}
		}
	}
	_, binErr := os.Stat("/usr/bin/unattended-upgrade")
	auto := binErr == nil && val != "" && val != "0"
	u.Auto = &auto
	for _, p := range []string{"/var/run/reboot-required", "/run/reboot-required"} {
		if _, err := os.Stat(p); err == nil {
			u.RebootRequired = true
			if b, err := os.ReadFile(p + ".pkgs"); err == nil {
				for _, l := range strings.Fields(string(b)) {
					if len(u.RebootPkgs) < 20 {
						u.RebootPkgs = append(u.RebootPkgs, l)
					}
				}
			}
			break
		}
	}
	for _, p := range []string{"/var/lib/apt/periodic/update-success-stamp", "/var/cache/apt/pkgcache.bin"} {
		if st, err := os.Stat(p); err == nil {
			u.CacheAge = int64(time.Since(st.ModTime()).Seconds())
			break
		}
	}
	f.Updates = u
}

func readKernel(f *core.SecurityFacts) {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return
	}
	k := &core.KernelFacts{Running: strings.TrimSpace(string(b))}
	if ents, err := os.ReadDir("/boot"); err == nil {
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		k.Newest = NewestKernel(names)
	}
	f.Kernel = k
}

func readUsers(f *core.SecurityFacts) {
	b, err := os.ReadFile("/etc/passwd")
	if err != nil {
		f.Errors["users"] = "no se pudo leer /etc/passwd"
		return
	}
	extra, login := ParsePasswd(b)
	u := &core.UserFacts{ExtraUID0: extra, NoPassword: []string{}}
	if u.ExtraUID0 == nil {
		u.ExtraUID0 = []string{}
	}
	if sb, err := os.ReadFile("/etc/shadow"); err == nil {
		u.Shadow = true
		for _, name := range ShadowEmpty(sb) {
			if login[name] {
				u.NoPassword = append(u.NoPassword, name)
			}
		}
	} else if errors.Is(err, os.ErrPermission) {
		f.Errors["users"] = "sin permiso para leer /etc/shadow (el agente no corre como root): no se sabe si hay usuarios sin contraseña"
	}
	f.Users = u
}

func readTime(ctx context.Context, f *core.SecurityFacts) {
	// systemd-timesyncd deja este archivo cuando sincronizó.
	if _, err := os.Stat("/run/systemd/timesync/synchronized"); err == nil {
		f.Time = &core.TimeFacts{Source: "timesyncd", Synced: true}
		return
	}
	if out, err := run(ctx, 5*time.Second, "timedatectl", "show", "-p", "NTPSynchronized", "--value"); err == nil {
		v := strings.TrimSpace(string(out))
		if v == "yes" || v == "no" {
			f.Time = &core.TimeFacts{Source: "timedatectl", Synced: v == "yes"}
			if v == "no" {
				if out, err := run(ctx, 5*time.Second, "chronyc", "-n", "tracking"); err == nil {
					if synced, ok := ParseChrony(out); ok {
						f.Time = &core.TimeFacts{Source: "chronyc", Synced: synced}
					}
				}
			}
			return
		}
	}
	if out, err := run(ctx, 5*time.Second, "chronyc", "-n", "tracking"); err == nil {
		if synced, ok := ParseChrony(out); ok {
			f.Time = &core.TimeFacts{Source: "chronyc", Synced: synced}
			return
		}
	}
	f.Errors["time"] = "no se pudo saber (ni timedatectl ni chronyc respondieron)"
}
