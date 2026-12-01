package api

import (
	"context"
	"net/http"
	"net/http/httputil"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"

	"propagation-controller/internal/addons"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/notify"
	"propagation-controller/internal/storage"
)

// Add-ons (docs/ADDONS.md): the proxy that forwards an add-on's prefix to
// it with the caller's identity, the list the dashboard reads, and the
// event door an add-on writes event-log entries through.

// The identity headers the proxy owns. Whatever a caller sends under these
// names is deleted before the request is forwarded.
const (
	HeaderUser   = "X-Propagation-User"
	HeaderRole   = "X-Propagation-Role"
	HeaderScreen = "X-Propagation-Screen"
)

// ControllerRoutes is every API route pattern the controller serves; an
// add-on prefix may not overlap any of them.
func ControllerRoutes() []string {
	var out []string
	_ = chi.Walk(newRouter(Deps{}), func(_, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if strings.HasPrefix(route, addons.APIPrefix) {
			out = append(out, route)
		}
		return nil
	})
	return out
}

// addonProxy sends a request under an add-on's prefix to the add-on, with
// any method, before the API's own routes and role gates: the add-on
// decides what is public and who may change what. Other requests pass on.
func (s *Server) addonProxy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e := s.Addons.Match(r.URL.Path)
		if e == nil {
			next.ServeHTTP(w, r)
			return
		}
		s.proxyTo(e, s.resolveUser(r)).ServeHTTP(w, r)
	})
}

// addonTransport carries every proxied request; one pool for all add-ons.
var addonTransport http.RoundTripper = http.DefaultTransport.(*http.Transport).Clone()

// proxyTo is the reverse proxy for one request to one add-on. Responses
// stream unbuffered (FlushInterval -1) so live frames and long polls pass
// straight through.
func (s *Server) proxyTo(e *addons.Entry, user *requestUser) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(e.Target)
			// Rewrite starts from a copy without the forwarding headers;
			// carry the chain on and add this hop, as a proxy does.
			if xff := pr.In.Header.Values("X-Forwarded-For"); len(xff) > 0 {
				pr.Out.Header["X-Forwarded-For"] = xff
			}
			pr.SetXForwarded()
			if proto := pr.In.Header.Get("X-Forwarded-Proto"); proto != "" {
				// cloudflared already said how the caller reached us.
				pr.Out.Header.Set("X-Forwarded-Proto", proto)
			}
			pr.Out.Header.Del(HeaderUser)
			pr.Out.Header.Del(HeaderRole)
			pr.Out.Header.Del(HeaderScreen)
			if user != nil {
				pr.Out.Header.Set(HeaderUser, user.Username)
				pr.Out.Header.Set(HeaderRole, user.Role)
			}
		},
		Transport:     addonTransport,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.Log.Warn().Err(err).Str("addon", e.Name).Str("path", r.URL.Path).Msg("add-on unreachable")
			writeError(w, http.StatusBadGateway, e.Title+" is not running")
		},
	}
}

// handleListAddons: GET /addons, public. Each configured add-on with its
// tab and whether it answered its health check lately.
func (s *Server) handleListAddons(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"addons": s.Addons.Statuses()})
}

// addonEvent is the body of POST /addons/{name}/events.
type addonEvent struct {
	Level   string         `json:"level"`
	Type    string         `json:"type"`
	Message string         `json:"message"`
	Actor   string         `json:"actor"`
	Details map[string]any `json:"details"`
	Notify  *struct {
		Category string `json:"category"`
		Title    string `json:"title"`
		Body     string `json:"body"`
		Tag      string `json:"tag"`
		URL      string `json:"url"`
		Dedupe   string `json:"dedupe"`
	} `json:"notify"`
}

// The contract's levels and how the event log stores them.
var addonLevels = map[string]string{"info": "info", "warn": "warning", "error": "error"}

var eventTypeRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// handleAddonEvent: POST /addons/{name}/events. Only the unit itself may
// call it (loopback, no proxy headers: the Rack Console rule). The event
// goes through the event log, so it is stored, streamed live and redacted
// for visitors like any other; with notify it also goes out as a Web Push
// through the per-device switches and the 10-minute dedupe.
func (s *Server) handleAddonEvent(w http.ResponseWriter, r *http.Request) {
	if !fromRackConsole(r) {
		writeError(w, http.StatusForbidden, "add-on events are accepted only from the unit itself")
		return
	}
	name := chi.URLParam(r, "name")
	e := s.Addons.Get(name)
	if e == nil {
		writeError(w, http.StatusNotFound, "no add-on "+name)
		return
	}
	var ev addonEvent
	if err := readJSON(w, r, &ev); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	level, ok := addonLevels[ev.Level]
	if !ok {
		writeError(w, http.StatusBadRequest, "level must be info, warn or error")
		return
	}
	if !eventTypeRE.MatchString(ev.Type) || !addons.OwnsEventType(name, ev.Type) {
		writeError(w, http.StatusBadRequest, "type must be "+name+" or start with "+name+"_")
		return
	}
	if strings.TrimSpace(ev.Message) == "" {
		writeError(w, http.StatusBadRequest, "message is required")
		return
	}
	var msg notify.Message
	var dedupe string
	if n := ev.Notify; n != nil {
		if !knownCategory(n.Category) {
			writeError(w, http.StatusBadRequest, "notify.category must be one of "+strings.Join(notify.Categories(), ", "))
			return
		}
		if strings.TrimSpace(n.Title) == "" {
			writeError(w, http.StatusBadRequest, "notify.title is required")
			return
		}
		if n.URL != "" && (!strings.HasPrefix(n.URL, "/") || strings.HasPrefix(n.URL, "//")) {
			writeError(w, http.StatusBadRequest, "notify.url must be a path on this site")
			return
		}
		msg = notify.Message{Category: n.Category, Title: n.Title, Body: n.Body, Tag: n.Tag, URL: n.URL}
		dedupe = n.Dedupe
		if dedupe == "" {
			dedupe = n.Tag
		}
		if dedupe == "" {
			dedupe = ev.Type + "|" + n.Title + "|" + n.Body
		}
	}
	actor := ev.Actor
	if actor == "" {
		actor = name
	}
	id, err := s.EventLog.Record(level, ev.Type, ev.Message, actor, ev.Details)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if ev.Notify != nil && s.Push != nil {
		// The push outlives this request; the key is the add-on's own, so it
		// cannot collide with the controller's dedupe keys.
		s.Push.Deliver(context.WithoutCancel(r.Context()), "addon:"+name+":"+dedupe, msg)
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func knownCategory(c string) bool {
	for _, k := range notify.Categories() {
		if k == c {
			return true
		}
	}
	return false
}

// addonPublicMessage is what a visitor sees instead of an add-on event's
// message. What an add-on reports (the cameras' findings among it) is for
// signed-in people; a visitor sees that the add-on said something.
func addonPublicMessage(title string) string {
	return title + " reported something; sign in to see it"
}

// redactAddonEvents hides add-on events' messages and details from a
// visitor. An event belongs to an add-on when its type is the add-on's
// name or starts with "<name>_".
func (s *Server) redactAddonEvents(events []storage.Event) {
	for i := range events {
		if title, ok := s.addonEventTitle(events[i].EventType); ok {
			events[i].Message = addonPublicMessage(title)
			events[i].DetailsJSON = nil
		}
	}
}

// legacyAddonEvents are event types written by features that lived in the
// controller before they became add-ons. Their rows stay in the event log,
// and they stay private even while the add-on is not configured (for
// instance in the minutes between a controller update and the add-on's
// install), so a visitor never sees them in full.
var legacyAddonEvents = map[string]string{"vision": "Cameras"}

// addonEventTitle is the title of the add-on that owns an event type: a
// configured add-on, else a legacy feature's.
func (s *Server) addonEventTitle(eventType string) (string, bool) {
	if e := s.Addons.Owner(eventType); e != nil {
		return e.Title, true
	}
	for name, title := range legacyAddonEvents {
		if eventType == name || strings.HasPrefix(eventType, name+"_") {
			return title, true
		}
	}
	return "", false
}

// redactAddonEvent is the stream's twin of redactAddonEvents.
func (s *Server) redactAddonEvent(payload any) any {
	ev, ok := payload.(eventlog.SystemEvent)
	if !ok {
		return payload
	}
	if title, ok := s.addonEventTitle(ev.EventType); ok {
		ev.Message, ev.Details = addonPublicMessage(title), nil
	}
	return ev
}
