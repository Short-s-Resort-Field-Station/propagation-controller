package lighting

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/safety"
	"propagation-controller/internal/storage"
)

func TestEvaluate(t *testing.T) {
	chicago, _ := time.LoadLocation("America/Chicago")
	at := func(hhmm string) time.Time {
		tm, _ := time.ParseInLocation("2006-01-02 15:04", "2026-07-08 "+hhmm, chicago) // a Wednesday
		return tm
	}
	daytime := Schedule{Enabled: true, Timezone: "America/Chicago", Rule: Rule{OnTime: "06:00", OffTime: "19:30"}}
	overnight := Schedule{Enabled: true, Timezone: "America/Chicago", Rule: Rule{OnTime: "20:00", OffTime: "06:00"}}
	weekdays := Schedule{Enabled: true, Timezone: "America/Chicago",
		Rule: Rule{OnTime: "06:00", OffTime: "19:30", Days: []string{"mon", "tue", "thu"}}}

	cases := []struct {
		name string
		sch  Schedule
		at   time.Time
		want bool
	}{
		{"daytime mid-window", daytime, at("12:00"), true},
		{"daytime before on", daytime, at("05:59"), false},
		{"daytime exactly on", daytime, at("06:00"), true},
		{"daytime exactly off", daytime, at("19:30"), false},
		{"overnight late evening", overnight, at("22:00"), true},
		{"overnight early morning", overnight, at("03:00"), true},
		{"overnight midday", overnight, at("12:00"), false},
		{"day filter excludes wednesday", weekdays, at("12:00"), false},
	}
	for _, c := range cases {
		if got := evaluate(c.sch, c.at); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestScheduleValidate(t *testing.T) {
	good := Schedule{Enabled: true, Timezone: "America/Chicago", Rule: Rule{OnTime: "06:00", OffTime: "19:30"}}
	if err := good.Validate(); err != nil {
		t.Errorf("valid schedule rejected: %v", err)
	}
	bad := []Schedule{
		{Timezone: "America/Chicago", Rule: Rule{OnTime: "6am", OffTime: "19:30"}},
		{Timezone: "Mars/Olympus", Rule: Rule{OnTime: "06:00", OffTime: "19:30"}},
		{Timezone: "America/Chicago", Rule: Rule{OnTime: "06:00", OffTime: "19:30", Days: []string{"funday"}}},
	}
	for i, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("bad schedule %d accepted", i)
		}
	}
}

func newTestService(t *testing.T) (*Service, *devices.Manager, context.Context) {
	t.Helper()
	svc, mgr, ctx, _ := newTestServiceDB(t)
	return svc, mgr, ctx
}

func newTestServiceDB(t *testing.T) (*Service, *devices.Manager, context.Context, *sql.DB) {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := storage.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	eventLog := eventlog.New(zerolog.Nop(), storage.NewEventRepo(db), nil)
	mgr := devices.NewManager(devices.Deps{Controller: relay.NewMock(), Driver: "mock", Actions: storage.NewRelayActionRepo(db), Devices: storage.NewDeviceRepo(db), Events: eventLog, Simulation: true})
	if err := mgr.Start(context.Background()); err != nil {
		t.Fatalf("manager start: %v", err)
	}
	sup := safety.NewSupervisor(safety.Deps{Manager: mgr, Readings: storage.NewReadingRepo(db), Settings: storage.NewSettingsRepo(db), Events: eventLog, Log: zerolog.Nop(), Interval: time.Hour}) // effectively inert for these tests
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	sup.Start(ctx)

	svc := NewService(Deps{Manager: mgr, Safety: sup, Schedules: storage.NewScheduleRepo(db),
		Settings: storage.NewSettingsRepo(db), Events: eventLog, Log: zerolog.Nop(), Interval: manualInterval})
	return svc, mgr, ctx, db
}

// deps rebuilds the Deps a test service was made from, for a second
// instance (a restart, or the fans) over the same DB.
func (s *Service) deps() Deps {
	return Deps{Manager: s.mgr, Safety: s.safety, Schedules: s.schedules, Settings: s.settings,
		Events: s.events, Log: zerolog.Nop(), Interval: manualInterval}
}

// manualInterval keeps the service's ticker from firing during a test: the
// tests call tick themselves, so a "the loop must not do X" check covers a
// known number of ticks instead of however many a sleep happened to fit.
const manualInterval = time.Hour

// startManual does what Start does (restore the override, then one tick)
// on the test goroutine, with no ticker left running behind it.
func startManual(ctx context.Context, svc *Service) {
	svc.restoreOverride(ctx)
	svc.tick(ctx)
}

func ticks(ctx context.Context, svc *Service, n int) {
	for i := 0; i < n; i++ {
		svc.tick(ctx)
	}
}

func waitLights(t *testing.T, mgr *devices.Manager, want relay.State, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		info, err := mgr.GetRelay(context.Background(), devices.LightsChannel)
		if err == nil && info.State == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("lights never reached %q", want)
}

func TestRestoreScheduledStateAtStartupAndOverride(t *testing.T) {
	svc, mgr, ctx := newTestService(t)

	// Schedule that is ON right now (24h window minus one minute around now).
	now := time.Now()
	on := now.Add(-1 * time.Hour).Format("15:04")
	off := now.Add(1 * time.Hour).Format("15:04")
	if err := svc.PutSchedule(Schedule{Enabled: true, Timezone: "Local",
		Rule: Rule{OnTime: on, OffTime: off}}, "test"); err != nil {
		t.Fatalf("put schedule: %v", err)
	}

	svc.Start(ctx)
	// Startup restore: lights come on because the schedule says so.
	waitLights(t, mgr, relay.On, 3*time.Second)
	if st := svc.Status(ctx); st.State != "scheduled_on" {
		t.Errorf("state = %q, want scheduled_on", st.State)
	}

	// Manual off override wins over the schedule.
	if err := svc.SetOverride(ctx, "off", "manual_touch", 0); err != nil {
		t.Fatalf("override: %v", err)
	}
	waitLights(t, mgr, relay.Off, 3*time.Second)
	if st := svc.Status(ctx); st.State != "manual_off" {
		t.Errorf("state = %q, want manual_off", st.State)
	}
	// Loop must not fight the override back to scheduled state.
	ticks(ctx, svc, 5)
	info, _ := mgr.GetRelay(ctx, devices.LightsChannel)
	if info.State != relay.Off {
		t.Error("override was overridden by the schedule loop")
	}

	// Clearing returns to the scheduled state immediately.
	if err := svc.SetOverride(ctx, "auto", "manual_touch", 0); err != nil {
		t.Fatalf("clear override: %v", err)
	}
	waitLights(t, mgr, relay.On, 3*time.Second)
}

// TestOverrideSurvivesRestart (audit 2.11): with the schedule disabled and
// the lights on by hand, a new service over the same DB re-applies the
// override at Start; an override that expired while down is dropped.
func TestOverrideSurvivesRestart(t *testing.T) {
	svc, mgr, ctx := newTestService(t)
	if err := svc.PutSchedule(Schedule{Enabled: false, Timezone: "Local",
		Rule: Rule{OnTime: "06:00", OffTime: "19:30"}}, "test"); err != nil {
		t.Fatalf("put schedule: %v", err)
	}
	svc.Start(ctx)
	if err := svc.SetOverride(ctx, "on", "manual_touch", 0); err != nil {
		t.Fatalf("override: %v", err)
	}
	waitLights(t, mgr, relay.On, 3*time.Second)

	// "Power loss": the board comes up all-off and a fresh service starts.
	mgr.SetRelay(ctx, devices.LightsChannel, relay.Off, "system", "power loss", 0)
	svc2 := NewService(svc.deps())
	svc2.Start(ctx)
	waitLights(t, mgr, relay.On, 3*time.Second)
	if st := svc2.Status(ctx); st.State != "manual_on" || st.Override == nil {
		t.Errorf("state after restart = %+v, want manual_on with override", st)
	}

	// Clearing persists too.
	if err := svc2.SetOverride(ctx, "auto", "manual_touch", 0); err != nil {
		t.Fatalf("clear: %v", err)
	}
	svc3 := NewService(svc.deps())
	startManual(ctx, svc3)
	ticks(ctx, svc3, 5)
	if st := svc3.Status(ctx); st.Override != nil {
		t.Errorf("cleared override came back: %+v", st.Override)
	}

	// An override that expired during downtime is dropped on load.
	past := time.Now().Add(-time.Minute)
	body, _ := json.Marshal(Override{Mode: "on", Until: &past, Actor: "manual_web", Since: past.Add(-time.Hour)})
	svc.settings.Set(overrideKey, string(body))
	mgr.SetRelay(ctx, devices.LightsChannel, relay.Off, "system", "power loss", 0)
	svc4 := NewService(svc.deps())
	startManual(ctx, svc4)
	ticks(ctx, svc4, 5)
	if st := svc4.Status(ctx); st.Override != nil {
		t.Errorf("expired override restored: %+v", st.Override)
	}
	if info, _ := mgr.GetRelay(ctx, devices.LightsChannel); info.State != relay.Off {
		t.Error("expired override switched the lights on")
	}
}

// The fan instance must drive the fan relay and keep its own schedule and
// override rows, never touching the lights' (Austin 2026-11-10: fans on a
// schedule like the lights).
func TestFanServiceUsesOwnRelayAndRows(t *testing.T) {
	svc, _, ctx := newTestService(t)
	fans := NewFanService(svc.deps())
	if err := fans.EnsureDefault("America/Chicago"); err != nil {
		t.Fatalf("seed fan schedule: %v", err)
	}
	row, _ := svc.schedules.GetByKey(FanScheduleKey)
	if row == nil || row.Type != "fans" {
		t.Fatalf("fan schedule row missing or wrong type: %+v", row)
	}
	if err := fans.SetOverride(ctx, "on", "api", 0); err != nil {
		t.Fatalf("fan override: %v", err)
	}
	if info, _ := svc.mgr.GetRelay(ctx, devices.FansChannel); info.State != relay.On {
		t.Fatalf("fan relay = %s, want on", info.State)
	}
	if info, _ := svc.mgr.GetRelay(ctx, devices.LightsChannel); info.State == relay.On {
		t.Fatalf("lights relay turned on by the fan service")
	}
	if _, ok, _ := svc.settings.Get(FanOverrideKey); !ok {
		t.Fatalf("fan override not persisted under %s", FanOverrideKey)
	}
	if raw, ok, _ := svc.settings.Get(overrideKey); ok && raw != "null" {
		t.Fatalf("lighting override row touched by the fan service: %s", raw)
	}
}

// lastReason is the reason on the newest relay action for channel.
func lastReason(t *testing.T, db *sql.DB, channel int) string {
	t.Helper()
	actions, err := storage.NewRelayActionRepo(db).List(nil, nil, 100)
	if err != nil {
		t.Fatalf("list relay actions: %v", err)
	}
	for _, a := range actions {
		if a.RelayChannel == channel && a.Reason != nil {
			return *a.Reason
		}
	}
	t.Fatalf("no relay action on channel %d", channel)
	return ""
}

// Each instance names itself in the relay-action log: a fan override must
// not read as a lighting one.
func TestOverrideReasonUsesInstanceLabel(t *testing.T) {
	svc, _, ctx, db := newTestServiceDB(t)
	fans := NewFanService(svc.deps())

	if err := svc.SetOverride(ctx, ModeOn, "api", 0); err != nil {
		t.Fatalf("lights override: %v", err)
	}
	if got := lastReason(t, db, devices.LightsChannel); got != "manual lighting override" {
		t.Errorf("lights reason = %q", got)
	}
	if err := fans.SetOverride(ctx, ModeOn, "api", 0); err != nil {
		t.Fatalf("fan override: %v", err)
	}
	if got := lastReason(t, db, devices.FansChannel); got != "manual fans override" {
		t.Errorf("fan reason = %q, want %q", got, "manual fans override")
	}

	// And after a restart.
	fans2 := NewFanService(svc.deps())
	fans2.restoreOverride(ctx)
	if got := lastReason(t, db, devices.FansChannel); got != "manual fans override restored after restart" {
		t.Errorf("fan restore reason = %q", got)
	}
}

func TestSetOverrideRejectsUnknownMode(t *testing.T) {
	svc, _, ctx := newTestService(t)
	if err := svc.SetOverride(ctx, Mode("sideways"), "api", 0); err == nil {
		t.Fatal("unknown mode accepted")
	}
	if st := svc.Status(ctx); st.Override != nil {
		t.Errorf("unknown mode left an override: %+v", st.Override)
	}
}

// expireOverride backdates the standing override so the next tick drops it.
func expireOverride(svc *Service) {
	past := time.Now().Add(-time.Second)
	svc.mu.Lock()
	svc.override.Until = &past
	svc.mu.Unlock()
}

// An override that expires mid-run hands the relay straight back to the
// schedule, even when the schedule itself has not changed state.
func TestTickExpiredOverrideReturnsToSchedule(t *testing.T) {
	svc, mgr, ctx, db := newTestServiceDB(t)
	now := time.Now()
	if err := svc.PutSchedule(Schedule{Enabled: true, Timezone: "Local",
		Rule: Rule{OnTime: now.Add(-time.Hour).Format("15:04"), OffTime: now.Add(time.Hour).Format("15:04")}}, "test"); err != nil {
		t.Fatalf("put schedule: %v", err)
	}
	startManual(ctx, svc)
	waitLights(t, mgr, relay.On, 3*time.Second)

	if err := svc.SetOverride(ctx, ModeOff, "manual_touch", 30); err != nil {
		t.Fatalf("override: %v", err)
	}
	ticks(ctx, svc, 3) // no transition, override standing: relay left alone
	if info, _ := mgr.GetRelay(ctx, devices.LightsChannel); info.State != relay.Off {
		t.Fatal("tick fought a standing override")
	}

	expireOverride(svc)
	svc.tick(ctx)
	if info, _ := mgr.GetRelay(ctx, devices.LightsChannel); info.State != relay.On {
		t.Fatal("expired override did not hand the lights back to the schedule")
	}
	if got := lastReason(t, db, devices.LightsChannel); got != "override expired" {
		t.Errorf("reason = %q, want override expired", got)
	}
	if st := svc.Status(ctx); st.Override != nil || st.State != "scheduled_on" {
		t.Errorf("status after expiry = %+v", st)
	}
	if raw, _, _ := svc.settings.Get(overrideKey); raw != "null" {
		t.Errorf("expired override still persisted: %s", raw)
	}
}

// With the schedule disabled an expiry only drops the override; there is
// no scheduled state to return to, so the relay stays where it is.
func TestTickExpiredOverrideScheduleDisabled(t *testing.T) {
	svc, mgr, ctx := newTestService(t)
	if err := svc.PutSchedule(Schedule{Enabled: false, Timezone: "Local",
		Rule: Rule{OnTime: "06:00", OffTime: "19:30"}}, "test"); err != nil {
		t.Fatalf("put schedule: %v", err)
	}
	if err := svc.SetOverride(ctx, ModeOn, "manual_touch", 30); err != nil {
		t.Fatalf("override: %v", err)
	}
	expireOverride(svc)
	svc.tick(ctx)
	if st := svc.Status(ctx); st.Override != nil || st.State != "disabled" {
		t.Errorf("status after expiry = %+v", st)
	}
	if info, _ := mgr.GetRelay(ctx, devices.LightsChannel); info.State != relay.On {
		t.Error("expiry with no schedule switched the relay")
	}
}

// Each constructor seeds its own instance's default schedule.
func TestEnsureDefaultPerInstance(t *testing.T) {
	svc, _, _ := newTestService(t)
	fans := NewFanService(svc.deps())
	for _, c := range []struct {
		svc             *Service
		key, typ        string
		wantOn, wantOff string
	}{
		{svc, scheduleKey, "lighting", "06:00", "19:30"},
		{fans, FanScheduleKey, "fans", "13:30", "15:00"},
	} {
		if err := c.svc.EnsureDefault("America/Chicago"); err != nil {
			t.Fatalf("%s: seed: %v", c.key, err)
		}
		row, _ := svc.schedules.GetByKey(c.key)
		if row == nil || row.Type != c.typ || !row.Enabled || row.Timezone != "America/Chicago" {
			t.Fatalf("%s: row = %+v", c.key, row)
		}
		sch, err := c.svc.GetSchedule()
		if err != nil || sch.OnTime != c.wantOn || sch.OffTime != c.wantOff || len(sch.Days) != 0 {
			t.Errorf("%s: schedule = %+v, %v", c.key, sch, err)
		}
	}
}
