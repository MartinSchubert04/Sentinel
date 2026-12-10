// probe corre una vuelta del descubrimiento de apps en esta máquina e imprime el
// resultado, sin base ni servidor. Sirve para probar el módulo contra un server real:
//
//	go run ./internal/apps/cmd/probe -data /tmp/datos [-json] [-all]
//
// Necesita root para ver los sockets de todos los procesos y el socket de Docker.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/apps"
	"github.com/MartinSchubert04/sentinel/internal/core"
)

func main() {
	data := flag.String("data", os.TempDir(), "carpeta de datos (los logos van a <data>/apps/icons)")
	asJSON := flag.Bool("json", false, "imprimir JSON en vez de una tabla")
	all := flag.Bool("all", true, "incluir ocultas, paradas y servicios sin web")
	flag.Parse()

	m := apps.New(core.Env{DataDir: *data, Log: stderrLog{}}).(*apps.Module)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	start := time.Now()
	m.Refresh(ctx)
	// segunda vuelta para tener CPU (necesita dos muestras)
	time.Sleep(2 * time.Second)
	m.Refresh(ctx)
	list := m.List(*all)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(list)
		return
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNOMBRE\tTIPO\tESTADO\tWEB\tLOGO\tDESC\tLINK\tPUERTOS\tPARTES\tCPU%\tRAM MB")
	web, link, icon, desc := 0, 0, 0, 0
	for _, a := range list {
		var ports, parts []string
		for _, p := range a.Ports {
			s := fmt.Sprintf("%d/%s:%s", p.Port, p.Proto, p.Scope)
			if p.Web {
				s += "*"
			}
			ports = append(ports, s)
		}
		for _, p := range a.Parts {
			parts = append(parts, p.Name+"("+p.State+")")
		}
		cpu, ram := "-", "-"
		if a.CPU != nil {
			cpu = fmt.Sprintf("%.1f", *a.CPU)
		}
		if a.RAM != nil {
			ram = fmt.Sprintf("%d", *a.RAM>>20)
		}
		hasIcon := a.Icon != nil
		if a.Web {
			web++
		}
		if a.URL != "" {
			link++
		}
		if hasIcon {
			icon++
		}
		if a.Desc != "" {
			desc++
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%v\t%v\t%s\t%s\t%s\t%s\t%s\t%s\n", a.ID, a.Name, a.Kind, a.State, a.Web, hasIcon,
			a.Desc, a.URL, strings.Join(ports, " "), strings.Join(parts, " "), cpu, ram)
	}
	tw.Flush()
	fmt.Printf("\n%d apps: %d web, %d con link, %d con logo, %d con descripción (%.1fs)\n",
		len(list), web, link, icon, desc, time.Since(start).Seconds())
}

type stderrLog struct{}

func (stderrLog) Log(level, module, msg string, kv ...any) {
	fmt.Fprintln(os.Stderr, append([]any{level, module, msg}, kv...)...)
}
