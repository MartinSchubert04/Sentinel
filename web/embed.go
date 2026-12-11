// Package web embebe la UI compilada (web/dist, sale de `npm run build`) y el catálogo de
// traducciones de los textos del server, que usan la UI y el server (core.T).
package web

import "embed"

// Dist tiene la carpeta dist entera. Si la UI no se compiló, solo trae .gitkeep.
//
//go:embed all:dist
var Dist embed.FS

// APIEN traduce al inglés los textos que manda el server (ver core.SetCatalog).
//
//go:embed src/lib/i18n/api-en.json
var APIEN []byte
