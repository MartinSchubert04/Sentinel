// Sentinel: monitor de la infraestructura de la casa.
//
//	sentinel server   servidor con la UI (el server de la casa)
//	sentinel agent    agente liviano que empuja sus datos al server
//	sentinel version
package main

import (
	"fmt"
	"os"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(core.Version)
		return
	}
	fmt.Fprintln(os.Stderr, "uso: sentinel server|agent|version")
	os.Exit(2)
}
