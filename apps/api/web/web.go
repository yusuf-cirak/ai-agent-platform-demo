// Package web holds the embedded static viewer UI.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

// FS holds the legacy static HTML viewer pages, served at the site root
// (e.g. /agents.html). Unchanged by the cockpit move.
//
//go:embed *.html
var FS embed.FS

// cockpitFS holds the built Vite/React cockpit SPA. The dist/ dir always
// contains at least dist/.gitkeep (committed) so this embed compiles on a
// fresh checkout before `pnpm build` fills it with the real app.
//
//go:embed all:cockpit/dist
var cockpitFS embed.FS

// Cockpit returns an http.Handler that serves the embedded cockpit SPA.
// Mount it at "/cockpit/": it strips that prefix, serves real static files,
// and falls back to index.html for any unknown path so client-side routes
// deep-link.
func Cockpit() http.Handler {
	sub, err := fs.Sub(cockpitFS, "cockpit/dist")
	if err != nil {
		panic(err) // embed path is a compile-time constant; can't fail at runtime
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.StripPrefix("/cockpit/", spaFallback(sub, fileServer))
}

// spaFallback serves the requested file if it exists in sub, otherwise serves
// index.html directly (SPA entry point) — without redirecting, so a deep link
// like /cockpit/fleet keeps its URL for client-side routing. (http.FileServer
// can't do this: it 301-redirects any *index.html request to ./, which would
// drop the client-side route.)
func spaFallback(sub fs.FS, fileServer http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name != "" {
			if _, err := fs.Stat(sub, name); err != nil {
				serveIndex(w, sub)
				return
			}
		}
		fileServer.ServeHTTP(w, r)
	})
}

// serveIndex writes the SPA shell (index.html) with a 200, no redirect.
func serveIndex(w http.ResponseWriter, sub fs.FS) {
	b, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		http.Error(w, "cockpit not built", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(b)
}
