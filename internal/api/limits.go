package api

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Two limits on what a stranger on the internet can make the unit do. The
// dashboard is public through the tunnel, so both sit in front of everything
// that does not need a session.

// --- sign-in attempts ---

// A client gets loginMaxPerClient wrong passwords in loginWindow; all clients
// together get loginMaxAll, which bounds the bcrypt work an attacker with
// many addresses can make the box do. The rack console is not affected: it
// needs no sign-in.
const (
	loginWindow       = 15 * time.Minute
	loginMaxPerClient = 10
	loginMaxAll       = 200
)

type loginLimiter struct {
	mu    sync.Mutex
	fails map[string][]time.Time
	all   []time.Time
}

func newLoginLimiter() *loginLimiter { return &loginLimiter{fails: map[string][]time.Time{}} }

func recent(times []time.Time, now time.Time) []time.Time {
	i := 0
	for i < len(times) && now.Sub(times[i]) > loginWindow {
		i++
	}
	return times[i:]
}

// allowed reports whether this client may try a password now.
func (l *loginLimiter) allowed(client string, now time.Time) bool {
	if l == nil {
		return true // a Server built without a limiter (tests) counts nothing
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.all = recent(l.all, now)
	l.fails[client] = recent(l.fails[client], now)
	if len(l.fails[client]) == 0 {
		delete(l.fails, client)
	}
	return len(l.fails[client]) < loginMaxPerClient && len(l.all) < loginMaxAll
}

func (l *loginLimiter) failed(client string, now time.Time) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fails[client] = append(l.fails[client], now)
	l.all = append(l.all, now)
}

func (l *loginLimiter) succeeded(client string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, client)
}

// clientAddress is who a request came from, for counting: the address the
// tunnel reports, else the connection's own.
func clientAddress(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("Cf-Connecting-Ip")); ip != "" {
		return ip
	}
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		return strings.TrimSpace(strings.Split(fwd, ",")[0])
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// --- anonymous reads ---

// The database has one connection, shared with the sensor writes and the
// safety check. Reads by people who are not signed in go through a small
// gate so that no number of visitors (or one script in a loop) can queue
// enough work on that connection to hold up the rack's own. Signed-in people
// and the rack console are not gated.
const (
	anonymousReadsAtOnce = 2
	anonymousReadWait    = 3 * time.Second
)

// ungatedRead lists the public reads that hold no database work open: the
// live stream is long-lived by design, and health is what the outside
// monitor polls.
func ungatedRead(path string) bool {
	p := strings.TrimPrefix(path, "/api/v1")
	return p == "/events/stream" || p == "/health"
}

// enterAnonymousRead waits for a place at the gate. It returns a release
// function, or nil when the unit is too busy to take the read.
func (s *Server) enterAnonymousRead(r *http.Request) func() {
	if s.anonymousReads == nil {
		return func() {} // a Server built without a gate (tests)
	}
	timer := time.NewTimer(anonymousReadWait)
	defer timer.Stop()
	select {
	case s.anonymousReads <- struct{}{}:
		return func() { <-s.anonymousReads }
	case <-timer.C:
		return nil
	case <-r.Context().Done():
		return nil
	}
}
