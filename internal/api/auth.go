package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"propagation-controller/internal/auth"
	"propagation-controller/internal/devices"
	"propagation-controller/internal/storage"
)

const sessionCookie = "propagation_session"

type ctxKey int

const userKey ctxKey = 0

type requestUser struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	Implicit bool   `json:"implicit,omitempty"` // rack console (loopback), not a session
}

// resolveUser identifies the caller: a session cookie, or the rack console.
//
// The kiosk browser runs on the unit itself and talks straight to
// localhost, so loopback requests WITHOUT proxy forwarding headers are
// trusted as the rack console (admin — physical access to the rack is
// physical access to everything). Any reverse proxy (cloudflared, Caddy)
// adds X-Forwarded-For, so internet traffic arriving via localhost proxies
// is never mistaken for the rack.
func (s *Server) resolveUser(r *http.Request) *requestUser {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		if u := s.Auth.Resolve(c.Value); u != nil {
			return &requestUser{Username: u.Username, Role: u.Role}
		}
	}
	if fromRackConsole(r) {
		return &requestUser{Username: "Rack Console", Role: auth.RoleAdmin, Implicit: true}
	}
	return nil
}

// fromRackConsole reports whether a request comes from the unit itself: a
// loopback connection that no proxy forwarded. cloudflared and every other
// proxy add X-Forwarded-For (and Cloudflare Cf-Connecting-Ip), so internet
// traffic that reaches the daemon through a local proxy is not the rack.
func fromRackConsole(r *http.Request) bool {
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Cf-Connecting-Ip") != "" {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// mutationRole maps non-GET API calls to the minimum role that may perform
// them (spec §20.2). Unlisted mutations default to admin.
func mutationRole(method, path string) string {
	p := strings.TrimPrefix(path, "/api/v1")
	switch {
	case strings.HasPrefix(p, "/auth/"):
		return "" // login/logout/setup manage themselves
	case strings.HasPrefix(p, "/addons/") && strings.HasSuffix(p, "/events"):
		return "" // the unit itself only; the handler checks (docs/ADDONS.md §4)
	case strings.HasPrefix(p, "/push/"):
		return "" // anyone signed in, any role, owns their own phone (handlers check)
	case strings.HasPrefix(p, "/batches"):
		// Growers keep the batch records; removing one for good is a Steward's call.
		if method == "DELETE" {
			return auth.RoleAdmin
		}
		return auth.RoleOperator
	case strings.HasPrefix(p, "/relays/"),
		strings.HasPrefix(p, "/lighting/on"),
		strings.HasPrefix(p, "/lighting/off"),
		strings.HasPrefix(p, "/lighting/override"),
		strings.HasPrefix(p, "/lighting/auto"),
		strings.HasPrefix(p, "/fans/on"),
		strings.HasPrefix(p, "/fans/off"),
		strings.HasPrefix(p, "/fans/auto"),
		strings.HasPrefix(p, "/fans/override"),
		strings.HasPrefix(p, "/diagnostics/"),
		// Suffix rules are tied to their resource so a new route that
		// happens to end the same way keeps the Steward default.
		strings.HasPrefix(p, "/sensors/") && strings.HasSuffix(p, "/poll"),
		strings.HasPrefix(p, "/irrigation/zones/") &&
			(strings.HasSuffix(p, "/run") || strings.HasSuffix(p, "/drain") || strings.HasSuffix(p, "/stop")),
		p == "/safety/emergency-stop",
		p == "/safety/reset": // whoever can stop the rack can reset it
		return auth.RoleOperator
	default:
		return auth.RoleAdmin
	}
}

// readGate is a GET that is not public. role "" means any signed-in person;
// msg is what a signed-out caller is told.
type readGate struct {
	role string
	msg  string
}

// readGateFor lists every read that needs a session, so the rule is in one
// place rather than repeated in handlers. Reads that only trim what a
// visitor sees (events) stay public and redact in their
// handler.
func readGateFor(path string) (readGate, bool) {
	p := strings.TrimPrefix(path, "/api/v1")
	switch {
	case p == "/users":
		return readGate{auth.RoleAdmin, "sign in as a Steward"}, true
	case p == "/system/box":
		// The network name and LAN address, served through the tunnel.
		return readGate{"", "sign in to see the control box"}, true
	case strings.HasPrefix(p, "/export/"):
		// Seed sources and counts are the grower's records.
		return readGate{"", "sign in to export"}, true
	}
	return readGate{}, false
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := s.resolveUser(r)
		ctx := context.WithValue(r.Context(), userKey, user)
		if user != nil {
			// Every control command below this point is carried out for
			// this person: the relay layer records them as requested_by.
			ctx = devices.WithRequester(ctx, user.Username)
		}
		r = r.WithContext(ctx)

		// Reads are public, except the few in readGateFor: curious followers
		// see everything else and touch nothing.
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			if g, gated := readGateFor(r.URL.Path); gated {
				if user == nil {
					writeError(w, http.StatusUnauthorized, g.msg)
					return
				}
				if g.role != "" && auth.RoleLevel(user.Role) < auth.RoleLevel(g.role) {
					writeError(w, http.StatusForbidden, "a "+auth.RoleName(user.Role)+" cannot see this; it needs a "+auth.RoleName(g.role))
					return
				}
			}
			if user == nil && !ungatedRead(r.URL.Path) {
				release := s.enterAnonymousRead(r)
				if release == nil {
					w.Header().Set("Retry-After", "5")
					writeError(w, http.StatusServiceUnavailable, "the unit is busy; try again in a moment")
					return
				}
				defer release()
			}
			next.ServeHTTP(w, r)
			return
		}
		required := mutationRole(r.Method, r.URL.Path)
		if required == "" {
			next.ServeHTTP(w, r)
			return
		}
		if user == nil {
			writeError(w, http.StatusUnauthorized, "sign in required to control the unit")
			return
		}
		if auth.RoleLevel(user.Role) < auth.RoleLevel(required) {
			writeError(w, http.StatusForbidden, "a "+auth.RoleName(user.Role)+" cannot do this; it needs a "+auth.RoleName(required))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func currentUser(r *http.Request) *requestUser {
	u, _ := r.Context().Value(userKey).(*requestUser)
	return u
}

// --- handlers ---

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		MaxAge:   maxAge,
	})
}

func (s *Server) handleAuthSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"user":           currentUser(r),
		"setup_required": s.Auth.SetupRequired(),
	})
}

// setupAllowedFrom: first-boot setup may only be claimed from the unit
// itself (the kiosk, or SSH + curl) — never through a tunnel/proxy (which
// always adds forwarding headers) and not from the LAN either: the unit sits
// on an IoT subnet, and any device there could otherwise claim an unset-up
// unit as its own. The "no users yet" rule still
// applies on top of this, in auth.Setup.
func setupAllowedFrom(r *http.Request) bool { return fromRackConsole(r) }

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	if !setupAllowedFrom(r) {
		writeError(w, http.StatusForbidden,
			"first-time setup must be run on the unit itself (rack console or localhost)")
		return
	}
	var req struct{ Username, Password string }
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := s.Auth.Setup(req.Username, req.Password); err != nil {
		writeError(w, refusalStatus(err), err.Error())
		return
	}
	// Sign the new admin straight in.
	_, token, err := s.Auth.Login(req.Username, req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.setSessionCookie(w, r, token, int(auth.SessionTTL.Seconds()))
	writeJSON(w, http.StatusOK, map[string]any{
		"user": requestUser{Username: req.Username, Role: auth.RoleAdmin},
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var req struct{ Username, Password string }
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	client, now := clientAddress(r), time.Now()
	if !s.logins.allowed(client, now) {
		w.Header().Set("Retry-After", "900")
		writeError(w, http.StatusTooManyRequests, "too many sign-in attempts; wait 15 minutes and try again")
		return
	}
	user, token, err := s.Auth.Login(req.Username, req.Password)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, auth.ErrBadLogin) {
			status = http.StatusUnauthorized
			s.logins.failed(client, now)
		}
		writeError(w, status, err.Error())
		return
	}
	s.logins.succeeded(client)
	s.setSessionCookie(w, r, token, int(auth.SessionTTL.Seconds()))
	writeJSON(w, http.StatusOK, map[string]any{
		"user": requestUser{Username: user.Username, Role: user.Role},
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.Auth.Logout(c.Value)
	}
	s.setSessionCookie(w, r, "", -1)
	writeJSON(w, http.StatusOK, map[string]string{"status": "signed_out"})
}

type userView struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	Enabled  bool   `json:"enabled"`
}

func toUserViews(users []storage.User) []userView {
	out := make([]userView, 0, len(users))
	for _, u := range users {
		out = append(out, userView{Username: u.Username, Role: u.Role, Enabled: u.Enabled})
	}
	return out
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Auth.ListUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": toUserViews(users)})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct{ Username, Password, Role string }
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := s.Auth.CreateUser(req.Username, req.Password, req.Role); err != nil {
		writeError(w, refusalStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, userView{Username: strings.TrimSpace(req.Username), Role: req.Role, Enabled: true})
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	actor := currentUser(r) // a Steward: the middleware enforces the route's role
	var req struct {
		Role     *string `json:"role"`
		Enabled  *bool   `json:"enabled"`
		Password *string `json:"password"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	username := chi.URLParam(r, "username")
	if err := s.Auth.UpdateUser(username, req.Role, req.Enabled, req.Password, actor.Username); err != nil {
		writeError(w, refusalStatus(err), err.Error())
		return
	}
	var saved *userView
	users, err := s.Auth.ListUsers()
	for _, u := range toUserViews(users) {
		if u.Username == username {
			saved = &u
		}
	}
	if !readBack(w, "user", saved, err) {
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	actor := currentUser(r) // a Steward: the middleware enforces the route's role
	if err := s.Auth.DeleteUser(chi.URLParam(r, "username"), actor.Username); err != nil {
		writeError(w, refusalStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// signedIn reports whether the caller has a session (the Rack Console
// counts as one).
func signedIn(r *http.Request) bool { return currentUser(r) != nil }

// requestedBy is the person a control request is carried out for (their
// username, or "Rack Console"), or "" when nobody is signed in. It is the
// value the auth middleware put on the request context.
func requestedBy(r *http.Request) string { return devices.RequesterFrom(r.Context()) }

// eventActor is who to record for a change made through the API: the
// signed-in user's name (the Rack Console counts as one), or "api" for a
// caller without a session. Routes that change things require sign-in, so
// event log lines, batch log lines and alert acknowledgements all record
// the person.
func eventActor(r *http.Request) string {
	if u := currentUser(r); u != nil {
		return u.Username
	}
	return "api"
}
