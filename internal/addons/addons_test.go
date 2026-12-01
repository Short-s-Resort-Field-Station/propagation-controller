package addons

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

var routes = []string{
	"/api/v1/health", "/api/v1/addons", "/api/v1/addons/{name}/events",
	"/api/v1/relays/{channel}", "/api/v1/batches/{id}/log", "/assets/*",
}

func vision() Addon {
	return Addon{Name: "vision", Title: "Cameras", Prefix: "/api/v1/vision",
		Upstream: "http://127.0.0.1:8091", Tab: "/api/v1/vision/ui/tab.js"}
}

func TestValidateAcceptsTheContractExample(t *testing.T) {
	ok, rejected := Validate([]Addon{vision()}, routes)
	if len(rejected) != 0 || len(ok) != 1 {
		t.Fatalf("accepted %v, rejected %v", ok, rejected)
	}
	if ok[0].Target.String() != "http://127.0.0.1:8091" {
		t.Errorf("target = %s", ok[0].Target)
	}
}

func TestValidateRejects(t *testing.T) {
	with := func(f func(*Addon)) Addon { a := vision(); f(&a); return a }
	cases := map[string]Addon{
		"bad name":            with(func(a *Addon) { a.Name = "Vision" }),
		"name too long":       with(func(a *Addon) { a.Name = "v" + strings.Repeat("x", 32) }),
		"prefix outside api":  with(func(a *Addon) { a.Prefix = "/vision" }),
		"bare api prefix":     with(func(a *Addon) { a.Prefix = "/api/v1/" }),
		"trailing slash":      with(func(a *Addon) { a.Prefix = "/api/v1/vision/" }),
		"dot segment":         with(func(a *Addon) { a.Prefix = "/api/v1/../x" }),
		"exact route":         with(func(a *Addon) { a.Prefix = "/api/v1/health" }),
		"under a route":       with(func(a *Addon) { a.Prefix = "/api/v1/relays/7" }),
		"over a route":        with(func(a *Addon) { a.Prefix = "/api/v1/batches" }),
		"the addons list":     with(func(a *Addon) { a.Prefix = "/api/v1/addons" }),
		"https upstream":      with(func(a *Addon) { a.Upstream = "https://127.0.0.1:8091" }),
		"lan upstream":        with(func(a *Addon) { a.Upstream = "http://192.168.1.119:8091" }),
		"named upstream":      with(func(a *Addon) { a.Upstream = "http://example.com:8091" }),
		"upstream with path":  with(func(a *Addon) { a.Upstream = "http://127.0.0.1:8091/x" }),
		"upstream with creds": with(func(a *Addon) { a.Upstream = "http://u:p@127.0.0.1:8091" }),
		"tab outside prefix":  with(func(a *Addon) { a.Tab = "/api/v1/other/tab.js" }),
	}
	for name, a := range cases {
		if ok, rejected := Validate([]Addon{a}, routes); len(ok) != 0 || len(rejected) != 1 {
			t.Errorf("%s: accepted (%v)", name, ok)
		}
	}
}

func TestValidateAllowsLocalhostAndIPv6Loopback(t *testing.T) {
	for _, u := range []string{"http://localhost:8091", "http://[::1]:8091", "http://127.0.0.1:8091/"} {
		a := vision()
		a.Upstream = u
		if ok, rj := Validate([]Addon{a}, routes); len(ok) != 1 {
			t.Errorf("%s rejected: %v", u, rj)
		}
	}
}

// A later add-on that clashes with an earlier one is refused; the earlier
// one keeps running.
func TestValidateBetweenAddons(t *testing.T) {
	dup := vision()
	dup.Prefix = "/api/v1/other"
	under := vision()
	under.Name = "vision-two"
	under.Prefix = "/api/v1/vision/two"
	ok, rejected := Validate([]Addon{vision(), dup, under}, routes)
	if len(ok) != 1 || ok[0].Name != "vision" || len(rejected) != 2 {
		t.Fatalf("accepted %v, rejected %v", ok, rejected)
	}
}

func TestTitleDefaultsToName(t *testing.T) {
	a := vision()
	a.Title = ""
	ok, _ := Validate([]Addon{a}, routes)
	if len(ok) != 1 || ok[0].Title != "vision" {
		t.Fatalf("got %+v", ok)
	}
}

type recorder struct {
	mu   sync.Mutex
	msgs []string
}

func (r *recorder) Warn(eventType, message, _ string, _ map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, eventType+": "+message)
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReloadAndLookups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "addons.json")
	ev := &recorder{}
	r := New(Options{Path: path, Routes: routes, Events: ev, Log: zerolog.Nop()})

	// No file: no add-ons, no error.
	if err := r.Reload(); err != nil || len(r.Entries()) != 0 {
		t.Fatalf("missing file: %v %v", err, r.Entries())
	}
	write(t, path, `{"addons":[
		{"name":"vision","title":"Cameras","prefix":"/api/v1/vision","upstream":"http://127.0.0.1:8091","tab":"/api/v1/vision/ui/tab.js"},
		{"name":"bad","title":"Bad","prefix":"/api/v1/health","upstream":"http://127.0.0.1:8092"}]}`)
	if err := r.Reload(); err != nil {
		t.Fatal(err)
	}
	if got := r.Entries(); len(got) != 1 || got[0].Name != "vision" {
		t.Fatalf("entries = %v", got)
	}
	if len(ev.msgs) != 1 || !strings.HasPrefix(ev.msgs[0], EventRejected+": ") || !strings.Contains(ev.msgs[0], "overlaps") {
		t.Errorf("rejection events = %v", ev.msgs)
	}
	for path, want := range map[string]bool{
		"/api/v1/vision": true, "/api/v1/vision/": true, "/api/v1/vision/captures/7": true,
		"/api/v1/visionary": false, "/api/v1/health": false,
	} {
		if got := r.Match(path) != nil; got != want {
			t.Errorf("Match(%s) = %v", path, got)
		}
	}
	for typ, want := range map[string]bool{"vision": true, "vision_alert": true, "visionary": false, "relay_fault": false} {
		if got := r.Owner(typ) != nil; got != want {
			t.Errorf("Owner(%s) = %v", typ, got)
		}
	}
	if r.Get("vision") == nil || r.Get("bad") != nil {
		t.Error("Get")
	}

	// A broken file leaves no add-ons and reports the error.
	write(t, path, `{`)
	if err := r.Reload(); err == nil || len(r.Entries()) != 0 {
		t.Fatalf("broken file: %v %v", err, r.Entries())
	}
}

// Up means a 200 from <prefix>/health within the last 30 s.
func TestHealth(t *testing.T) {
	var mu sync.Mutex
	status := http.StatusOK
	var asked string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		asked = r.URL.Path
		w.WriteHeader(status)
	}))
	defer up.Close()
	path := filepath.Join(t.TempDir(), "addons.json")
	write(t, path, `{"addons":[{"name":"vision","title":"Cameras","prefix":"/api/v1/vision","upstream":"`+up.URL+`"}]}`)
	r := New(Options{Path: path, Routes: routes, Log: zerolog.Nop()})
	if err := r.Reload(); err != nil {
		t.Fatal(err)
	}
	if st := r.Statuses(); len(st) != 1 || st[0].Up {
		t.Fatalf("before any check: %+v", st)
	}
	r.CheckAll(context.Background())
	if st := r.Statuses(); !st[0].Up || st[0].Tab != "" || st[0].Title != "Cameras" {
		t.Fatalf("after a 200: %+v", st)
	}
	if asked != "/api/v1/vision/health" {
		t.Errorf("health path = %s", asked)
	}
	// A failing check does not clear a recent 200; time does.
	mu.Lock()
	status = http.StatusServiceUnavailable
	mu.Unlock()
	r.CheckAll(context.Background())
	if !r.Statuses()[0].Up {
		t.Error("one failed check inside the window should not mark it down")
	}
	r.now = func() time.Time { return time.Now().Add(UpWindow + time.Second) }
	if r.Statuses()[0].Up {
		t.Error("no 200 for 31 s should mark it down")
	}
	// A reload keeps the health of an unchanged entry.
	r.now = time.Now
	if err := r.Reload(); err != nil || !r.Statuses()[0].Up {
		t.Errorf("reload lost the health: %v %+v", err, r.Statuses())
	}
}

func TestNilRegistry(t *testing.T) {
	var r *Registry
	if r.Match("/api/v1/vision") != nil || r.Get("vision") != nil || r.Owner("vision_x") != nil ||
		len(r.Statuses()) != 0 || r.Reload() != nil || r.Path() != "" {
		t.Error("a nil registry has no add-ons")
	}
	r.Start(context.Background(), time.Second)
}
