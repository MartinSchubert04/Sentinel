package apps

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// memFS es un /proc y /sys en memoria.
type memFS struct {
	files map[string]string
	links map[string]string
}

func (m *memFS) ReadFile(n string) ([]byte, error) {
	if s, ok := m.files[n]; ok {
		return []byte(s), nil
	}
	return nil, fs.ErrNotExist
}

func (m *memFS) Readlink(n string) (string, error) {
	if s, ok := m.links[n]; ok {
		return s, nil
	}
	return "", fs.ErrNotExist
}

func (m *memFS) ReadDir(n string) ([]string, error) {
	seen := map[string]bool{}
	pre := strings.TrimSuffix(n, "/") + "/"
	add := func(k string) {
		if rest, ok := strings.CutPrefix(k, pre); ok {
			first, _, _ := strings.Cut(rest, "/")
			seen[first] = true
		}
	}
	for k := range m.files {
		add(k)
	}
	for k := range m.links {
		add(k)
	}
	if len(seen) == 0 {
		return nil, fs.ErrNotExist
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// testSelfPid hace de pid de Sentinel en los tests: no es ninguno de los de fakeProc.
const testSelfPid = 4242

const hostappID = "eee1000000000000000000000000000000000000000000000000000000000001"

// fakeProc arma un /proc con los procesos de los fixtures proc_net_tcp{,6}.
func fakeProc(t *testing.T) *memFS {
	m := &memFS{files: map[string]string{}, links: map[string]string{}}
	m.files["/proc/net/tcp"] = string(readFixture(t, "proc_net_tcp"))
	m.files["/proc/net/tcp6"] = string(readFixture(t, "proc_net_tcp6"))
	m.files["/proc/stat"] = "cpu  1 2 3\nbtime 1767225600\n"
	type p struct {
		pid     string
		comm    string
		cmdline string
		cgroup  string
		inodes  []string
	}
	procs := []p{
		{"501", "hostapp", "hostapp", "/system.slice/docker-" + hostappID + ".scope", []string{"1001", "1006"}},
		{"1163", "glances", "/home/u/.local/share/pipx/venvs/glances/bin/python\x00/home/u/.local/bin/glances\x00-w", "/system.slice/glances.service", []string{"1002"}},
		{"4620", "meter", "/opt/meter/meter\x00-dir\x00/opt/meter", "/system.slice/meter.service", []string{"1003"}},
		{"1022", "sshd", "sshd: /usr/sbin/sshd -D", "/system.slice/ssh.service", []string{"1004"}},
		{"6000", "docker-proxy", "/usr/bin/docker-proxy\x00-proto\x00tcp", "/system.slice/docker.service", []string{"1005"}},
		{"899", "python", ".venv/bin/python\x00-m\x00weatherdash.web.server", "/system.slice/cron.service", []string{"1007"}},
		{"3262", "iperf3", "/usr/bin/iperf3\x00--server", "/system.slice/iperf3.service", []string{"2001"}},
		{"1001", "coolercontrold", "/usr/bin/coolercontrold", "/system.slice/coolercontrold.service", []string{"2002"}},
		{"77", "bash", "bash", "/user.slice/user-1000.slice/session-1.scope", nil},
	}
	for _, x := range procs {
		if x.pid == strconv.Itoa(testSelfPid) {
			t.Fatalf("testSelfPid (%d) no puede ser un proceso de fakeProc", testSelfPid)
		}
		d := "/proc/" + x.pid
		m.files[d+"/comm"] = x.comm + "\n"
		m.files[d+"/cmdline"] = x.cmdline + "\x00"
		m.files[d+"/cgroup"] = "0::" + x.cgroup + "\n"
		// campo 22 (starttime) = 360000 ticks = 1 h después del boot
		m.files[d+"/stat"] = x.pid + " (" + x.comm + ") S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 360000 0 0"
		m.links[d+"/fd/0"] = "/dev/null"
		for i, ino := range x.inodes {
			m.links[d+"/fd/"+string(rune('3'+i))] = "socket:[" + ino + "]"
		}
	}
	// cgroups para medir CPU y RAM
	m.files["/sys/fs/cgroup/system.slice/glances.service/cpu.stat"] = "usage_usec 1000000\nuser_usec 900000\n"
	m.files["/sys/fs/cgroup/system.slice/glances.service/memory.current"] = "52428800\n"
	m.files["/sys/fs/cgroup/system.slice/docker-"+hostappID+".scope/cpu.stat"] = "usage_usec 5000\n"
	m.files["/sys/fs/cgroup/system.slice/docker-"+hostappID+".scope/memory.current"] = "1048576\n"
	return m
}

func testScanner(t *testing.T) *scanner {
	return &scanner{fs: fakeProc(t), procRoot: "/proc", cgRoot: "/sys/fs/cgroup", clkTck: 100}
}

// fixtureContainers arma los contenedores de docker_list.json + docker_inspect.json.
func fixtureContainers(t *testing.T) []container {
	var list []dockerListItem
	if err := json.Unmarshal(readFixture(t, "docker_list.json"), &list); err != nil {
		t.Fatal(err)
	}
	var ins map[string]dockerInspect
	if err := json.Unmarshal(readFixture(t, "docker_inspect.json"), &ins); err != nil {
		t.Fatal(err)
	}
	var out []container
	for _, it := range list {
		in := ins[it.ID]
		out = append(out, mergeContainer(it, &in))
	}
	return out
}

func fixtureTS(t *testing.T) tsInfo {
	return parseTailscale(readFixture(t, "tailscale_status.json"), readFixture(t, "tailscale_serve.json"))
}

// fakeProbe: qué contesta cada dirección local en los fixtures.
func fakeProbe(favBase string) func(context.Context, string) probeResult {
	return func(_ context.Context, addr string) probeResult {
		page := func(title string) probeResult {
			return probeResult{HTTP: true, HTML: true, Title: title, Favicon: favBase + "/favicon.ico"}
		}
		switch addr {
		case "127.0.0.1:7820":
			return probeResult{HTTP: true, HTML: true, Title: "Media", Favicon: favBase + "/fav.png"}
		case "127.0.0.1:8123":
			return page("Home Assistant")
		case "127.0.0.1:8090":
			return page("Beszel")
		case "127.0.0.1:8080":
			return page("Dozzle")
		case "127.0.0.1:7720":
			return page("Notes")
		case "127.0.0.1:7700":
			return page("Hostapp")
		case "127.0.0.1:61208":
			return page("Glances")
		case "127.0.0.1:8787":
			return probeResult{HTTP: true} // API JSON
		case "[::1]:11987":
			return page("CoolerControl")
		}
		return probeResult{} // 1883, 5201, 8788...: no es HTTP
	}
}
