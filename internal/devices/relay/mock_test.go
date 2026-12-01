package relay

import (
	"context"
	"strings"
	"testing"
)

// Like the real module, every channel powers up off.
func TestMockPowersUpAllOff(t *testing.T) {
	m := NewMock()
	all, err := m.GetAll(context.Background())
	if err != nil || len(all) != NumChannels {
		t.Fatalf("GetAll = %v (%v)", all, err)
	}
	for ch := 1; ch <= NumChannels; ch++ {
		if all[ch] != Off {
			t.Errorf("channel %d = %q, want off", ch, all[ch])
		}
	}
}

func TestMockSetGetRemembersState(t *testing.T) {
	ctx := context.Background()
	m := NewMock()
	m.Open(ctx)
	if err := m.SetChannel(ctx, 3, On); err != nil {
		t.Fatal(err)
	}
	if s, err := m.GetChannel(ctx, 3); err != nil || s != On {
		t.Errorf("channel 3 = %q (%v)", s, err)
	}
	if s, _ := m.GetChannel(ctx, 4); s != Off {
		t.Errorf("channel 4 = %q, untouched channel changed", s)
	}
	m.SetChannel(ctx, 3, Off)
	if s, _ := m.GetChannel(ctx, 3); s != Off {
		t.Errorf("channel 3 after off = %q", s)
	}
	// State survives a close/reopen, as the module holds its latches.
	m.SetChannel(ctx, NumChannels, On)
	m.Close()
	m.Open(ctx)
	if s, _ := m.GetChannel(ctx, NumChannels); s != On {
		t.Errorf("channel %d after reopen = %q", NumChannels, s)
	}
}

// Channel and state validation come before the open check, so a bad request
// is reported as bad even on a closed controller.
func TestMockSetChannelValidation(t *testing.T) {
	ctx := context.Background()
	m := NewMock()
	for _, ch := range []int{0, -1, NumChannels + 1} {
		if err := m.SetChannel(ctx, ch, On); err == nil || !strings.Contains(err.Error(), "out of range") {
			t.Errorf("SetChannel(%d) = %v", ch, err)
		}
	}
	for _, st := range []State{Unknown, Errored, "ON", ""} {
		if err := m.SetChannel(ctx, 1, st); err == nil || !strings.Contains(err.Error(), "cannot set relay") {
			t.Errorf("SetChannel(1, %q) = %v", st, err)
		}
	}
	if err := m.SetChannel(ctx, 1, On); err == nil || !strings.Contains(err.Error(), "not open") {
		t.Errorf("SetChannel on closed = %v", err)
	}
	if s, _ := m.GetChannel(ctx, 1); s != Off {
		t.Errorf("failed set changed channel 1 to %q", s)
	}
}

func TestMockGetChannelValidation(t *testing.T) {
	m := NewMock()
	for _, ch := range []int{0, NumChannels + 1} {
		s, err := m.GetChannel(context.Background(), ch)
		if err == nil || s != Unknown {
			t.Errorf("GetChannel(%d) = %q, %v; want unknown and an error", ch, s, err)
		}
	}
}

// GetAll returns a copy: changing it does not change the relays.
func TestMockGetAllIsACopy(t *testing.T) {
	ctx := context.Background()
	m := NewMock()
	all, _ := m.GetAll(ctx)
	all[1] = On
	if s, _ := m.GetChannel(ctx, 1); s != Off {
		t.Errorf("mutating GetAll result changed channel 1 to %q", s)
	}
}

func TestMockHealth(t *testing.T) {
	ctx := context.Background()
	m := NewMock()
	if h := m.Health(ctx); h.Status != "offline" || h.Info["driver"] != "mock" {
		t.Errorf("closed = %+v", h)
	}
	m.Open(ctx)
	if h := m.Health(ctx); h.Status != "simulated" || h.LastSeen.IsZero() {
		t.Errorf("open = %+v", h)
	}
	m.Close()
	if h := m.Health(ctx); h.Status != "offline" {
		t.Errorf("after close = %+v", h)
	}
}
