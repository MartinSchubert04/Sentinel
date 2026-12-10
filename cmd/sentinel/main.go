// Sentinel: monitor de la infraestructura de la casa.
//
//	sentinel server   servidor con la UI (el server de la casa)
//	sentinel agent    agente liviano que empuja sus datos al server
//	sentinel version
package main

import (
	"fmt"
	"os"

	"github.com/MartinSchubert04/sentinel/internal/agent"
	"github.com/MartinSchubert04/sentinel/internal/core"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version":
			fmt.Println(core.Version)
			return
		case "agent":
			if err := agent.Main(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "sentinel agent:", err)
				os.Exit(1)
			}
			return
		}
	}
	fmt.Fprintln(os.Stderr, "uso: sentinel server|agent|version")
	os.Exit(2)
}
