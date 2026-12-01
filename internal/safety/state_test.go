package safety

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"propagation-controller/internal/devices/relay"
)

// Restore after a restart with a valid latch is covered by
// TestEstopAndManualLockoutSurviveRestart; these cover the edges of the
// persisted row itself.

func TestUnreadablePersistedStateIsIgnored(t *testing.T) {
	f := newManualFixture(t, testConfig(), relay.NewMock())
	if err := f.settings.Set(stateKey, "{not json"); err != nil {
		t.Fatal(err)
	}
	sup := f.restart(t)
	st := sup.Status(context.Background())
	if st.EmergencyStop.Active || len(st.Lockouts) != 0 {
		t.Fatalf("garbage state restored something: %+v", st)
	}
	if f.countEvents(t, "safety_state_invalid") != 1 {
		t.Error("unreadable state not logged")
	}
}

func TestRestoreSkipsAutoAndKeylessLockouts(t *testing.T) {
	f := newManualFixture(t, testConfig(), relay.NewMock())
	body, _ := json.Marshal(persistedState{Lockouts: []Lockout{
		{Key: LockoutReservoirLow, Reason: "auto", Auto: true},
		{Key: "", Reason: "keyless"},
		{Key: LockoutPumpNoFlow, Reason: "manual", Since: time.Now().UTC()},
	}})
	if err := f.settings.Set(stateKey, string(body)); err != nil {
		t.Fatal(err)
	}
	sup := f.restart(t)
	sup.mu.Lock()
	_, low := sup.lockouts[LockoutReservoirLow]
	_, keyless := sup.lockouts[""]
	_, noFlow := sup.lockouts[LockoutPumpNoFlow]
	sup.mu.Unlock()
	if low || keyless {
		t.Errorf("restored lockouts that should re-evaluate or are malformed: low=%v keyless=%v", low, keyless)
	}
	if !noFlow {
		t.Error("manual lockout not restored")
	}
	if f.countEvents(t, "safety_lockouts_restored") != 1 {
		t.Error("restored lockouts not logged")
	}
}

func TestPersistedStateHoldsOnlyManualLockoutsSorted(t *testing.T) {
	f := newManualFixture(t, testConfig(), relay.NewMock())
	f.sup.setLockout(LockoutReservoirLow, "auto", true)
	f.sup.setLockout(LockoutPumpNoFlow, "no flow", false)
	f.sup.setLockout(LockoutPumpMaxRuntime, "overrun", false)

	raw, ok, err := f.settings.Get(stateKey)
	if err != nil || !ok {
		t.Fatalf("state row missing: ok=%v err=%v", ok, err)
	}
	var st persistedState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Lockouts) != 2 ||
		st.Lockouts[0].Key != LockoutPumpMaxRuntime || st.Lockouts[1].Key != LockoutPumpNoFlow {
		t.Fatalf("persisted lockouts = %+v, want the two manual ones sorted by key", st.Lockouts)
	}
}
