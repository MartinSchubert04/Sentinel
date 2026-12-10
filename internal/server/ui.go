package server

import (
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/MartinSchubert04/sentinel/web"
)

const noUI = `<!doctype html><html lang="es"><meta charset="utf-8"><title>Sentinel</title>
<body style="font-family:system-ui;max-width:40rem;margin:4rem auto;padding:0 1rem">
<h1>Sentinel</h1><p>La UI no está compilada: este binario se armó sin <code>web/dist</code>.
Compilala con <code>cd web &amp;&amp; npm ci &amp;&amp; npm run build</code> y volvé a compilar Sentinel.
La API responde igual en <code>/api/</code>.</p></body></html>`

// uiHandler sirve la UI embebida. Cualquier ruta que no sea un archivo devuelve index.html
// (la UI resuelve sus rutas del lado del navegador).
func uiHandler() http.Handler {
	return uiFromFS(web.Dist)
}

func uiFromFS(fsys fs.FS) http.Handler {
	dist, err := fs.Sub(fsys, "dist")
	if err != nil {
		dist = fsys
	}
	index, _ := fs.ReadFile(dist, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeErr(w, http.StatusMethodNotAllowed, "solo GET")
			return
		}
		if index == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(noUI))
			return
		}
		p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if p != "" && p != "index.html" {
			if st, err := fs.Stat(dist, p); err == nil && !st.IsDir() {
				// Los archivos de Vite llevan hash en el nombre: se pueden cachear para siempre.
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				http.ServeFileFS(w, r, dist, p)
				return
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	})
}
