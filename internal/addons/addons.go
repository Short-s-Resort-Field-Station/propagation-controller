// Package addons is the controller's list of add-ons: optional programs on
// the same box (the shelf cameras are the first) that the controller
// forwards one URL prefix to. The controller never imports add-on code; it
// knows an add-on only by its entry in addons.json. docs/ADDONS.md is the
// contract.
//
// The list is read at startup and again on SIGHUP. Each entry is checked:
// a bad name, a prefix outside /api/v1/ or overlapping a controller route or
// another add-on, or an upstream that is not a loopback http URL rejects
// that add-on (logged as addon_rejected) and leaves the others running.
// Every 15 s the registry asks each add-on for <prefix>/health; an add-on
// that answered 200 within the last 30 s is up.
package addons

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

// APIPrefix is where every add-on prefix must live.
const APIPrefix = "/api/v1/"

const (
	// CheckInterval is how often each add-on's health is asked for.
	CheckInterval = 15 * time.Second
	// UpWindow is how recent a 200 from <prefix>/health must be for the
	// add-on to count as up.
	UpWindow = 30 * time.Second
	// checkTimeout bounds one health request.
	checkTimeout = 5 * time.Second
	// EventRejected is the event logged when an add-on entry is refused.
	EventRejected = "addon_rejected"
)

// Addon is one entry of addons.json.
type Addon struct {
	Name     string `json:"name"`
	Title    string `json:"title"`
	Prefix   string `json:"prefix"`
	Upstream string `json:"upstream"`
	Tab      string `json:"tab,omitempty"`
}

// File is the shape of addons.json.
type File struct {
	Addons []Addon `json:"addons"`
}

// Entry is an accepted add-on with its parsed upstream.
type Entry struct {
	Addon
	Target *url.URL
}

// Status is what GET /api/v1/addons reports for one add-on.
type Status struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Prefix string `json:"prefix"`
	Tab    string `json:"tab"`
	Up     bool   `json:"up"`
}

// Events is where a rejected entry is recorded (the controller's event
// log). nil logs to the process log only.
type Events interface {
	Warn(eventType, message, actor string, details map[string]any)
}

// Options builds a Registry.
type Options struct {
	// Path is addons.json. A missing file means no add-ons.
	Path string
	// Routes are the controller's own route patterns ("/api/v1/relays/{channel}"),
	// which no add-on prefix may overlap.
	Routes []string
	Events Events
	Log    zerolog.Logger
	// Client asks for health; nil uses a plain client with a short timeout.
	Client *http.Client
}

// Registry is the current add-on list and their health. Safe for
// concurrent use; a nil *Registry has no add-ons.
type Registry struct {
	path   string
	routes []string
	events Events
	log    zerolog.Logger
	client *http.Client

	mu      sync.RWMutex
	entries []*Entry
	lastOK  map[string]time.Time // name+" "+upstream → last 200 from /health
	now     func() time.Time
}

// New builds a Registry. Call Reload to read the file.
func New(o Options) *Registry {
	c := o.Client
	if c == nil {
		c = &http.Client{Timeout: checkTimeout}
	}
	return &Registry{
		path: o.Path, routes: o.Routes, events: o.Events, client: c,
		log:    o.Log.With().Str("component", "addons").Logger(),
		lastOK: map[string]time.Time{},
		now:    time.Now,
	}
}

// Path is the addons.json this registry reads.
func (r *Registry) Path() string {
	if r == nil {
		return ""
	}
	return r.path
}

// Reload reads addons.json again and replaces the list. A file that cannot
// be read or parsed leaves no add-ons and returns the error; a missing file
// is no add-ons and no error. Entries that fail their checks are logged as
// addon_rejected and left out.
func (r *Registry) Reload() error {
	if r == nil {
		return nil
	}
	list, err := ReadFile(r.path)
	if err != nil {
		r.log.Error().Err(err).Str("path", r.path).Msg("addons file unreadable; no add-ons")
		r.set(nil)
		return err
	}
	accepted, rejected := Validate(list, r.routes)
	for _, rj := range rejected {
		r.reject(rj)
	}
	r.set(accepted)
	names := make([]string, 0, len(accepted))
	for _, e := range accepted {
		names = append(names, e.Name)
	}
	r.log.Info().Str("path", r.path).Strs("addons", names).Msg("add-ons loaded")
	return nil
}

func (r *Registry) reject(rj Rejection) {
	msg := fmt.Sprintf("add-on %q not started: %s", rj.Name, rj.Reason)
	if r.events != nil {
		r.events.Warn(EventRejected, msg, "system", map[string]any{"addon": rj.Name, "reason": rj.Reason})
		return
	}
	r.log.Warn().Str("addon", rj.Name).Str("reason", rj.Reason).Msg(EventRejected)
}

func (r *Registry) set(entries []*Entry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = entries
	keep := map[string]time.Time{}
	for _, e := range entries {
		if t, ok := r.lastOK[healthKey(e)]; ok {
			keep[healthKey(e)] = t
		}
	}
	r.lastOK = keep
}

func healthKey(e *Entry) string { return e.Name + " " + e.Upstream }

// Entries is the accepted add-ons, in file order.
func (r *Registry) Entries() []*Entry {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]*Entry(nil), r.entries...)
}

// Get is the accepted add-on with this name, or nil.
func (r *Registry) Get(name string) *Entry {
	for _, e := range r.Entries() {
		if e.Name == name {
			return e
		}
	}
	return nil
}

// Match is the add-on whose prefix covers path (the prefix itself or
// anything under it), or nil.
func (r *Registry) Match(path string) *Entry {
	for _, e := range r.Entries() {
		if path == e.Prefix || strings.HasPrefix(path, e.Prefix+"/") {
			return e
		}
	}
	return nil
}

// Owner is the add-on an event type belongs to (the type equals the name
// or starts with "<name>_"), or nil.
func (r *Registry) Owner(eventType string) *Entry {
	for _, e := range r.Entries() {
		if OwnsEventType(e.Name, eventType) {
			return e
		}
	}
	return nil
}

// OwnsEventType reports whether an add-on called name may write eventType.
func OwnsEventType(name, eventType string) bool {
	return eventType == name || strings.HasPrefix(eventType, name+"_")
}

// Up reports whether the add-on answered its health check within UpWindow.
func (r *Registry) Up(e *Entry) bool {
	if r == nil || e == nil {
		return false
	}
	r.mu.RLock()
	t, ok := r.lastOK[healthKey(e)]
	r.mu.RUnlock()
	return ok && r.now().Sub(t) <= UpWindow
}

// Statuses is the list GET /api/v1/addons serves.
func (r *Registry) Statuses() []Status {
	out := []Status{}
	for _, e := range r.Entries() {
		out = append(out, Status{Name: e.Name, Title: e.Title, Prefix: e.Prefix, Tab: e.Tab, Up: r.Up(e)})
	}
	return out
}

// Start checks every add-on now and then every interval until ctx ends.
// Returns at once.
func (r *Registry) Start(ctx context.Context, interval time.Duration) {
	if r == nil {
		return
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		r.CheckAll(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				r.CheckAll(ctx)
			}
		}
	}()
}

// CheckAll asks every add-on for <prefix>/health once, in parallel.
func (r *Registry) CheckAll(ctx context.Context) {
	var wg sync.WaitGroup
	for _, e := range r.Entries() {
		wg.Add(1)
		go func(e *Entry) {
			defer wg.Done()
			if r.check(ctx, e) {
				r.mu.Lock()
				r.lastOK[healthKey(e)] = r.now()
				r.mu.Unlock()
			}
		}(e)
	}
	wg.Wait()
}

func (r *Registry) check(ctx context.Context, e *Entry) bool {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	u := *e.Target
	u.Path = e.Prefix + "/health"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return false
	}
	resp, err := r.client.Do(req)
	if err != nil {
		r.log.Debug().Err(err).Str("addon", e.Name).Msg("health check failed")
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// ReadFile reads addons.json. A missing file is an empty list.
func ReadFile(path string) ([]Addon, error) {
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return f.Addons, nil
}

// Rejection is an entry Validate refused, and why.
type Rejection struct {
	Name   string
	Reason string
}

var (
	nameRE    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	segmentRE = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)
)

// Validate checks each entry against the contract and against the
// controller's routes and the entries before it. It returns the accepted
// entries in order and the refused ones.
func Validate(list []Addon, routes []string) ([]*Entry, []Rejection) {
	var out []*Entry
	var rejected []Rejection
	for _, a := range list {
		e, reason := check(a, routes, out)
		if reason != "" {
			rejected = append(rejected, Rejection{Name: a.Name, Reason: reason})
			continue
		}
		out = append(out, e)
	}
	return out, rejected
}

func check(a Addon, routes []string, before []*Entry) (*Entry, string) {
	if !nameRE.MatchString(a.Name) {
		return nil, "name must match [a-z][a-z0-9-]{0,31}"
	}
	for _, b := range before {
		if b.Name == a.Name {
			return nil, "name already used by another add-on"
		}
	}
	if a.Title == "" {
		a.Title = a.Name
	}
	if !strings.HasPrefix(a.Prefix, APIPrefix) {
		return nil, "prefix must begin with " + APIPrefix
	}
	segs := strings.Split(strings.TrimPrefix(a.Prefix, APIPrefix), "/")
	for _, s := range segs {
		if !segmentRE.MatchString(s) || s == "." || s == ".." {
			return nil, "prefix must be a plain path with no empty segments or trailing slash"
		}
	}
	for _, rt := range routes {
		// Only the API's own routes count: the dashboard's pages and assets
		// live outside /api/v1/.
		if strings.HasPrefix(rt, APIPrefix) && overlaps(a.Prefix, rt) {
			return nil, "prefix " + a.Prefix + " overlaps the controller route " + rt
		}
	}
	for _, b := range before {
		if overlaps(a.Prefix, b.Prefix) {
			return nil, "prefix " + a.Prefix + " overlaps add-on " + b.Name
		}
	}
	target, reason := loopbackHTTP(a.Upstream)
	if reason != "" {
		return nil, reason
	}
	if a.Tab != "" && !strings.HasPrefix(a.Tab, a.Prefix+"/") {
		return nil, "tab must be a path under the prefix"
	}
	return &Entry{Addon: a, Target: target}, ""
}

// loopbackHTTP parses an upstream and refuses anything but
// http://<loopback>[:port] with no path, query or credentials.
func loopbackHTTP(raw string) (*url.URL, string) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return nil, "upstream must be an http URL"
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, "upstream must be scheme, host and port only"
	}
	host := u.Hostname()
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return nil, "upstream must be a loopback address"
		}
	}
	u.Path = ""
	return u, ""
}

// overlaps reports whether a request path could match both patterns: one
// is a segment-wise prefix of the other, where a chi parameter ({id}) or a
// wildcard (*) segment matches any segment.
func overlaps(a, b string) bool {
	as := strings.Split(strings.Trim(a, "/"), "/")
	bs := strings.Split(strings.Trim(b, "/"), "/")
	n := len(as)
	if len(bs) < n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		if as[i] == "*" || bs[i] == "*" {
			return true
		}
		if wild(as[i]) || wild(bs[i]) {
			continue
		}
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

func wild(seg string) bool { return strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") }
