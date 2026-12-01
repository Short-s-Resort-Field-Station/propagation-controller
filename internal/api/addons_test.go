package api

import (
	"bufio"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"propagation-controller/internal/addons"
	"propagation-controller/internal/auth"
	"propagation-controller/internal/storage"
)

// echoed is what the fake add-on saw.
type echoed struct {
	Method string              `json:"method"`
	Path   string              `json:"path"`
	Query  string              `json:"query"`
	Body   string              `json:"body"`
	Header map[string][]string `json:"header"`
}

// echoAddon is a fake add-on that answers every request with what it saw.
func echoAddon(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(echoed{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(b), Header: r.Header})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func visionAt(upstream string) addons.Addon {
	return addons.Addon{Name: "vision", Title: "Cameras", Prefix: "/api/v1/vision", Upstream: upstream, Tab: "/api/v1/vision/ui/tab.js"}
}

func (e echoed) get(name string) string {
	if v := http.Header(e.Header).Values(name); len(v) > 0 {
		return strings.Join(v, ",")
	}
	return ""
}

func proxied(t *testing.T, f *fullServer, req *http.Request) echoed {
	t.Helper()
	w := serve(f.h, req)
	if w.Code != http.StatusOK {
		t.Fatalf("%s %s: %d %s", req.Method, req.URL, w.Code, w.Body.String())
	}
	var e echoed
	decode(t, w, &e)
	return e
}

func TestAddonProxyIdentity(t *testing.T) {
	f := newFullServer(t)
	f.setAddons(t, visionAt(echoAddon(t).URL))
	f.signIn(t, "steward-test", auth.RoleAdmin)
	grower := f.signIn(t, "grower-test", auth.RoleOperator)

	// A signed-in Grower on the internet, through cloudflared.
	req := httptestRequest("GET", "/api/v1/vision/captures?camera=shelf-2&limit=5", "127.0.0.1:4000")
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: grower})
	e := proxied(t, f, req)
	if e.Path != "/api/v1/vision/captures" || e.Query != "camera=shelf-2&limit=5" {
		t.Errorf("path/query = %s ? %s", e.Path, e.Query)
	}
	if e.get(HeaderUser) != "grower-test" || e.get(HeaderRole) != auth.RoleOperator {
		t.Errorf("identity = %q/%q", e.get(HeaderUser), e.get(HeaderRole))
	}
	if xff := e.get("X-Forwarded-For"); !strings.HasPrefix(xff, "198.51.100.7") || !strings.Contains(xff, "127.0.0.1") {
		t.Errorf("X-Forwarded-For = %q, want the chain plus this hop", xff)
	}
	if e.get("X-Forwarded-Proto") != "https" {
		t.Errorf("X-Forwarded-Proto = %q", e.get("X-Forwarded-Proto"))
	}

	// The Rack Console: loopback without forwarding headers is a Steward.
	e = proxied(t, f, httptestRequest("GET", "/api/v1/vision", rack))
	if e.get(HeaderUser) != "Rack Console" || e.get(HeaderRole) != auth.RoleAdmin {
		t.Errorf("rack identity = %q/%q", e.get(HeaderUser), e.get(HeaderRole))
	}
	if e.get("X-Forwarded-For") != "127.0.0.1" {
		t.Errorf("rack X-Forwarded-For = %q", e.get("X-Forwarded-For"))
	}

	// An anonymous visitor gets neither header.
	e = proxied(t, f, httptestRequest("GET", "/api/v1/vision", visitor))
	if e.get(HeaderUser) != "" || e.get(HeaderRole) != "" {
		t.Errorf("anonymous identity = %q/%q", e.get(HeaderUser), e.get(HeaderRole))
	}
}

func TestAddonProxyStripsSpoofedIdentity(t *testing.T) {
	f := newFullServer(t)
	f.setAddons(t, visionAt(echoAddon(t).URL))
	f.signIn(t, "steward-test", auth.RoleAdmin)
	grower := f.signIn(t, "grower-test", auth.RoleOperator)

	for _, c := range []struct {
		token          string
		wantUser, want string
	}{{"", "", ""}, {grower, "grower-test", auth.RoleOperator}} {
		req := httptestRequest("POST", "/api/v1/vision/capture-now", visitor)
		req.Header.Set(HeaderUser, "Rack Console")
		req.Header.Add(HeaderUser, "steward-test")
		req.Header.Set(HeaderRole, auth.RoleAdmin)
		req.Header.Set(HeaderScreen, "touch")
		if c.token != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: c.token})
		}
		e := proxied(t, f, req)
		if e.get(HeaderUser) != c.wantUser || e.get(HeaderRole) != c.want || e.get(HeaderScreen) != "" {
			t.Errorf("token %v: forwarded %q/%q/%q", c.token != "", e.get(HeaderUser), e.get(HeaderRole), e.get(HeaderScreen))
		}
	}
}

// The add-on's own credentials, cookies, the body and its type pass
// untouched, and no controller role gate stands in the way: a camera box
// posts with its token and no session.
func TestAddonProxyPassesThrough(t *testing.T) {
	f := newFullServer(t)
	f.setAddons(t, visionAt(echoAddon(t).URL))
	req := httptest.NewRequest("PUT", "/api/v1/vision/live/shelf-2", strings.NewReader("frame-bytes"))
	req.RemoteAddr = "192.168.1.119:5555"
	req.Header.Set("Authorization", "Bearer box-token")
	req.Header.Set("Content-Type", "image/jpeg")
	req.AddCookie(&http.Cookie{Name: "pref", Value: "x"})
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "not-a-session"})
	e := proxied(t, f, req)
	if e.Method != "PUT" || e.Body != "frame-bytes" || e.get("Content-Type") != "image/jpeg" {
		t.Errorf("method/body/type = %s %q %q", e.Method, e.Body, e.get("Content-Type"))
	}
	if e.get("Authorization") != "Bearer box-token" {
		t.Errorf("Authorization = %q", e.get("Authorization"))
	}
	if c := e.get("Cookie"); !strings.Contains(c, "pref=x") || !strings.Contains(c, sessionCookie+"=not-a-session") {
		t.Errorf("Cookie = %q", c)
	}
	if e.get(HeaderUser) != "" {
		t.Errorf("a bad session must not be an identity: %q", e.get(HeaderUser))
	}
}

// Under the public /propagate prefix the add-on still sees /api/v1/....
func TestAddonProxyUnderPublicPrefix(t *testing.T) {
	f := newFullServer(t)
	f.setAddons(t, visionAt(echoAddon(t).URL))
	w := serve(withPublicPrefix(f.h), httptestRequest("GET", "/propagate/api/v1/vision/ui/tab.js", visitor))
	var e echoed
	decode(t, w, &e)
	if e.Path != "/api/v1/vision/ui/tab.js" {
		t.Errorf("path = %s", e.Path)
	}
}

// A streamed response reaches the caller chunk by chunk, before the add-on
// has finished it.
func TestAddonProxyStreams(t *testing.T) {
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		io.WriteString(w, "data: second\n\n")
	}))
	t.Cleanup(up.Close)
	f := newFullServer(t)
	f.setAddons(t, visionAt(up.URL))
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/api/v1/vision/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := make(chan string, 4)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	select {
	case l := <-lines:
		if l != "data: first" {
			t.Fatalf("first line = %q", l)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the first chunk was held back until the response ended")
	}
	close(release)
	<-lines // the blank line after the first event
	if l := <-lines; l != "data: second" {
		t.Errorf("second line = %q", l)
	}
}

func TestAddonProxyDown(t *testing.T) {
	f := newFullServer(t) // vision configured at a closed port
	for _, method := range []string{"GET", "POST"} {
		w := serve(f.h, httptestRequest(method, "/api/v1/vision/captures", visitor))
		if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), `"error":"Cameras is not running"`) {
			t.Errorf("%s: %d %s", method, w.Code, w.Body.String())
		}
	}
	// Not an add-on path: the controller's own 404.
	if w := serve(f.h, httptestRequest("GET", "/api/v1/visionary", visitor)); w.Code != http.StatusNotFound {
		t.Errorf("/visionary: %d", w.Code)
	}
}

func TestListAddons(t *testing.T) {
	f := newFullServer(t)
	up := echoAddon(t)
	f.setAddons(t, visionAt(up.URL), addons.Addon{Name: "clash", Title: "Clash", Prefix: "/api/v1/relays", Upstream: up.URL})
	var got struct{ Addons []addons.Status }
	w := f.call("GET", "/addons", visitor, "", "")
	decode(t, w, &got)
	if w.Code != 200 || len(got.Addons) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	a := got.Addons[0]
	if a.Name != "vision" || a.Title != "Cameras" || a.Tab != "/api/v1/vision/ui/tab.js" || a.Prefix != "/api/v1/vision" || a.Up {
		t.Errorf("before a check: %+v", a)
	}
	if len(f.eventsOfType(t, addons.EventRejected)) != 1 {
		t.Error("the overlapping add-on should be logged as addon_rejected")
	}
	f.addons.CheckAll(t.Context())
	decode(t, f.call("GET", "/addons", visitor, "", ""), &got)
	if !got.Addons[0].Up {
		t.Errorf("after a healthy check: %+v", got.Addons[0])
	}
}

const wilted = `{"level":"warn","type":"vision_alert","message":"Shelf 2 camera: tray 3 looks wilted",
	"actor":"camera","details":{"camera":"shelf-2"}}`

func TestAddonEventDoor(t *testing.T) {
	f := newFullServer(t)
	steward := f.signIn(t, "steward-test", auth.RoleAdmin)

	w := f.call("POST", "/addons/vision/events", rack, "", wilted)
	if w.Code != http.StatusCreated {
		t.Fatalf("rack: %d %s", w.Code, w.Body.String())
	}
	var reply struct{ ID int64 }
	decode(t, w, &reply)
	evs := f.eventsOfType(t, "vision_alert")
	if len(evs) != 1 || evs[0].ID != reply.ID || evs[0].Level != "warning" || evs[0].Message != "Shelf 2 camera: tray 3 looks wilted" ||
		evs[0].Actor == nil || *evs[0].Actor != "camera" || evs[0].DetailsJSON == nil || !strings.Contains(*evs[0].DetailsJSON, "shelf-2") {
		t.Fatalf("stored = %+v (reply id %d)", evs, reply.ID)
	}

	// The actor defaults to the add-on's name.
	if w := f.call("POST", "/addons/vision/events", rack, "", `{"level":"info","type":"vision","message":"started"}`); w.Code != 201 {
		t.Fatalf("plain: %d %s", w.Code, w.Body.String())
	}
	if evs := f.eventsOfType(t, "vision"); len(evs) != 1 || *evs[0].Actor != "vision" {
		t.Errorf("default actor: %+v", evs)
	}

	// Only the unit itself: not a visitor, not a proxied loopback request,
	// not a Steward's session from elsewhere.
	if w := f.call("POST", "/addons/vision/events", visitor, "", wilted); w.Code != http.StatusForbidden {
		t.Errorf("visitor: %d", w.Code)
	}
	if w := f.call("POST", "/addons/vision/events", visitor, steward, wilted); w.Code != http.StatusForbidden {
		t.Errorf("steward from elsewhere: %d", w.Code)
	}
	req := httptest.NewRequest("POST", "/api/v1/addons/vision/events", strings.NewReader(wilted))
	req.RemoteAddr = rack
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	if w := serve(f.h, req); w.Code != http.StatusForbidden {
		t.Errorf("proxied loopback: %d", w.Code)
	}

	for body, want := range map[string]int{
		`{"level":"warn","type":"relay_fault","message":"x"}`:                                                                        400, // not its type
		`{"level":"warn","type":"visionary","message":"x"}`:                                                                          400,
		`{"level":"warning","type":"vision_x","message":"x"}`:                                                                        400, // contract levels only
		`{"level":"info","type":"vision_x","message":""}`:                                                                            400,
		`{"level":"info","type":"vision_x","message":"x","notify":{"category":"spam","title":"t"}}`:                                  400,
		`{"level":"info","type":"vision_x","message":"x","notify":{"category":"cameras"}}`:                                           400,
		`{"level":"info","type":"vision_x","message":"x","notify":{"category":"cameras","title":"t","url":"https://evil.example/"}}`: 400,
		`not json`: 400,
	} {
		if w := f.call("POST", "/addons/vision/events", rack, "", body); w.Code != want {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	if w := f.call("POST", "/addons/nobody/events", rack, "", wilted); w.Code != http.StatusNotFound {
		t.Errorf("unknown add-on: %d", w.Code)
	}
}

// Visitors see that an add-on said something, not what; the add-on's
// actor is not a person, so it stays.
func TestAddonEventsRedactedForVisitors(t *testing.T) {
	f := newFullServer(t)
	if w := f.call("POST", "/addons/vision/events", rack, "", wilted); w.Code != 201 {
		t.Fatal(w.Body.String())
	}
	var anon struct{ Events []storage.Event }
	decode(t, f.call("GET", "/events?type=vision_alert", visitor, "", ""), &anon)
	if len(anon.Events) != 1 || anon.Events[0].Message != "Cameras reported something; sign in to see it" ||
		anon.Events[0].DetailsJSON != nil || *anon.Events[0].Actor != "camera" {
		t.Errorf("visitor: %+v", anon.Events)
	}
	var full struct{ Events []storage.Event }
	decode(t, f.call("GET", "/events?type=vision_alert", rack, "", ""), &full)
	if len(full.Events) != 1 || full.Events[0].Message != "Shelf 2 camera: tray 3 looks wilted" {
		t.Errorf("rack: %+v", full.Events)
	}
}

// fakePushService stands in for a browser's push service: it counts the
// encrypted messages posted to it.
func fakePushService(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func subscribe(t *testing.T, f *fullServer, endpoint, prefs string) {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	secret := make([]byte, 16)
	rand.Read(secret)
	if err := f.pushRepo.Upsert(storage.PushSubscription{Username: "grower-test", Endpoint: endpoint,
		P256dh: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString(secret),
		PrefsJSON: prefs, Label: "phone"}); err != nil {
		t.Fatal(err)
	}
}

func waitCount(t *testing.T, n *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && n.Load() < want {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond) // and nothing more arrives
	if got := n.Load(); got != want {
		t.Fatalf("pushes = %d, want %d", got, want)
	}
}

// notify goes out once per dedupe key within the window, and only to
// devices whose category switch is on.
func TestAddonEventNotifies(t *testing.T) {
	f := newFullServer(t)
	on, onCount := fakePushService(t)
	off, offCount := fakePushService(t)
	subscribe(t, f, on.URL+"/on", `{"cameras":true}`)
	subscribe(t, f, off.URL+"/off", `{"cameras":false}`)

	body := func(dedupe string) string {
		return `{"level":"warn","type":"vision_alert","message":"tray 3 wilted","actor":"camera",
			"notify":{"category":"cameras","title":"Shelf 2: tray 3 looks wilted","body":"…","tag":"cam-wilt",
			"url":"/propagate/#vision","dedupe":"` + dedupe + `"}}`
	}
	for i := 0; i < 2; i++ {
		if w := f.call("POST", "/addons/vision/events", rack, "", body("vision-wilt-shelf-2-B12")); w.Code != 201 {
			t.Fatalf("post: %d %s", w.Code, w.Body.String())
		}
	}
	waitCount(t, onCount, 1)
	if w := f.call("POST", "/addons/vision/events", rack, "", body("vision-wilt-shelf-3-B12")); w.Code != 201 {
		t.Fatal(w.Body.String())
	}
	waitCount(t, onCount, 2)
	if offCount.Load() != 0 {
		t.Errorf("a device with cameras switched off got %d pushes", offCount.Load())
	}
	// Both events are in the log, deduped push or not.
	if n := len(f.eventsOfType(t, "vision_alert")); n != 3 {
		t.Errorf("events = %d, want 3", n)
	}
}

// Camera events written before the split stay private when no add-on is
// configured, e.g. between the controller update and the add-on install.
func TestLegacyCameraEventsStayPrivateWithoutTheAddon(t *testing.T) {
	f := newFullServer(t)
	f.setAddons(t)
	if _, err := f.eventLog.Record("warning", "vision_alert", "Shelf 2 camera: tray 3 looks wilted", "camera",
		map[string]any{"camera": "shelf-2"}); err != nil {
		t.Fatal(err)
	}
	var anon struct{ Events []storage.Event }
	decode(t, f.call("GET", "/events?type=vision_alert", visitor, "", ""), &anon)
	if len(anon.Events) != 1 || anon.Events[0].Message != "Cameras reported something; sign in to see it" ||
		anon.Events[0].DetailsJSON != nil {
		t.Errorf("visitor sees a legacy camera event: %+v", anon.Events)
	}
}
