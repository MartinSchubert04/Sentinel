// Package web embebe la UI compilada (web/dist, sale de `npm run build`).
package web

import "embed"

// Dist tiene la carpeta dist entera. Si la UI no se compiló, solo trae .gitkeep.
//
//go:embed all:dist
var Dist embed.FS
