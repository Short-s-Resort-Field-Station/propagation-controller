package api

import (
	"embed"
	"io/fs"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// The production frontend (web/ Vite build, copied into webdist by `make
// web`) serves the two surfaces from the design handoff:
//
//	/         — Surface B, the paper control center
//	/ui/touch — Surface A · Round 2, the rack instrument face
//
// A backend-only build (`make build` without `make web`) has an empty
// webdist; it answers the page URLs with a 503 saying so. Release builds
// always run `make web` first.

//go:embed all:webdist
var webdistFS embed.FS

func (s *Server) uiRoutes(r chi.Router) {
	dist, err := fs.Sub(webdistFS, "webdist")
	hasDist := err == nil
	if hasDist {
		if _, err := fs.Stat(dist, "index.html"); err != nil {
			hasDist = false
		}
	}

	if hasDist {
		files := http.FileServer(http.FS(dist))
		r.Get("/", servePage(dist, "index.html"))
		r.Get("/ui/touch", servePage(dist, "touch.html"))
		r.Get("/assets/*", files.ServeHTTP)
		r.Get("/fonts/*", files.ServeHTTP)
		r.Get("/seal.png", files.ServeHTTP)
		// Installable dashboard (PWA): manifest, icons, worker.
		for _, f := range []string{"/manifest.json", "/sw.js", "/icon-192.png", "/icon-512.png", "/apple-touch-icon.png"} {
			r.Get(f, func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("Cache-Control", "no-cache")
				files.ServeHTTP(w, req)
			})
		}
		return
	}

	notBuilt := func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "frontend not built: run `make web`", http.StatusServiceUnavailable)
	}
	r.Get("/", notBuilt)
	r.Get("/ui/touch", notBuilt)
}

func servePage(dist fs.FS, name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := fs.ReadFile(dist, name)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// The kiosk runs for weeks; make sure a deploy's new asset hashes are
		// picked up on the next load rather than a heuristically cached page.
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(body)
	}
}
