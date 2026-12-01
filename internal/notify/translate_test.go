package notify

import (
	"errors"
	"testing"

	"github.com/rs/zerolog"

	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/safety"
	"propagation-controller/internal/storage"
)

// TestTranslateCategories (notify_test.go) covers the category and title of
// each event kind. These cover the shelf naming, the dedupe keys and the
// kinds that table leaves out.

type errZones struct{}

func (errZones) List() ([]storage.Zone, error) { return nil, errors.New("db busy") }

func bareService(zones zonesLister) *Service {
	return New(Deps{Zones: zones, Log: zerolog.Nop()})
}

func TestShelfNumber(t *testing.T) {
	cases := map[string]string{
		"zone_3":    "3",
		"zone_12":   "12",
		"shelf":     "shelf",
		"trailing_": "trailing_",
		"":          "",
	}
	for in, want := range cases {
		if got := shelfNumber(in); got != want {
			t.Errorf("shelfNumber(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRefreshNamesSpeciesSummary(t *testing.T) {
	s := bareService(fakeZones{
		{ZoneKey: "zone_1", Name: "Shelf one", ConfigJSON: `{"species_list":[{"name":"Agarita"}]}`},
		{ZoneKey: "zone_2", Name: "Shelf two", ConfigJSON: `{"species_list":[{"name":"Agarita"},{"name":"Possumhaw"}]}`},
		{ZoneKey: "zone_3", Name: "Shelf three", ConfigJSON: `{"species_list":[{"name":"A"},{"name":"B"},{"name":"C"},{"name":"D"}]}`},
		{ZoneKey: "zone_4", Name: "Shelf four"},
		{ZoneKey: "zone_5", Name: "Shelf five", ConfigJSON: `{broken`},
	})
	s.refreshNames()
	want := map[string]string{
		"zone_1": "Agarita",
		"zone_2": "Agarita · Possumhaw",
		"zone_3": "A · B +2",
		"zone_4": "Shelf four",
		"zone_5": "Shelf five", // unreadable config falls back to the zone name
	}
	for key, sp := range want {
		n, got := s.shelf(key)
		if got != sp {
			t.Errorf("%s species = %q, want %q", key, got, sp)
		}
		if n != shelfNumber(key) {
			t.Errorf("%s number = %q", key, n)
		}
	}
}

func TestRefreshNamesKeepsOldNamesOnError(t *testing.T) {
	s := bareService(errZones{})
	s.names["zone_1"] = zoneInfo{N: "1", Species: "Agarita"}
	s.refreshNames()
	if _, sp := s.shelf("zone_1"); sp != "Agarita" {
		t.Errorf("a failed zone read wiped the names: %q", sp)
	}
}

func TestUnknownShelfHasNoSpeciesPrefix(t *testing.T) {
	s := bareService(nil)
	m, _, ok := s.Translate(ev(eventlog.EventCycleStarted, "x", map[string]any{eventlog.DetailZone: "zone_7"}))
	if !ok || m.Title != "Shelf 7 watering" || m.Body != "soak started" {
		t.Errorf("got %+v ok=%v", m, ok)
	}
}

func TestTranslateDedupeKeys(t *testing.T) {
	s := bareService(nil)
	zone := map[string]any{eventlog.DetailZone: "zone_2"}
	cases := []struct {
		kind    string
		text    string
		details map[string]any
		key     string
		urgent  bool
	}{
		// Start and finish keys carry the message so separate cycles each push.
		{eventlog.EventCycleStarted, "run 41", zone, "start-zone_2-run 41", false},
		{eventlog.EventCycleComplete, "run 41", zone, "done-zone_2-run 41", false},
		{eventlog.EventCycleSkipped, "busy", zone, "skip-zone_2", false},
		{eventlog.EventCycleFailed, "valve", zone, "fail-zone_2", true},
		{"irrigation_cycle_aborted", "estop", zone, "aborted-zone_2", false},
		{eventlog.EventSafetyLockout, "low", map[string]any{eventlog.DetailLockout: safety.LockoutReservoirOffline}, "reservoir_offline", true},
		{eventlog.EventSafetyLockoutClear, "", map[string]any{eventlog.DetailLockout: safety.LockoutReservoirOffline}, "reservoir_offline_cleared", false},
		{eventlog.EventSafetyLockoutClear, "", map[string]any{eventlog.DetailLockout: safety.LockoutPumpNoFlow}, "pump_no_flow_cleared", false},
		{eventlog.EventDeviceStatusChanged, "", map[string]any{eventlog.DetailDeviceKey: "soil_zone_2", eventlog.DetailStatus: "online"}, "dev-on-soil_zone_2", false},
		{eventlog.EventDeviceStatusChanged, "", map[string]any{eventlog.DetailDeviceKey: "soil_zone_2", eventlog.DetailStatus: "offline"}, "dev-off-soil_zone_2", true},
	}
	for _, c := range cases {
		m, key, ok := s.Translate(ev(c.kind, c.text, c.details))
		if !ok {
			t.Errorf("%s: not translated", c.kind)
			continue
		}
		if key != c.key {
			t.Errorf("%s: key %q, want %q", c.kind, key, c.key)
		}
		if m.Urgent != c.urgent {
			t.Errorf("%s: urgent=%v, want %v", c.kind, m.Urgent, c.urgent)
		}
	}
}

func TestTranslateManualLockoutsAreNotPushed(t *testing.T) {
	s := bareService(nil)
	// The max-runtime latch is on the dashboard; it has no push of its own.
	if _, _, ok := s.Translate(ev(eventlog.EventSafetyLockout, "x",
		map[string]any{eventlog.DetailLockout: safety.LockoutPumpMaxRuntime})); ok {
		t.Error("pump_max_runtime lockout produced a push")
	}
}

// Add-on events (the shelf cameras' among them) are not translated here: the
// add-on sends finished text through the event door, which delivers it.
func TestTranslateLeavesAddonEventsAlone(t *testing.T) {
	s := bareService(nil)
	for _, typ := range []string{"vision_alert", "vision_alert_cleared", "vision"} {
		if _, _, ok := s.Translate(ev(typ, "body", map[string]any{"camera": "shelf-2"})); ok {
			t.Errorf("%s produced a push from Translate", typ)
		}
	}
}
