// Sentinel: monitor de la infraestructura de la casa.
//
//	sentinel server          servidor con la UI (el server de la casa)
//	sentinel agent           agente liviano que empuja sus datos al server
//	sentinel import-consumo  trae enchufes, settings e histórico de consumo-pc
//	sentinel version
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/MartinSchubert04/sentinel/internal/agent"
	"github.com/MartinSchubert04/sentinel/internal/alerts"
	"github.com/MartinSchubert04/sentinel/internal/apps"
	"github.com/MartinSchubert04/sentinel/internal/billing"
	"github.com/MartinSchubert04/sentinel/internal/core"
	"github.com/MartinSchubert04/sentinel/internal/home"
	"github.com/MartinSchubert04/sentinel/internal/hosts"
	"github.com/MartinSchubert04/sentinel/internal/logs"
	"github.com/MartinSchubert04/sentinel/internal/netmap"
	"github.com/MartinSchubert04/sentinel/internal/power"
	"github.com/MartinSchubert04/sentinel/internal/security"
	"github.com/MartinSchubert04/sentinel/internal/server"
	"github.com/MartinSchubert04/sentinel/internal/store"
)

// version se pisa al compilar con -ldflags "-X main.version=vX.Y.Z" (core.Version es constante).
var version = core.Version

// modules es la lista de módulos del server, en el orden en que aparecen en la UI.
var modules = []func(core.Env) core.Module{
	power.New,
	billing.New,
	hosts.New,
	home.New,
	netmap.New,
	apps.New,
	logs.New,
	security.New,
	alerts.New,
}

// runLocalAgent mide el server mismo en proceso y entra por hosts.Accept con id "server".
var runLocalAgent func(ctx context.Context, id string, push func(core.AgentPayload) core.AgentResponse) = agent.RunLocal

// agentMain es `sentinel agent`.
var agentMain func(args []string) error = agent.Main

const usage = `uso:
  sentinel server [--data DIR] [--listen IP:PUERTO,...]
  sentinel agent ...
  sentinel import-consumo --dir CARPETA_DE_CONSUMO_PC [--data DIR]
  sentinel version`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "version", "--version", "-v":
		fmt.Println(version)
	case "server":
		err = runServer(args)
	case "agent":
		if agentMain == nil {
			err = errors.New("el modo agente todavía no está en este binario")
		} else {
			err = agentMain(args)
		}
	case "import-consumo":
		err = importConsumo(args)
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sentinel:", err)
		os.Exit(1)
	}
}

func splitList(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

func runServer(args []string) error {
	fs := flag.NewFlagSet("server", flag.ExitOnError)
	data := fs.String("data", "/mnt/data/sentinel", "carpeta de datos (base, secrets.json)")
	listen := fs.String("listen", "127.0.0.1:8787", "direcciones ip:puerto separadas por coma; la primera es obligatoria")
	fs.Parse(args)

	srv, err := server.New(server.Config{DataDir: *data, Listen: splitList(*listen), Version: version})
	if err != nil {
		return err
	}
	defer srv.Close()
	env := srv.Env()
	mods := make([]core.Module, 0, len(modules))
	for _, newMod := range modules {
		mods = append(mods, newMod(env))
	}
	// El módulo que guarda los logs recibe lo que entra por Env.Ingest.
	for _, m := range mods {
		if l, ok := m.(interface{ Ingest([]core.LogLine) }); ok {
			srv.SetIngest(l.Ingest)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// El agente local entra por el mismo camino que los remotos.
	if runLocalAgent != nil {
		for _, m := range mods {
			if h, ok := m.(interface {
				Accept(core.AgentPayload) core.AgentResponse
			}); ok {
				go runLocalAgent(ctx, hosts.LocalID, h.Accept)
			}
		}
	}
	return srv.Run(ctx, mods)
}

func importConsumo(args []string) error {
	fs := flag.NewFlagSet("import-consumo", flag.ExitOnError)
	dir := fs.String("dir", "", "carpeta de consumo-pc (la que tiene config.json, tuya.json y data/consumo.db)")
	data := fs.String("data", "/mnt/data/sentinel", "carpeta de datos de Sentinel")
	host := fs.String("host", "server", "equipo de Sentinel al que pasa el histórico de CPU, RAM, GPU y red de esa PC")
	ramTotal := fs.Uint64("ram-total", 0, "RAM de esa PC en bytes, para pasar el % de RAM a bytes (por defecto, la de este equipo si --host es server)")
	onlyHost := fs.Bool("solo-equipo", false, "importar solo el histórico del equipo, sin enchufes ni settings (para la base de otra PC)")
	fs.Parse(args)
	if *dir == "" {
		return errors.New("falta --dir")
	}
	if *ramTotal == 0 && *host == "server" {
		*ramTotal = localMemTotal()
	}
	if err := os.MkdirAll(*data, 0o750); err != nil {
		return err
	}
	db, err := store.Open(filepath.Join(*data, "sentinel.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	st, err := server.OpenSettings(db, *data)
	if err != nil {
		return err
	}
	hrows, err := hosts.ImportConsumo(db, filepath.Join(*dir, "data", "consumo.db"), *host, *ramTotal)
	for _, k := range []string{"hosts_hour/" + *host, "hosts_minute/" + *host} {
		fmt.Printf("filas nuevas %s: %d\n", k, hrows[k])
	}
	if err != nil || *onlyHost {
		return err
	}
	stats, err := power.Import(db, st, *dir)
	fmt.Printf("enchufes: %s (%d claves guardadas en secrets.json)\n", strings.Join(stats.Plugs, ", "), stats.Keys)
	if len(stats.Settings) > 0 {
		fmt.Printf("settings: %s\n", strings.Join(stats.Settings, ", "))
	}
	keys := make([]string, 0, len(stats.Rows))
	for k := range stats.Rows {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Printf("filas nuevas %s: %d\n", k, stats.Rows[k])
	}
	if stats.ListenIPs > 0 {
		fmt.Printf("consumo-pc escuchaba en %d IP(s) más: agregalas a --listen (por ejemplo en /etc/default/sentinel)\n", stats.ListenIPs)
	}
	fmt.Println("Si Sentinel está corriendo, reinicialo para que tome los enchufes nuevos.")
	return err
}

// localMemTotal lee la RAM total de /proc/meminfo; 0 si no se puede (por ejemplo en Windows).
func localMemTotal() uint64 {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == "MemTotal:" {
			kb, _ := strconv.ParseUint(f[1], 10, 64)
			return kb * 1024
		}
	}
	return 0
}
