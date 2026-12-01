package notify

import (
	"testing"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/storage"
)

func TestWeekDue(t *testing.T) {
	loc := time.FixedZone("CST", -6*3600)
	at := func(s string) time.Time { v, _ := time.ParseInLocation("2006-01-02 15:04", s, loc); return v }
	// 2026-11-16 is a Monday.
	if _, _, _, due := WeekDue(at("2026-11-16 07:59"), "2026-11-09"); due {
		t.Error("before 08:00 on Monday is too early")
	}
	key, from, to, due := WeekDue(at("2026-11-16 08:00"), "2026-11-09")
	if !due || key != "2026-11-16" {
		t.Fatalf("Monday 08:00: key %q due %v", key, due)
	}
	if from.Format(weekLayout) != "2026-11-09" || to.Format(weekLayout) != "2026-11-16" {
		t.Errorf("week = %s..%s, want the Monday-to-Monday before", from.Format(weekLayout), to.Format(weekLayout))
	}
	if _, _, _, due := WeekDue(at("2026-11-16 09:00"), "2026-11-16"); due {
		t.Error("a week already sent is not sent again")
	}
	// The box was off on Monday: Wednesday still owes this week's message.
	if key, _, _, due := WeekDue(at("2026-11-18 14:00"), "2026-11-09"); !due || key != "2026-11-16" {
		t.Errorf("Wednesday catch-up: key %q due %v", key, due)
	}
	// Sunday belongs to the week that began the Monday before.
	if key, _, _, _ := WeekDue(at("2026-11-22 23:00"), ""); key != "2026-11-16" {
		t.Errorf("Sunday key = %q", key)
	}
}

func TestWeeklyText(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	body, ok := WeeklyText([]WeeklyShelf{
		{Name: "Shelf 1", Batch: "M-07", Waterings: 3, Low: f(24.4), High: f(41.2)},
		{Name: "Shelf 2"}, // nothing measured: left out
		{Name: "Shelf 3", Waterings: 1},
	})
	want := "Shelf 1 (M-07): 3 waterings, moisture 24–41%. Shelf 3: 1 watering."
	if !ok || body != want {
		t.Errorf("body = %q, want %q", body, want)
	}
	if _, ok := WeeklyText([]WeeklyShelf{{Name: "Shelf 1"}}); ok {
		t.Error("a week with nothing measured sends nothing")
	}
}

type fakeZones []storage.Zone

func (f fakeZones) List() ([]storage.Zone, error) { return f, nil }

type fakeWeek struct {
	batches []storage.Batch
	conds   map[string]storage.ShelfConditions
}

func (f fakeWeek) List() ([]storage.Batch, error) { return f.batches, nil }
func (f fakeWeek) Conditions(zoneKey string, _, _ time.Time) (storage.ShelfConditions, error) {
	return f.conds[zoneKey], nil
}

// weeklyShelves names each shelf's newest batch (the list is newest first)
// and carries the measured conditions through.
func TestWeeklyShelves(t *testing.T) {
	s := New(Deps{Keys: Keys{}, Subs: nil, Hub: nil, Zones: fakeZones{{ZoneKey: "zone_1", Name: "Shelf 1"}, {ZoneKey: "zone_2", Name: "Shelf 2"}}, Rules: nil, Readings: nil, Maintenance: nil, Log: zerolog.Nop()})
	lo, hi := 28.5, 47.5
	src := fakeWeek{
		batches: []storage.Batch{{BatchCode: "B-NEW", ZoneKey: "zone_1"}, {BatchCode: "B-OLD", ZoneKey: "zone_1"}, {BatchCode: "B-OFF"}},
		conds:   map[string]storage.ShelfConditions{"zone_1": {Waterings: 3, MoistureLow: &lo, MoistureHigh: &hi}},
	}
	got, err := s.weeklyShelves(src, time.Now().Add(-7*24*time.Hour), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Batch != "B-NEW" || got[0].Waterings != 3 || *got[0].Low != 28.5 || got[1].Batch != "" || got[1].Waterings != 0 {
		t.Fatalf("weekly shelves = %+v", got)
	}
}
