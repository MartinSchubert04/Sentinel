package security

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// dangerousCaps: capabilities que dan casi lo mismo que root en el equipo.
var dangerousCaps = []string{"ALL", "SYS_ADMIN", "NET_ADMIN", "SYS_PTRACE", "SYS_MODULE", "DAC_READ_SEARCH", "SYS_RAWIO", "BPF", "DAC_OVERRIDE", "SYS_BOOT"}

// sensitiveImages: palabras en el nombre de la imagen de bases de datos y paneles de admin.
var sensitiveImages = []struct{ key, what string }{
	{"postgres", "PostgreSQL"}, {"mysql", "MySQL"}, {"mariadb", "MariaDB"}, {"redis", "Redis"}, {"valkey", "Valkey"},
	{"mongo-express", "mongo-express (admin de MongoDB)"}, {"mongo", "MongoDB"}, {"influxdb", "InfluxDB"}, {"elasticsearch", "Elasticsearch"},
	{"couchdb", "CouchDB"}, {"memcached", "Memcached"}, {"phpmyadmin", "phpMyAdmin"}, {"adminer", "Adminer"},
	{"pgadmin", "pgAdmin"}, {"portainer", "Portainer"}, {"rabbitmq", "RabbitMQ"}, {"webmin", "Webmin"}, {"kibana", "Kibana"},
}

// sensitivePorts: puertos de adentro del container que son de bases de datos o paneles de admin.
var sensitivePorts = map[int]string{
	3306: "MySQL/MariaDB", 5432: "PostgreSQL", 6379: "Redis", 27017: "MongoDB", 9200: "Elasticsearch", 5984: "CouchDB",
	11211: "Memcached", 8086: "InfluxDB", 1433: "SQL Server", 15672: "RabbitMQ (admin)", 9443: "Portainer", 2375: "API de Docker",
	10000: "Webmin", 5601: "Kibana",
}

func isSocketProxy(image string) bool {
	i := strings.ToLower(image)
	return strings.Contains(i, "socket-proxy") || strings.Contains(i, "socketproxy") || strings.Contains(i, "dockerproxy")
}

func isRoot(user string) bool {
	u, _, _ := strings.Cut(user, ":")
	return u == "" || u == "0" || u == "root"
}

// imageTag devuelve el tag de una imagen ("latest" si no tiene).
func imageTag(image string) string {
	if i := strings.Index(image, "@"); i >= 0 {
		return "digest"
	}
	last := image[strings.LastIndex(image, "/")+1:]
	if _, tag, ok := strings.Cut(last, ":"); ok {
		return tag
	}
	return "latest"
}

func allIfaces(ip string) bool { return ip == "" || ip == "0.0.0.0" || ip == "::" }

// dockerRuns analiza los containers de un host.
func dockerRuns(c hostCtx, d *core.DockerFacts, f *core.SecurityFacts) []*run {
	nr := func(check string) *run { return newRun(check, catDocker, c.host) }
	link := "#/apps"
	if c.host != "server" {
		link = c.link
	}
	priv, sock, netr, root, imgs, health, ports := nr("docker_privileged"), nr("docker_sock"), nr("docker_net"),
		nr("docker_root"), nr("docker_images"), nr("docker_health"), nr("docker_ports")
	running := 0
	var roots, noRestart, published []string
	maxAge := c.imageMaxAge
	ufw := f != nil && f.Firewall != nil && f.Firewall.Tool == "ufw"
	for _, ct := range d.Containers {
		on := ct.State == "running"
		if on {
			running++
		}
		name := ct.Name
		if ct.Privileged {
			priv.add(sevWarn, name, "Container privileged: "+name,
				name+" corre con --privileged: ve todos los dispositivos y puede salir del container. Es casi lo mismo que darle root en el equipo.",
				"Sacale privileged: true y dale solo los dispositivos o capabilities que necesita (devices:, cap_add:).",
				"docker inspect -f '{{.HostConfig.Privileged}}' "+name, link)
		}
		if ct.DockerSock && !isSocketProxy(ct.Image) {
			ro := ""
			if ct.SockRO {
				ro = " Montarlo :ro no alcanza: la API sigue permitiendo todo."
			}
			sock.add(sevWarn, name, "docker.sock montado en "+name,
				name+" monta /var/run/docker.sock: quien controle el container controla Docker y es root en el equipo."+ro,
				"Si solo necesita leer (listar containers, eventos), poné un socket-proxy delante que deje pasar solo esos pedidos (por ejemplo tecnativa/docker-socket-proxy con CONTAINERS=1) y apuntá el container a él con DOCKER_HOST.",
				"docker inspect -f '{{range .Mounts}}{{.Source}} {{end}}' "+name, link)
		}
		if ct.NetworkMode == "host" {
			netr.add(sevInfo, name+"/host", "Red host: "+name,
				name+" usa network_mode: host: comparte la red del equipo y todo lo que abre escucha en todas las interfaces, sin pasar por los puertos publicados.",
				"Si no lo necesita (descubrimiento por mDNS o DHCP, por ejemplo), pasalo a una red de Docker y publicá solo los puertos que hacen falta.", "", link)
		}
		var caps []string
		for _, cp := range ct.CapAdd {
			if slices.Contains(dangerousCaps, cp) {
				caps = append(caps, cp)
			}
		}
		if len(caps) > 0 {
			netr.add(sevWarn, name+"/caps", "Capabilities peligrosas en "+name,
				name+" tiene cap_add: "+strings.Join(caps, ", ")+". Esas capabilities dan casi lo mismo que root en el equipo.",
				"Sacá las que no necesite de cap_add en el compose.", "docker inspect -f '{{.HostConfig.CapAdd}}' "+name, link)
		}
		if on && isRoot(ct.User) {
			roots = append(roots, name)
		}
		if tag := imageTag(ct.Image); (tag == "latest") && ct.ImageCreated > 0 && maxAge > 0 {
			days := int(c.now.Unix()-ct.ImageCreated) / 86400
			if days > maxAge {
				sev := sevInfo
				if days > 4*maxAge {
					sev = sevWarn
				}
				imgs.add(sev, name, fmt.Sprintf("Imagen :latest de %d días: %s", days, name),
					fmt.Sprintf("%s usa %s y la imagen local es de hace %d días: con :latest la idea es seguir las versiones nuevas, pero no se está bajando.", name, ct.Image, days),
					"Bajá la imagen nueva y recreá el container (o fijá una versión y actualizala a mano).",
					composeCmd(ct, "docker compose pull && docker compose up -d"), link)
			}
		}
		if on && (ct.Restart == "" || ct.Restart == "no") {
			noRestart = append(noRestart, name)
		}
		if on && ct.Health == "unhealthy" {
			health.add(sevWarn, name+"/health", "Container unhealthy: "+name,
				"El healthcheck de "+name+" falla.",
				"Mirá sus logs para ver por qué.", "docker logs --tail 50 "+name, "#/logs?q="+url.QueryEscape("unit:"+name))
		}
		for _, p := range ct.Ports {
			if !allIfaces(p.IP) {
				continue
			}
			key := p.Proto + "/" + strconv.Itoa(p.Port)
			published = append(published, fmt.Sprintf("%s → %s", key, name))
			what := sensitivePorts[p.Private]
			for _, si := range sensitiveImages {
				if what == "" && strings.Contains(strings.ToLower(ct.Image), si.key) {
					what = si.what
				}
			}
			if what == "" {
				continue
			}
			sev := sevWarn
			if p.Private == 2375 {
				sev = sevCrit
			}
			bypass := ""
			if ufw {
				bypass = " Ojo: Docker publica los puertos por iptables y se saltea ufw."
			}
			ports.add(sev, name+"/"+key, fmt.Sprintf("%s publicado en todas las interfaces (%s)", what, key),
				fmt.Sprintf("%s (%s) publica el puerto %d en 0.0.0.0: cualquiera de la red llega a %s.%s", name, ct.Image, p.Port, what, bypass),
				"Si solo lo usan otros containers, sacá el ports: (se hablan por la red de Docker). Si lo usás desde el equipo, publicalo solo en localhost.",
				fmt.Sprintf("# en el compose de %s:\nports:\n  - \"127.0.0.1:%d:%d\"", name, p.Port, p.Private), link)
		}
	}
	if len(roots) > 0 {
		root.add(sevInfo, "", plural(len(roots), "container corre como root", "containers corren como root"),
			"Corren como root adentro del container: "+listMax(roots, 20)+". Si alguien se mete en uno, le queda más fácil salir al equipo.",
			"Donde la imagen lo permita, poné user: \"1000:1000\" (o el usuario que documente la imagen) en el compose.", "", link)
	}
	if len(noRestart) > 0 {
		health.add(sevInfo, "restart", plural(len(noRestart), "container sin restart policy", "containers sin restart policy"),
			"No vuelven solos después de un reinicio del equipo o de Docker: "+listMax(noRestart, 20)+".",
			"Poné restart: unless-stopped en el compose.", "docker update --restart unless-stopped "+strings.Join(noRestart, " "), link)
	}
	if len(published) > 0 {
		ports.Note = plural(len(published), "puerto publicado", "puertos publicados") + " en todas las interfaces: " + listMax(published, 30)
	} else {
		ports.Note = "ningún puerto publicado en todas las interfaces"
	}
	root.Note = fmt.Sprintf("%d de %d corriendo", len(roots), running)
	for _, r := range []*run{priv, sock, netr, imgs} {
		r.Note = plural(len(d.Containers), "container revisado", "containers revisados")
	}
	return []*run{priv, sock, netr, root, imgs, health, ports}
}

func composeCmd(ct core.DockerContainer, cmd string) string {
	if ct.WorkingDir != "" {
		return "cd " + shellQuote(ct.WorkingDir) + " && " + cmd
	}
	return cmd
}

func listMax(xs []string, n int) string {
	if len(xs) <= n {
		return strings.Join(xs, ", ")
	}
	return strings.Join(xs[:n], ", ") + fmt.Sprintf(" y %d más", len(xs)-n)
}
