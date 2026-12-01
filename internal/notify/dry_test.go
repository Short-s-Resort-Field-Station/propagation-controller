package notify

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/bus"
	"propagation-controller/internal/storage"
)

// TestDryTransitions and TestDryWatcherQuietInMaintenance (notify_test.go)
// cover the hysteresis and the maintenance switch. These cover the
// readings the watcher must ignore and the push it sends.

func TestDryTransitionsIgnoresOutOfMediaAndMissing(t *testing.T) {
	now := time.Now()
	rules := []storage.MoistureRule{
		{ZoneKey: "zone_1", SensorKey: "s1", TriggerBelow: 25},
		{ZoneKey: "zone_2", SensorKey: "s2", TriggerBelow: 25},
	}
	latest := func(k string) *storage.StoredReading {
		if k == "s2" {
			return nil
		}
		// A probe pulled from its pot reads near zero.
		return &storage.StoredReading{SensorKey: k, Value: 1, ReadAt: now, Quality: storage.QualityOutOfMedia}
	}
	flagged := map[string]bool{}
	if got := DryTransitions(flagged, rules, latest, now); len(got) != 0 || len(flagged) != 0 {
		t.Fatalf("crossed %v flagged %v from readings that should be ignored", got, flagged)
	}
}

func TestDryTransitionsWithoutRecoveredAboveClearsAtTrigger(t *testing.T) {
	now := time.Now()
	rules := []storage.MoistureRule{{ZoneKey: "zone_1", SensorKey: "s1", TriggerBelow: 25}}
	v := 20.0
	latest := func(k string) *storage.StoredReading {
		return &storage.StoredReading{SensorKey: k, Value: v, ReadAt: now}
	}
	flagged := map[string]bool{}
	if got := DryTransitions(flagged, rules, latest, now); len(got) != 1 {
		t.Fatalf("fell below: crossed %v", got)
	}
	v = 25
	DryTransitions(flagged, rules, latest, now)
	if flagged["zone_1"] {
		t.Fatal("with no recovered_above the trigger itself is the recovery line")
	}
}

func TestDryTickSendsShelfPush(t *testing.T) {
	repo := openRepo(t)
	_ = repo.Upsert(storage.PushSubscription{Username: "a", Endpoint: "https://p/1", P256dh: "k", Auth: "a", PrefsJSON: `{}`})
	fs := &fakeSender{}
	rd := &fakeReadings{v: map[string]float64{"s1": 30}}
	zones := fakeZones{{ZoneKey: "zone_4", Name: "Shelf 4", ConfigJSON: `{"species_list":[{"name":"Agarita"}]}`}}
	s := New(Deps{Subs: repo, Hub: bus.New(), Zones: zones,
		Rules:    fakeRules{[]storage.MoistureRule{{ZoneKey: "zone_4", SensorKey: "s1", TriggerBelow: 25}}},
		Readings: rd, Log: zerolog.Nop()})
	s.sendFn = fs.fn
	ctx := context.Background()

	rd.set("s1", 10)
	s.dryTick(ctx) // first tick records the shelf as already dry: no push
	if n := fs.count(); n != 0 {
		t.Fatalf("first tick pushed %d", n)
	}
	rd.set("s1", 30)
	s.dryTick(ctx)
	rd.set("s1", 12)
	s.dryTick(ctx)
	fs.wait(t, 1)
	fs.mu.Lock()
	defer fs.mu.Unlock()
	m := fs.sent[0]
	if m.Title != "Shelf 4 dry" || m.Category != CatDry || m.Tag != "dry-zone_4" {
		t.Errorf("push = %+v", m)
	}
	if m.Body != "Agarita · 12 %VWC, band starts at 25 %" {
		t.Errorf("body = %q", m.Body)
	}
}
