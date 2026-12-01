package automation

import (
	"encoding/json"
	"testing"
	"time"

	"propagation-controller/internal/storage"
)

func TestScheduleFires(t *testing.T) {
	chicago := "America/Chicago"
	loc, _ := time.LoadLocation(chicago)
	at := func(hhmm string) time.Time {
		tm, _ := time.ParseInLocation("2006-01-02 15:04:05", "2026-07-08 "+hhmm, loc) // Wednesday
		return tm
	}
	rule := ScheduleRule{ZoneKey: "zone_1", StartTime: "06:30", DurationSeconds: 60}
	weekdayRule := ScheduleRule{ZoneKey: "zone_1", StartTime: "06:30", DurationSeconds: 60,
		Days: []string{"mon", "fri"}}

	cases := []struct {
		name      string
		rule      ScheduleRule
		last, now time.Time
		want      bool
	}{
		{"boundary inside window", rule, at("06:29:50"), at("06:30:10"), true},
		{"window before start", rule, at("06:28:00"), at("06:29:50"), false},
		{"window after start", rule, at("06:30:10"), at("06:31:10"), false},
		{"long gap covers start (catch within sweep)", rule, at("06:00:00"), at("07:00:00"), true},
		{"day filter excludes wednesday", weekdayRule, at("06:29:50"), at("06:30:10"), false},
	}
	for _, c := range cases {
		if got := fires(c.rule, chicago, c.last, c.now); got != c.want {
			t.Errorf("%s: fires = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestScheduledIrrigationEndToEnd(t *testing.T) {
	f := newFixture(t)
	rule, _ := json.Marshal(ScheduleRule{ZoneKey: "zone_2", StartTime: "06:30", DurationSeconds: 1})
	loc, _ := time.LoadLocation("America/Chicago")
	if err := f.svc.schedules.Upsert(storage.ScheduleRow{ScheduleKey: "sched_zone2", Name: "Zone 2 morning", Type: "irrigation",
		Enabled: true, Timezone: "America/Chicago", RuleJSON: string(rule), MissedRunPolicy: "skip"}); err != nil {
		t.Fatalf("upsert schedule: %v", err)
	}
	// Advance the injected clock across 06:30 Chicago.
	base, _ := time.ParseInLocation("2006-01-02 15:04:05", "2026-07-08 06:29:50", loc)
	f.svc.mu.Lock()
	f.svc.lastCheck = base
	f.svc.mu.Unlock()
	f.now = base.Add(20 * time.Second) // 06:30:10
	f.insertReading(t, "reservoir_level_level", 80, time.Now())
	f.svc.Tick()

	f.waitCycles(t, "zone_2", 1, 5*time.Second)
	cycles, _ := f.cycles.List("zone_2", 5)
	if cycles[0].TriggerType != "schedule" {
		t.Errorf("trigger_type = %q, want schedule", cycles[0].TriggerType)
	}
}

// TestLargeClockGapSkipsSchedules (audit 2.10): a jump bigger than two ticks
// (NTP sync after a cold boot) must not fire every schedule it crossed.
func TestLargeClockGapSkipsSchedules(t *testing.T) {
	f := newFixture(t)
	rule, _ := json.Marshal(ScheduleRule{ZoneKey: "zone_2", StartTime: "06:30", DurationSeconds: 1})
	loc, _ := time.LoadLocation("America/Chicago")
	if err := f.svc.schedules.Upsert(storage.ScheduleRow{ScheduleKey: "sched_zone2", Name: "Zone 2 morning", Type: "irrigation",
		Enabled: true, Timezone: "America/Chicago", RuleJSON: string(rule), MissedRunPolicy: "skip"}); err != nil {
		t.Fatalf("upsert schedule: %v", err)
	}
	// Fixture interval is 1 h, so the cap is 2 h: a 5 h gap over 06:30 is a
	// missed run.
	base, _ := time.ParseInLocation("2006-01-02 15:04:05", "2026-07-08 04:00:00", loc)
	f.svc.mu.Lock()
	f.svc.lastCheck = base
	f.svc.mu.Unlock()
	f.now = base.Add(5 * time.Hour) // 09:00
	f.insertReading(t, "reservoir_level_level", 80, time.Now())
	f.svc.Tick()

	f.requireNoSoak(t)
	if cycles, _ := f.cycles.List("zone_2", 5); len(cycles) != 0 {
		t.Fatalf("schedule fired across a clock jump: %+v", cycles)
	}
	evs, _ := f.events.List(storage.EventFilter{EventType: "schedule_catchup_skipped", Limit: 5})
	if len(evs) != 1 {
		t.Errorf("want one schedule_catchup_skipped event, got %d", len(evs))
	}
	// And the window after the cap still works: 06:29:50 → 06:30:10.
	f.svc.mu.Lock()
	f.svc.lastCheck = base.Add(2*time.Hour + 29*time.Minute + 50*time.Second)
	f.svc.mu.Unlock()
	f.now = base.Add(2*time.Hour + 30*time.Minute + 10*time.Second)
	f.svc.Tick()
	f.waitCycles(t, "zone_2", 1, 5*time.Second)
}
