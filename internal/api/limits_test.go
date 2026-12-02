package api

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestLoginLimiterStopsOneClientAndForgivesOnSuccess(t *testing.T) {
	l := newLoginLimiter()
	now := time.Now()
	for i := 0; i < loginMaxPerClient; i++ {
		if !l.allowed("203.0.113.9", now) {
			t.Fatalf("refused after %d failures", i)
		}
		l.failed("203.0.113.9", now)
	}
	if l.allowed("203.0.113.9", now) {
		t.Fatal("an eleventh guess was allowed")
	}
	if !l.allowed("198.51.100.4", now) {
		t.Fatal("another client was locked out by the first one's guesses")
	}
	if !l.allowed("203.0.113.9", now.Add(loginWindow+time.Second)) {
		t.Fatal("still refused after the window passed")
	}
	l.failed("192.0.2.1", now)
	l.succeeded("192.0.2.1")
	if n := len(l.fails["192.0.2.1"]); n != 0 {
		t.Fatalf("%d failures kept after a good sign-in", n)
	}
}

func TestLoginLimiterBoundsAllClientsTogether(t *testing.T) {
	l := newLoginLimiter()
	now := time.Now()
	for i := 0; i < loginMaxAll; i++ {
		l.failed("client-"+time.Duration(i).String(), now)
	}
	if l.allowed("someone-new", now) {
		t.Fatal("guessing from many addresses was not bounded")
	}
}

func TestClientAddressPrefersWhatTheTunnelReports(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/v1/auth/login", nil)
	r.RemoteAddr = "127.0.0.1:5555"
	if got := clientAddress(r); got != "127.0.0.1" {
		t.Errorf("bare connection = %q", got)
	}
	r.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1")
	if got := clientAddress(r); got != "203.0.113.9" {
		t.Errorf("forwarded = %q", got)
	}
	r.Header.Set("Cf-Connecting-Ip", "198.51.100.4")
	if got := clientAddress(r); got != "198.51.100.4" {
		t.Errorf("tunnel = %q", got)
	}
}

// Visitors who are not signed in share a small number of places, so they
// cannot queue enough reads to hold up the rack's own database work.
func TestAnonymousReadGate(t *testing.T) {
	s := &Server{anonymousReads: make(chan struct{}, anonymousReadsAtOnce)}
	var held []func()
	for i := 0; i < anonymousReadsAtOnce; i++ {
		release := s.enterAnonymousRead(httptest.NewRequest("GET", "/api/v1/irrigation/zones", nil))
		if release == nil {
			t.Fatalf("place %d refused", i+1)
		}
		held = append(held, release)
	}
	// Full: a visitor who gives up is turned away without waiting the full time.
	gone := httptest.NewRequest("GET", "/api/v1/irrigation/zones", nil)
	ctx, cancel := contextCancelled()
	defer cancel()
	if s.enterAnonymousRead(gone.WithContext(ctx)) != nil {
		t.Fatal("a read got in while the gate was full")
	}
	held[0]()
	if release := s.enterAnonymousRead(httptest.NewRequest("GET", "/api/v1/sensors", nil)); release == nil {
		t.Fatal("a freed place was not given out")
	}
	if !ungatedRead("/api/v1/health") || !ungatedRead("/api/v1/events/stream") || ungatedRead("/api/v1/sensors") {
		t.Error("the wrong reads are exempt from the gate")
	}
}
