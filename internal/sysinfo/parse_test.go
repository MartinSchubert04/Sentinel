package sysinfo

import (
	"math"
	"reflect"
	"testing"
	"time"
)

// Fixtures sintéticos con el formato real de cada archivo.

const procStat = `cpu  1000 50 300 8000 100 10 20 5 0 0
cpu0 250 10 80 2000 30 3 5 1 0 0
cpu1 250 15 70 2000 20 2 5 1 0 0
cpu2 250 15 80 2000 25 3 5 2 0 0
cpu3 250 10 70 2000 25 2 5 1 0 0
intr 123456 0 0 0 1 2 3 4 5 6 7 8 9
ctxt 987654
btime 1765000000
processes 4321
procs_running 2
procs_blocked 0
`

func TestParseStat(t *testing.T) {
	total, cores, btime := parseStat([]byte(procStat), nil)
	if cores != nil {
		t.Fatalf("sin pedir núcleos devolvió %d", len(cores))
	}
	if total.total != 1000+50+300+8000+100+10+20+5 || total.idle != 8100 {
		t.Fatalf("total = %+v", total)
	}
	if btime != 1765000000 {
		t.Fatalf("btime = %d", btime)
	}
	_, cores, _ = parseStat([]byte(procStat), make([]cpuTimes, 0, 2))
	if len(cores) != 4 || cores[1].idle != 2020 {
		t.Fatalf("núcleos = %+v", cores)
	}
	next := cpuTimes{idle: total.idle + 50, total: total.total + 100}
	if u := next.usage(total); math.Abs(u-50) > 1e-9 {
		t.Fatalf("uso = %v, quería 50", u)
	}
	if u := total.usage(next); u != 0 {
		t.Fatalf("contador para atrás: uso = %v", u)
	}
}

const meminfo = `MemTotal:        4146176 kB
MemFree:          274432 kB
MemAvailable:    1637376 kB
Buffers:           81920 kB
Cached:          1394688 kB
SwapCached:        40960 kB
Active:          2000000 kB
SwapTotal:       2097148 kB
SwapFree:           2048 kB
Shmem:            129024 kB
SReclaimable:      81920 kB
`

func TestParseMeminfo(t *testing.T) {
	m := parseMeminfo([]byte(meminfo))
	want := memInfo{Total: 4146176 * 1024, Free: 274432 * 1024, Avail: 1637376 * 1024, Buffers: 81920 * 1024,
		Cached: 1394688 * 1024, SReclaimable: 81920 * 1024, Shmem: 129024 * 1024, SwapTotal: 2097148 * 1024, SwapFree: 2048 * 1024}
	if m != want {
		t.Fatalf("meminfo = %+v\nquería    %+v", m, want)
	}
}

func TestFirstFloat(t *testing.T) {
	if v := firstFloat([]byte("0.42 0.35 0.30 2/345 6789\n")); math.Abs(v-0.42) > 1e-9 {
		t.Fatalf("loadavg = %v", v)
	}
	if v := firstFloat([]byte("2417210.98 9514992.40\n")); math.Abs(v-2417210.98) > 1e-6 {
		t.Fatalf("uptime = %v", v)
	}
}

const netDev = `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 5000      50    0    0    0     0          0         0     5000      50    0    0    0     0       0          0
  eth0: 1000000   900    0    0    0     0          0         0   200000     800    0    0    0     0       0          0
 wlan0:   30000   100    0    0    0     0          0         0     4000      90    0    0    0     0       0          0
docker0:   7777    10    0    0    0     0          0         0     8888      10    0    0    0     0       0          0
vethab12: 111     1    0    0    0     0          0         0      222       2    0    0    0     0       0          0
tailscale0: 999   9    0    0    0     0          0         0      999       9    0    0    0     0       0          0
`

func TestParseNetDev(t *testing.T) {
	got := map[string][2]uint64{}
	var rx, tx uint64
	parseNetDev([]byte(netDev), func(name []byte, r, x uint64) {
		got[string(name)] = [2]uint64{r, x}
		if !netVirtual(name) {
			rx += r
			tx += x
		}
	})
	if len(got) != 6 || got["eth0"] != [2]uint64{1000000, 200000} || got["vethab12"] != [2]uint64{111, 222} {
		t.Fatalf("interfaces = %v", got)
	}
	if rx != 1030000 || tx != 204000 {
		t.Fatalf("total físico = %d/%d (sin lo, docker, veth ni tailscale)", rx, tx)
	}
}

const diskstats = ` 179       0 mmcblk0 5000 100 400000 3000 2000 300 160000 9000 0 5000 12000 0 0 0 0
 179       2 mmcblk0p2 4800 90 390000 2900 1990 290 159000 8900 0 4900 11800 0 0 0 0
 259       0 nvme0n1 10 0 80 1 0 0 0 0 0 1 1 0 0 0 0
`

func TestParseDiskstats(t *testing.T) {
	got := map[string][2]uint64{}
	parseDiskstats([]byte(diskstats), func(n []byte, rd, wr uint64) { got[string(n)] = [2]uint64{rd, wr} })
	if got["mmcblk0p2"] != [2]uint64{390000, 159000} || len(got) != 3 {
		t.Fatalf("diskstats = %v", got)
	}
}

func TestParsePidStat(t *testing.T) {
	// comm con espacios y paréntesis
	b := []byte("1234 (my (weird) proc) S 1 1234 1234 0 -1 4194560 500 0 0 0 150 75 0 0 20 0 3 0 98765 123456789 2048 18446744073709551615 1 1 0 0 0 0 0 4096 0 0 0 0 17 2 0 0 0 0 0\n")
	s, ok := parsePidStat(b)
	if !ok || string(s.Comm) != "my (weird) proc" || s.UTime != 150 || s.STime != 75 || s.Start != 98765 || s.RSSPages != 2048 {
		t.Fatalf("pid stat = %+v %v (comm %q)", s, ok, s.Comm)
	}
	if _, ok := parsePidStat([]byte("1 (corto) S 1 2")); ok {
		t.Fatal("aceptó una línea incompleta")
	}
}

const memStat = `anon 104857600
file 52428800
kernel 8388608
kernel_stack 196608
shmem 1048576
inactive_file 20971520
active_file 31457280
`

func TestParseMemStat(t *testing.T) {
	m := parseMemStat([]byte(memStat))
	if m.Own() != 104857600+8388608+1048576 || m.InactiveFile != 20971520 {
		t.Fatalf("memory.stat = %+v", m)
	}
	if u := parseCPUStatUsage([]byte("usage_usec 123456789\nuser_usec 100\nsystem_usec 23\n")); u != 123456789 {
		t.Fatalf("usage_usec = %d", u)
	}
}

func TestContainerID(t *testing.T) {
	id := "4f3c2a1b0e9d8c7b6a5f4e3d2c1b0a9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b"
	cases := map[string]string{
		"0::/system.slice/docker-" + id + ".scope\n":          id,
		"/sys/fs/cgroup/system.slice/docker-" + id + ".scope": id,
		"0::/docker/" + id + "\n":                             id,
		"0::/user.slice/user-1000.slice/session-3.scope\n":    "",
		"/sys/fs/cgroup/system.slice/docker.service":          "",
		"/sys/fs/cgroup/system.slice/docker-1234.scope":       "",
	}
	for in, want := range cases {
		if got := containerID(in); got != want {
			t.Errorf("containerID(%q) = %q, quería %q", in, got, want)
		}
	}
}

const mounts = `/dev/mmcblk0p2 / ext4 rw,noatime 0 0
devtmpfs /dev devtmpfs rw 0 0
/dev/mmcblk0p1 /boot/firmware vfat rw 0 0
/dev/sda1 /mnt/mis\040datos ext4 rw 0 0
/dev/sda1 /srv/bind ext4 rw 0 0
overlay /var/lib/docker/overlay2/x/merged overlay rw 0 0
tmpfs /run tmpfs rw 0 0
`

func TestParseMounts(t *testing.T) {
	got := parseMounts([]byte(mounts))
	want := []mountEntry{{"/dev/mmcblk0p2", "/", "ext4"}, {"/dev/sda1", "/mnt/mis datos", "ext4"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mounts = %+v", got)
	}
}

func TestDocker(t *testing.T) {
	resp := []byte("HTTP/1.0 200 OK\r\nContent-Type: application/json\r\n\r\n" +
		`[{"Id":"abc","Names":["/web"],"Image":"nginx:1","State":"running","Status":"Up 3 hours (healthy)","HostConfig":{"NetworkMode":"bridge"}},` +
		`{"Id":"def","Names":["/ha"],"Image":"ha:2","State":"running","Status":"Up 1 day","HostConfig":{"NetworkMode":"host"}},` +
		`{"Id":"ghi","Names":["/old"],"Image":"x","State":"exited","Status":"Exited (0) 2 days ago","HostConfig":{"NetworkMode":"default"}}]`)
	code, body := splitHTTP(resp)
	if code != 200 {
		t.Fatalf("código %d", code)
	}
	list, ok := parseDockerList(body)
	want := []dockerInfo{
		{ID: "abc", Name: "web", Image: "nginx:1", State: "running", Health: "healthy"},
		{ID: "def", Name: "ha", Image: "ha:2", State: "running", HostNet: true},
		{ID: "ghi", Name: "old", Image: "x", State: "exited"},
	}
	if !ok || !reflect.DeepEqual(list, want) {
		t.Fatalf("lista = %+v", list)
	}
	if h := healthFromStatus("Up 5 seconds (health: starting)"); h != "starting" {
		t.Fatalf("salud = %q", h)
	}
}

func TestParseAllocs(t *testing.T) {
	b := []byte(procStat)
	m := []byte(meminfo)
	n := []byte(netDev)
	allocs := testing.AllocsPerRun(100, func() {
		parseStat(b, nil)
		parseMeminfo(m)
		parseNetDev(n, func(name []byte, rx, tx uint64) { _ = netVirtual(name) })
	})
	if allocs != 0 {
		t.Fatalf("los parsers del resumen asignan %v veces por tick", allocs)
	}
}

func TestClassifyCgroup(t *testing.T) {
	id := "4f3c2a1b0e9d8c7b6a5f4e3d2c1b0a9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b"
	cases := []struct{ path, cat, unit string }{
		{"/system.slice/docker-" + id + ".scope", "contenedores", ""},
		{"/system.slice/docker.service", "docker", "docker.service"},
		{"/system.slice/NetworkManager.service", "servicios", "NetworkManager.service"},
		{"/init.scope", "servicios", "init.scope"},
		{"/user.slice/user-1000.slice/user@1000.service/app.slice/app-touchkio-105905.scope", "sesiones", "app-touchkio.scope"},
		{"/user.slice/user-1000.slice/session-3.scope", "sesiones", "session.scope"},
		{"/", "servicios", ""},
	}
	for _, c := range cases {
		if cat, unit := classifyCgroup(c.path); cat != c.cat || unit != c.unit {
			t.Errorf("%s -> %s %s, quería %s %s", c.path, cat, unit, c.cat, c.unit)
		}
	}
	if p := cgroupPath([]byte("12:cpu:/x\n0::/system.slice/ssh.service\n")); p != "/system.slice/ssh.service" {
		t.Errorf("cgroupPath = %q", p)
	}
}

func TestCountersTooSoon(t *testing.T) {
	var c counters
	t0 := time.Unix(1000, 0)
	c.update(t0, cpuTimes{idle: 100, total: 200}, 1000, 1000)
	cpu, rx, _ := c.update(t0.Add(10*time.Second), cpuTimes{idle: 150, total: 300}, 2000, 1000)
	if cpu != 50 || rx != 100 {
		t.Fatalf("cpu %v rx %v", cpu, rx)
	}
	// 1 ms después: repite, no calcula sobre un tick suelto
	cpu, rx, _ = c.update(t0.Add(10*time.Second+time.Millisecond), cpuTimes{idle: 150, total: 301}, 2010, 1000)
	if cpu != 50 || rx != 100 {
		t.Fatalf("muy seguido: cpu %v rx %v", cpu, rx)
	}
}
