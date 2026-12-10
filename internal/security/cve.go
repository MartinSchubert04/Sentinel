package security

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// cveTool es el escáner de CVEs instalado ("" si no hay ninguno). Sentinel no lo instala.
func (m *Module) cveTool() string {
	for _, t := range []string{"trivy", "grype"} {
		if _, err := m.lookPath(t); err == nil {
			return t
		}
	}
	return ""
}

// cveToolRun: sin trivy ni grype, un hallazgo info que dice cómo instalarlo.
func (m *Module) cveToolRun() *run {
	r := newRun("cve_tool", catDocker, "server")
	if t := m.cveTool(); t != "" {
		r.Note = t + " instalado: los CVEs se buscan a pedido (Buscar CVEs)"
		return r
	}
	r.add(sevInfo, "", "No hay escáner de CVEs (trivy o grype)",
		"Para buscar vulnerabilidades conocidas (CVEs) en las imágenes de los containers, Sentinel usa trivy o grype si están instalados en el server. Sentinel no los instala.",
		"Instalá trivy desde su repositorio de apt (o grype con su script) y después usá \"Buscar CVEs\". La base de vulnerabilidades se guarda en la carpeta de datos de Sentinel.",
		"sudo apt install -y wget gnupg && wget -qO - https://aquasecurity.github.io/trivy-repo/deb/public.key | gpg --dearmor | sudo tee /usr/share/keyrings/trivy.gpg >/dev/null && echo \"deb [signed-by=/usr/share/keyrings/trivy.gpg] https://aquasecurity.github.io/trivy-repo/deb generic main\" | sudo tee /etc/apt/sources.list.d/trivy.list && sudo apt update && sudo apt install -y trivy",
		"")
	return r
}

// StartCVE pide la búsqueda de CVEs (POST /api/security/scan con cves).
func (m *Module) StartCVE() error {
	if m.cveTool() == "" {
		return errNoCVETool
	}
	m.mu.Lock()
	busy := m.cve.Running
	m.mu.Unlock()
	if busy {
		return nil
	}
	select {
	case m.cveCh <- struct{}{}:
	default:
	}
	return nil
}

var (
	errNoCVETool = &apiErr{503, "no hay trivy ni grype instalados en el server"}
	errNoNmap    = &apiErr{503, "el escaneo de puertos necesita nmap en el server y el módulo Red"}
)

// cveCounts es lo que encontró el escáner en una imagen.
type cveCounts struct {
	Critical, High int
	IDs            []string // las críticas primero, hasta 8
}

// cveScan escanea las imágenes de los containers que corren en el server, de a una.
func (m *Module) cveScan(ctx context.Context) {
	tool := m.cveTool()
	m.mu.Lock()
	if m.cve.Running || tool == "" {
		m.mu.Unlock()
		return
	}
	m.cve.Running, m.cve.Error = true, ""
	var images []string
	if m.server != nil && m.server.Docker != nil {
		for _, c := range m.server.Docker.Containers {
			if c.State == "running" && !slices.Contains(images, c.Image) {
				images = append(images, c.Image)
			}
		}
	}
	m.mu.Unlock()
	m.publish(true)
	sort.Strings(images)
	cache := filepath.Join(m.env.DataDir, "security", tool)
	_ = os.MkdirAll(cache, 0o750)
	r := newRun("docker_cves", catDocker, "server")
	var errs []string
	for _, img := range images {
		c, cancel := context.WithTimeout(ctx, 10*time.Minute)
		res, err := scanImage(c, tool, cache, img)
		cancel()
		if err != nil {
			errs = append(errs, img+": "+err.Error())
			continue
		}
		if res.Critical+res.High == 0 {
			continue
		}
		sev := sevWarn
		if res.Critical > 0 {
			sev = sevCrit
		}
		r.add(sev, img, fmt.Sprintf("%s: %d CVEs críticas, %d altas", img, res.Critical, res.High),
			fmt.Sprintf("%s encontró en la imagen %s %d vulnerabilidades críticas y %d altas con arreglo o sin él (%s).", tool, img, res.Critical, res.High, strings.Join(res.IDs, ", ")),
			"Bajá la versión nueva de la imagen y recreá el container; si no hay versión nueva, revisá si la vulnerabilidad aplica a cómo la usás.",
			"docker compose pull && docker compose up -d", "#/apps")
	}
	r.Note = fmt.Sprintf("%d imágenes revisadas con %s", len(images), tool)
	if len(errs) > 0 {
		r.Note += "; fallaron: " + strings.Join(errs, "; ")
		if len(errs) == len(images) {
			r.Result = resErr
		}
	}
	now := m.now()
	m.apply([]*run{r}, now, nil)
	m.mu.Lock()
	m.cve.Running, m.cve.LastAt = false, now.UnixMilli()
	if len(errs) > 0 {
		m.cve.Error = errs[0]
	}
	m.mu.Unlock()
	m.log("info", "búsqueda de CVEs", "herramienta", tool, "imagenes", len(images), "errores", len(errs))
	m.publish(true)
}

func scanImage(ctx context.Context, tool, cache, image string) (cveCounts, error) {
	var cmd *exec.Cmd
	if tool == "trivy" {
		cmd = exec.CommandContext(ctx, "trivy", "image", "--quiet", "--format", "json", "--scanners", "vuln",
			"--severity", "HIGH,CRITICAL", "--cache-dir", cache, image)
	} else {
		cmd = exec.CommandContext(ctx, "grype", image, "-o", "json", "-q")
		cmd.Env = append(os.Environ(), "GRYPE_DB_CACHE_DIR="+cache)
	}
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return cveCounts{}, fmt.Errorf("%v: %s", err, strings.TrimSpace(string(ee.Stderr[:min(len(ee.Stderr), 200)])))
		}
		return cveCounts{}, err
	}
	if tool == "trivy" {
		return parseTrivy(out)
	}
	return parseGrype(out)
}

// parseTrivy lee `trivy image --format json`.
func parseTrivy(b []byte) (cveCounts, error) {
	var doc struct {
		Results []struct {
			Vulnerabilities []struct {
				ID       string `json:"VulnerabilityID"`
				Severity string `json:"Severity"`
			} `json:"Vulnerabilities"`
		} `json:"Results"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return cveCounts{}, err
	}
	var c cveCounts
	seen := map[string]bool{}
	var crit, high []string
	for _, r := range doc.Results {
		for _, v := range r.Vulnerabilities {
			if seen[v.ID] {
				continue
			}
			seen[v.ID] = true
			switch strings.ToUpper(v.Severity) {
			case "CRITICAL":
				c.Critical++
				crit = append(crit, v.ID)
			case "HIGH":
				c.High++
				high = append(high, v.ID)
			}
		}
	}
	c.IDs = firstIDs(crit, high)
	return c, nil
}

// parseGrype lee `grype -o json`.
func parseGrype(b []byte) (cveCounts, error) {
	var doc struct {
		Matches []struct {
			Vulnerability struct {
				ID       string `json:"id"`
				Severity string `json:"severity"`
			} `json:"vulnerability"`
		} `json:"matches"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return cveCounts{}, err
	}
	var c cveCounts
	seen := map[string]bool{}
	var crit, high []string
	for _, mt := range doc.Matches {
		v := mt.Vulnerability
		if seen[v.ID] {
			continue
		}
		seen[v.ID] = true
		switch strings.ToLower(v.Severity) {
		case "critical":
			c.Critical++
			crit = append(crit, v.ID)
		case "high":
			c.High++
			high = append(high, v.ID)
		}
	}
	c.IDs = firstIDs(crit, high)
	return c, nil
}

func firstIDs(crit, high []string) []string {
	sort.Strings(crit)
	sort.Strings(high)
	all := append(crit, high...)
	if len(all) > 8 {
		all = all[:8]
	}
	return all
}
