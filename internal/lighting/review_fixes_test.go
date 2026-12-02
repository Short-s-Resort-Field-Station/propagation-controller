package lighting

import (
	"context"
	"testing"
	"time"

	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
)

func lights(t *testing.T, mgr *devices.Manager) relay.State {
	t.Helper()
	info, err := mgr.GetRelay(context.Background(), devices.LightsChannel)
	if err != nil {
		t.Fatal(err)
	}
	return info.State
}

// A scheduled switch that did not go through is tried again, so one refusal
// at lights-on does not leave the rack dark for the day.
func TestFailedScheduledSwitchIsRetried(t *testing.T) {
	svc, mgr, ctx := newTestService(t)
	if err := svc.PutSchedule(Schedule{Enabled: true, Timezone: "Local", Rule: Rule{OnTime: "00:00", OffTime: "23:59"}}, "test"); err != nil {
		t.Fatal(err)
	}
	// An emergency stop blocks every relay-on, as a board fault would.
	svc.safety.EmergencyStop(ctx, "test", "block the switch")
	svc.tick(ctx)
	if lights(t, mgr) != relay.Off {
		t.Fatal("fixture: the lights should have been blocked")
	}
	if err := svc.safety.Reset(ctx, "test"); err != nil {
		t.Fatal(err)
	}

	svc.tick(ctx) // inside the retry spacing: nothing yet
	if lights(t, mgr) != relay.Off {
		t.Fatal("retried before the retry spacing had passed")
	}
	svc.mu.Lock()
	svc.nextRetry = time.Now().Add(-time.Second)
	svc.mu.Unlock()
	svc.tick(ctx)
	if lights(t, mgr) != relay.On {
		t.Fatal("the lights-on that was blocked was never tried again")
	}
	svc.mu.Lock()
	left := svc.pending
	svc.mu.Unlock()
	if left != nil {
		t.Error("a switch that went through is still waiting to be retried")
	}
}

// After an emergency stop is reset, the lights go back to what the schedule says.
func TestReassertRestoresScheduleAfterAStop(t *testing.T) {
	svc, mgr, ctx := newTestService(t)
	if err := svc.PutSchedule(Schedule{Enabled: true, Timezone: "Local", Rule: Rule{OnTime: "00:00", OffTime: "23:59"}}, "test"); err != nil {
		t.Fatal(err)
	}
	svc.tick(ctx)
	if lights(t, mgr) != relay.On {
		t.Fatal("fixture: the lights should be on by schedule")
	}
	// The stop switched them off behind the service's back.
	if _, err := mgr.SetRelay(ctx, devices.LightsChannel, relay.Off, "safety_supervisor", "emergency stop", 0); err != nil {
		t.Fatal(err)
	}
	svc.tick(ctx)
	if lights(t, mgr) != relay.Off {
		t.Fatal("the service fought a relay change it was not told about")
	}
	svc.Reassert()
	svc.tick(ctx)
	if lights(t, mgr) != relay.On {
		t.Fatal("the lights did not return to schedule after the stop was reset")
	}
}
