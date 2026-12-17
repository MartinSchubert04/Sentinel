package apps

import (
	"context"
	"net"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// buildOpts son las reglas para armar la lista.
type buildOpts struct {
	exclude    map[string]bool // nombres de proceso o unidad que no son apps (sshd, tailscaled...)
	selfPid    int
	selfCgroup string // cgroup de Sentinel si corre como servicio: sus procesos no se listan
}

// iconCand es un candidato a logo, en orden de preferencia.
type iconCand struct {
	kind  string // slug (dashboard-icons) | url (imagen) | fav (favicon de la app)
	value string
}

// buildApps arma las apps a partir de los contenedores, los sockets en LISTEN y Tailscale.
// No prueba los puertos: eso lo hace resolveLinks.
func buildApps(conts []container, ls []listener, o buildOpts) []*App {
	// sockets de contenedores con red del host → a su contenedor; el resto, nativos
	byCont := map[string][]listener{}
	var native []listener
	for _, l := range ls {
		if l.Pid == o.selfPid || (o.selfCgroup != "" && l.Cgroup == o.selfCgroup) {
			continue
		}
		if o.excluded(&l.proc) {
			continue
		}
		if id := l.containerID(); id != "" {
			byCont[id] = append(byCont[id], l)
			continue
		}
		native = append(native, l)
	}

	var apps []*App
	apps = append(apps, buildDockerApps(conts, byCont)...)
	apps = append(apps, buildNativeApps(native)...)

	// ids únicos
	seen := map[string]int{}
	for _, a := range apps {
		if n := seen[a.ID]; n > 0 {
			seen[a.ID]++
			a.ID += "-" + strconv.Itoa(n+1)
		} else {
			seen[a.ID] = 1
		}
	}
	return apps
}

func (o *buildOpts) excluded(p *proc) bool {
	names := []string{strings.ToLower(p.Comm)}
	if len(p.Cmdline) > 0 {
		names = append(names, strings.ToLower(path.Base(p.Cmdline[0])))
	}
	if u := p.unit(); u != "" {
		names = append(names, strings.ToLower(strings.TrimSuffix(u, ".service")))
	}
	for _, n := range names {
		if o.exclude[n] {
			return true
		}
	}
	return false
}

// ---------- Docker ----------

func buildDockerApps(conts []container, hostSocks map[string][]listener) []*App {
	// puertos de cada contenedor: publicados + los de red del host
	ports := map[string][]portBind{}
	for i := range conts {
		c := &conts[i]
		ports[c.ID] = append(ports[c.ID], c.Ports...)
		for id, ls := range hostSocks {
			if strings.HasPrefix(c.ID, id) || strings.HasPrefix(id, c.ID) {
				for _, l := range ls {
					ports[c.ID] = append(ports[c.ID], portBind{IP: l.IP, Port: l.Port, Private: 0, Proto: "tcp"})
				}
			}
		}
	}

	// grupos: un proyecto de compose, o un contenedor suelto
	groups := map[string][]*container{}
	var keys []string
	for i := range conts {
		c := &conts[i]
		k := "c:" + c.Name
		if p := c.project(); p != "" {
			k = "p:" + p
		}
		if _, ok := groups[k]; !ok {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], c)
	}
	sort.Strings(keys)

	var apps []*App
	for _, k := range keys {
		g := groups[k]
		sort.Slice(g, func(i, j int) bool { return g[i].Name < g[j].Name })
		project := g[0].project()

		// cabezas: los que publican puertos (o escuchan con red del host); cada una es una app
		var heads, rest []*container
		for _, c := range g {
			if len(ports[c.ID]) > 0 {
				heads = append(heads, c)
			} else {
				rest = append(rest, c)
			}
		}
		if len(heads) == 0 {
			h := pickMain(g, project)
			heads = []*container{h}
			rest = rest[:0]
			for _, c := range g {
				if c != h {
					rest = append(rest, c)
				}
			}
		}
		members := map[*container][]*container{}
		for _, c := range rest {
			h := attachTo(c, heads, project)
			members[h] = append(members[h], c)
		}
		for _, h := range heads {
			apps = append(apps, dockerApp(h, members[h], ports, project, len(heads) == 1 && len(g) > 1))
		}
	}
	return apps
}

// pickMain elige el principal de un grupo sin puertos: el servicio que se llama como el
// proyecto, si no el primero que corre, si no el primero.
func pickMain(g []*container, project string) *container {
	for _, c := range g {
		if project != "" && norm(c.service()) == norm(project) {
			return c
		}
	}
	for _, c := range g {
		if c.State == "running" {
			return c
		}
	}
	return g[0]
}

// attachTo decide de qué cabeza es parte un contenedor sin puertos: la que depende de él
// (depends_on), la de nombre parecido (beszel → beszel-agent), la que se llama como el
// proyecto o la primera.
func attachTo(c *container, heads []*container, project string) *container {
	if len(heads) == 1 {
		return heads[0]
	}
	svc := c.service()
	for _, h := range heads {
		for _, d := range h.dependsOn() {
			if d == svc {
				return h
			}
		}
	}
	var best *container
	for _, h := range heads {
		hs := norm(h.service())
		if hs != "" && strings.HasPrefix(norm(svc), hs) && (best == nil || len(hs) > len(norm(best.service()))) {
			best = h
		}
	}
	if best != nil {
		return best
	}
	for _, h := range heads {
		if project != "" && norm(h.service()) == norm(project) {
			return h
		}
	}
	return heads[0]
}

func dockerApp(main *container, others []*container, ports map[string][]portBind, project string, projectName bool) *App {
	a := &App{Kind: "docker", Container: main.Name, Image: main.Image, Project: project}
	// id estable: proyecto + servicio, o el nombre del contenedor suelto
	switch {
	case project == "":
		a.ID = "docker-" + slugify(main.Name)
	case slugify(main.service()) == slugify(project):
		a.ID = "docker-" + slugify(project)
	default:
		a.ID = "docker-" + slugify(project) + "-" + slugify(main.service())
	}

	k, isKnown := lookupImage(main.Image)
	switch {
	case isKnown:
		a.Name = k.Name
	case projectName && project != "":
		a.Name = project
	default:
		a.Name = main.service()
	}
	if isKnown {
		a.Desc = k.Desc
		if k.Icon != "" {
			a.iconCands = append(a.iconCands, iconCand{"slug", k.Icon})
		}
	} else {
		a.Desc = shortDesc(main.Labels["org.opencontainers.image.description"])
	}

	all := append([]*container{main}, others...)
	sort.SliceStable(all[1:], func(i, j int) bool { return all[1+i].Name < all[1+j].Name })
	for _, c := range all {
		p := Part{Name: c.Name, Service: c.Labels["com.docker.compose.service"], Image: c.Image,
			State: c.appState(), Health: c.Health, Main: c == main, oneShot: c.oneShot()}
		if c.State == "running" && !c.StartedAt.IsZero() {
			p.Since = c.StartedAt.Unix()
		}
		if c.State == "running" {
			p.pid = c.Pid // el cgroup se resuelve al medir
		}
		a.Parts = append(a.Parts, p)
		addPorts(a, ports[c.ID], c.Name)
	}

	a.State = main.appState()
	if a.State == "running" {
		for _, p := range a.Parts[1:] {
			if p.State == "unhealthy" || p.State == "restarting" {
				a.State = p.State
				break
			}
		}
	}
	a.Since = a.Parts[0].Since
	return a
}

// ---------- Nativos ----------

func buildNativeApps(ls []listener) []*App {
	type grp struct {
		key, unit, name string
		ls              []listener
	}
	groups := map[string]*grp{}
	var keys []string
	for _, l := range ls {
		unit := l.unit()
		name := procDisplayName(l.Comm, l.Cmdline)
		key := "proc-" + slugify(name)
		if unit != "" {
			key = "svc-" + slugify(strings.TrimSuffix(unit, ".service"))
		}
		g, ok := groups[key]
		if !ok {
			g = &grp{key: key, unit: unit, name: name}
			groups[key] = g
			keys = append(keys, key)
		}
		g.ls = append(g.ls, l)
	}
	sort.Strings(keys)
	var apps []*App
	for _, key := range keys {
		g := groups[key]
		a := &App{ID: key, Kind: "process", Unit: g.unit, State: "running"}
		if g.unit != "" {
			a.Kind = "service"
		}
		var binds []portBind
		cgs := map[string]bool{}
		for _, l := range g.ls {
			binds = append(binds, portBind{IP: l.IP, Port: l.Port, Proto: "tcp"})
			if a.Pid == 0 || l.Pid < a.Pid {
				a.Pid = l.Pid
			}
			if !l.Start.IsZero() && (a.Since == 0 || l.Start.Unix() < a.Since) {
				a.Since = l.Start.Unix()
			}
			if l.Cgroup != "" && !cgs[l.Cgroup] {
				cgs[l.Cgroup] = true
				a.cgroups = append(a.cgroups, l.Cgroup)
			}
		}
		comm := g.ls[0].Comm
		if k, ok := lookupProc(comm, g.unit, g.name); ok {
			a.Name, a.Desc = k.Name, k.Desc
			if k.Icon != "" {
				a.iconCands = append(a.iconCands, iconCand{"slug", k.Icon})
			}
		} else if g.unit != "" {
			a.Name = strings.TrimSuffix(g.unit, ".service")
		} else {
			a.Name = g.name
		}
		addPorts(a, binds, "")
		apps = append(apps, a)
	}
	return apps
}

// ---------- Puertos y links ----------

// addPorts junta binds por (puerto, protocolo) y calcula el alcance.
func addPorts(a *App, binds []portBind, cont string) {
	for _, b := range binds {
		var p *Port
		for i := range a.Ports {
			if a.Ports[i].Port == b.Port && a.Ports[i].Proto == b.Proto {
				p = &a.Ports[i]
				break
			}
		}
		if p == nil {
			a.Ports = append(a.Ports, Port{Port: b.Port, Proto: b.Proto, Target: b.Private, Container: cont})
			p = &a.Ports[len(a.Ports)-1]
		}
		ip := b.IP
		if ip == "" {
			ip = "0.0.0.0"
		}
		if !containsStr(p.addrs, ip) {
			p.addrs = append(p.addrs, ip)
		}
	}
	for i := range a.Ports {
		a.Ports[i].Scope = scopeOf(a.Ports[i].addrs)
	}
	sort.SliceStable(a.Ports, func(i, j int) bool {
		if a.Ports[i].Port != a.Ports[j].Port {
			return a.Ports[i].Port < a.Ports[j].Port
		}
		return a.Ports[i].Proto < a.Ports[j].Proto
	})
}

func scopeOf(addrs []string) string {
	local := true
	for _, a := range addrs {
		if isWildcard(a) {
			return "all"
		}
		if ip := net.ParseIP(a); ip == nil || !ip.IsLoopback() {
			local = false
		}
	}
	if local {
		return "local"
	}
	return "ip"
}

func isWildcard(a string) bool { return a == "" || a == "0.0.0.0" || a == "::" || a == "*" }

// probeAddr elige dónde probar un puerto: loopback si se puede, si no la primera dirección.
func probeAddr(p *Port) string {
	port := strconv.Itoa(p.Port)
	v4, v6 := false, false
	for _, a := range p.addrs {
		ip := net.ParseIP(a)
		switch {
		case a == "0.0.0.0" || a == "" || (ip != nil && ip.Equal(net.IPv4(127, 0, 0, 1))):
			v4 = true
		case a == "::" || (ip != nil && ip.Equal(net.IPv6loopback)):
			v6 = true
		}
	}
	switch {
	case v4:
		return net.JoinHostPort("127.0.0.1", port)
	case v6:
		return net.JoinHostPort("::1", port)
	case len(p.addrs) > 0:
		return net.JoinHostPort(p.addrs[0], port)
	}
	return ""
}

// resolveLinks prueba los puertos TCP de las apps que corren (en paralelo, con cache) y
// elige el link de cada app: (a) https de tailscale serve, (b) TCP reenviado por tailscale
// serve, (c) http://<host>:<puerto> si escucha en todas las interfaces; si no, sin link.
func resolveLinks(ctx context.Context, apps []*App, ts tsInfo, linkHost string, probe func(context.Context, string) probeResult) {
	type job struct {
		a *App
		p *Port
	}
	var jobs []job
	for _, a := range apps {
		if a.State == "stopped" {
			continue
		}
		for i := range a.Ports {
			if a.Ports[i].Proto == "tcp" {
				jobs = append(jobs, job{a, &a.Ports[i]})
			}
		}
	}
	results := make([]probeResult, len(jobs))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, j := range jobs {
		addr := probeAddr(j.p)
		if addr == "" {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, addr string) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = probe(ctx, addr)
		}(i, addr)
	}
	wg.Wait()

	type best struct {
		score int
		url   string
		title string
		fav   string
	}
	bests := map[*App]*best{}
	for i, j := range jobs {
		r := results[i]
		p := j.p
		served := ts.Web[p.Port]
		p.Web = r.HTTP || served != ""
		p.TLS = r.TLS
		p.URL = portLink(p, ts, linkHost)
		if !p.Web {
			continue
		}
		j.a.Web = true
		// puntaje: tipo de link, si es una página, si es del contenedor principal, puerto bajo
		s := 0
		switch {
		case served != "":
			s = 3000
		case p.URL != "" && ts.TCP[p.Port].Port != 0:
			s = 2000
		case p.URL != "":
			s = 1000
		}
		if r.HTML {
			s += 200
		}
		if p.Container == "" || p.Container == j.a.Container {
			s += 100
		}
		s += 99 - min(p.Port/1000, 99)
		b := bests[j.a]
		switch {
		case b == nil:
			bests[j.a] = &best{score: s, url: p.URL, title: r.Title, fav: r.Favicon}
		case s > b.score:
			b.score, b.url = s, p.URL
			if r.Title != "" {
				b.title, b.fav = r.Title, r.Favicon
			}
		case b.title == "" && r.Title != "":
			b.title, b.fav = r.Title, r.Favicon
		}
	}
	for a, b := range bests {
		a.URL = b.url
		a.Title = b.title
		if b.fav != "" {
			a.iconCands = append(a.iconCands, iconCand{"fav", b.fav})
		}
	}
}

// portLink es el link por el tailnet para un puerto web, o "".
func portLink(p *Port, ts tsInfo, linkHost string) string {
	if u := ts.Web[p.Port]; u != "" {
		return u
	}
	if !p.Web {
		return ""
	}
	scheme := "http"
	if p.TLS {
		scheme = "https"
	}
	if f, ok := ts.TCP[p.Port]; ok && ts.DNSName != "" {
		host := ts.shortName()
		if f.TLS { // el certificado es para el nombre completo
			scheme, host = "https", ts.DNSName
		}
		return scheme + "://" + host + ":" + strconv.Itoa(f.Port)
	}
	reach := p.Scope == "all"
	for _, a := range p.addrs {
		if ts.hasIP(a) {
			reach = true
		}
	}
	if !reach || linkHost == "" {
		return ""
	}
	return scheme + "://" + linkHost + ":" + strconv.Itoa(p.Port)
}

// ---------- utilidades ----------

var reNonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	return strings.Trim(reNonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// norm compara nombres sin guiones ni mayúsculas ("home-assistant" == "homeassistant").
func norm(s string) string { return strings.ReplaceAll(slugify(s), "-", "") }

func containsStr(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

var reMDLink = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)

// shortDesc recorta la descripción OCI de una imagen a la primera frase y ≤ 5 palabras.
func shortDesc(s string) string {
	s = reMDLink.ReplaceAllString(strings.TrimSpace(s), "$1")
	if s == "" {
		return ""
	}
	s, _, _ = strings.Cut(s, "\n")
	for _, sep := range []string{". ", " - ", " — ", " (", ": ", "; ", ", "} {
		if i := strings.Index(s, sep); i > 0 {
			s = s[:i]
		}
	}
	w := strings.Fields(s)
	if len(w) > maxDescWords {
		w = w[:maxDescWords]
	}
	return strings.TrimRight(strings.Join(w, " "), ".,;:!-")
}

const maxDescWords = 5

func sinceToUptime(since int64, now time.Time) int64 {
	if since <= 0 {
		return 0
	}
	return max(0, now.Unix()-since)
}
