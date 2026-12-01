package api

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestServePage(t *testing.T) {
	dist := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>Unit</title>")}}
	w := httptest.NewRecorder()
	servePage(dist, "index.html")(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/html; charset=utf-8" ||
		w.Header().Get("Cache-Control") != "no-cache" || w.Body.String() != "<!doctype html><title>Unit</title>" {
		t.Fatalf("page: %d %v %q", w.Code, w.Header(), w.Body.String())
	}
	w = httptest.NewRecorder()
	servePage(dist, "touch.html")(w, httptest.NewRequest("GET", "/ui/touch", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing page: want 404, got %d", w.Code)
	}
}

// The page routes through the real router. Release builds embed the web
// bundle; a backend-only build (no `make web`) answers the pages with 503.
func TestUIRoutes(t *testing.T) {
	h := newRouter(Deps{})
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	_, statErr := fs.Stat(webdistFS, "webdist/index.html")
	built := statErr == nil

	for page, file := range map[string]string{"/": "index.html", "/ui/touch": "touch.html"} {
		w := get(page)
		if !built {
			if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "make web") {
				t.Errorf("%s without a web build: want 503 naming make web, got %d %q", page, w.Code, w.Body.String())
			}
			continue
		}
		want, err := fs.ReadFile(webdistFS, "webdist/"+file)
		if err != nil {
			t.Fatalf("read embedded %s: %v", file, err)
		}
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/html; charset=utf-8" ||
			w.Header().Get("Cache-Control") != "no-cache" || w.Body.String() != string(want) {
			t.Errorf("%s: %d %v (body matches embedded %s: %v)", page, w.Code, w.Header(), file, w.Body.String() == string(want))
		}
	}
	if !built {
		return
	}
	// The installable-app files are served uncached so a deploy takes.
	if w := get("/manifest.json"); w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("manifest: %d %v", w.Code, w.Header())
	}
	if w := get("/assets/definitely-not-here.js"); w.Code != http.StatusNotFound {
		t.Errorf("missing asset: want 404, got %d", w.Code)
	}

	// The public prefix serves the same page, and the bare page URLs
	// redirect to it.
	pub := NewRouter(Deps{})
	w := httptest.NewRecorder()
	pub.ServeHTTP(w, httptest.NewRequest("GET", PublicPrefix+"/", nil))
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("prefixed page: %d", w.Code)
	}
	w = httptest.NewRecorder()
	pub.ServeHTTP(w, httptest.NewRequest("GET", "/ui/touch", nil))
	if w.Code != http.StatusFound || w.Header().Get("Location") != PublicPrefix+"/ui/touch" {
		t.Errorf("bare /ui/touch: want 302 to the prefix, got %d %q", w.Code, w.Header().Get("Location"))
	}
}
