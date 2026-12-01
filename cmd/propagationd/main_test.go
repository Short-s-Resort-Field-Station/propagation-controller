package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/config"
	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/irrigation"
	"propagation-controller/internal/storage"
)

func TestPowerOffFunc(t *testing.T) {
	if powerOffFunc(config.Config{Simulation: true, PowerOffCmd: "true"}, zerolog.Nop()) != nil {
		t.Error("simulation must not power anything off")
	}
	if powerOffFunc(config.Config{}, zerolog.Nop()) != nil {
		t.Error("no command configured means no power-off hook")
	}
	if err := powerOffFunc(config.Config{PowerOffCmd: "true"}, zerolog.Nop())(); err != nil {
		t.Errorf("a command that succeeds: %v", err)
	}
	err := powerOffFunc(config.Config{PowerOffCmd: "echo no sudoers rule >&2; exit 1"}, zerolog.Nop())()
	if err == nil || !strings.Contains(err.Error(), "no sudoers rule") {
		t.Errorf("a failing command should report its output, got %v", err)
	}
}

// testDaemon is the daemon as main wires it, in simulation, plus the cancel
// that plays SIGTERM and a channel closed once serveUntil has returned.
type testDaemon struct {
	*daemon
	cancel context.CancelFunc
	done   chan struct{}
}

// startDaemon builds a config literal (config.Load would parse the test
// binary's flags) and runs the same start and serveUntil that run does.
func startDaemon(t *testing.T) *testDaemon {
	t.Helper()
	cfg := config.Config{
		ListenAddr: "127.0.0.1:0",
		DataDir:    t.TempDir(),
		Simulation: true,
		ModbusBaud: 4800,
	}
	ctx, cancel := context.WithCancel(context.Background())
	d, err := start(ctx, cfg, zerolog.Nop())
	if err != nil {
		cancel()
		t.Fatalf("start: %v", err)
	}
	td := &testDaemon{daemon: d, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(td.done)
		d.serveUntil(ctx)
	}()
	t.Cleanup(func() { td.stop(t) })
	return td
}

// stop cancels the context and waits for the shutdown sequence to finish.
func (td *testDaemon) stop(t *testing.T) {
	t.Helper()
	td.cancel()
	select {
	case <-td.done:
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not shut down within 15 s of the context ending")
	}
}

// waitFor polls cond until it holds or the deadline passes.
func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", timeout, what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// startFlood seeds a healthy reservoir reading, queues a long soak on zone_1
// and waits until the pump is running. It waits for the supervisor to accept
// the reservoir reading, since the first reading arrives with the sensor
// poller and the supervisor checks it once a second.
func (td *testDaemon) startFlood(t *testing.T) {
	t.Helper()
	dev, err := storage.NewDeviceRepo(td.db).GetByKey("reservoir_level")
	if err != nil || dev == nil {
		t.Fatalf("reservoir device not seeded: %v", err)
	}
	var enqErr error
	waitFor(t, 10*time.Second, "the soak to be accepted", func() bool {
		if err := td.readings.InsertBatch(dev.ID, []storage.ReadingInsert{{
			SensorKey: "reservoir_level_level", Value: 80, Unit: "%",
			Quality: "good", ReadAt: time.Now(),
		}}); err != nil {
			t.Fatalf("insert reservoir reading: %v", err)
		}
		_, enqErr = td.engine.Enqueue(irrigation.Request{
			ZoneKey: "zone_1", DurationSeconds: 600, TriggerType: "api", Reason: "test",
		})
		return enqErr == nil
	})
	waitFor(t, 10*time.Second, "zone_1 to flood", func() bool {
		st := td.engine.Status()
		return st.Active != nil && st.Active.ZoneKey == "zone_1" && st.Active.State == irrigation.StateFlooding
	})
	if s, _ := td.ctrl.GetChannel(context.Background(), devices.PumpChannel); s != relay.On {
		t.Fatalf("pump = %s while flooding, want on", s)
	}
}

// requireSafeOff checks every safe-off channel on the relay board itself.
func (td *testDaemon) requireSafeOff(t *testing.T) {
	t.Helper()
	states, err := td.ctrl.GetAll(context.Background())
	if err != nil {
		t.Fatalf("read relay board: %v", err)
	}
	for _, ch := range devices.SafeOffChannels() {
		if states[ch] != relay.Off {
			t.Errorf("relay %d = %s, want off", ch, states[ch])
		}
	}
}

func TestDaemonServesHealth(t *testing.T) {
	td := startDaemon(t)

	url := "http://" + td.addr.String() + "/api/v1/health"
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", url, resp.StatusCode)
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	// Simulated relay board, simulated bus and an open database read as ok.
	if body.Status != "ok" {
		t.Errorf("health status = %q, want ok", body.Status)
	}
}

// An e-stop from the supervisor must reach the engine through the hook main
// registers: the active soak is aborted and the queue is empty by the time
// EmergencyStop returns. Without the hook the queued soak would stay queued.
func TestDaemonEmergencyStopAbortsCycle(t *testing.T) {
	td := startDaemon(t)
	td.startFlood(t)
	if _, err := td.engine.Enqueue(irrigation.Request{
		ZoneKey: "zone_2", DurationSeconds: 60, TriggerType: "api", Reason: "test",
	}); err != nil {
		t.Fatalf("queue zone_2 behind zone_1: %v", err)
	}

	td.supervisor.EmergencyStop(context.Background(), "test", "test e-stop")

	if st := td.engine.Status(); len(st.Queue) != 0 {
		t.Fatalf("queue survived the e-stop: %+v", st.Queue)
	}
	waitFor(t, 10*time.Second, "the zone_1 cycle to end", func() bool {
		return td.engine.Status().Active == nil
	})
	cycles, err := td.cycles.List("zone_1", 5)
	if err != nil || len(cycles) == 0 {
		t.Fatalf("zone_1 cycles: %v, %+v", err, cycles)
	}
	c := cycles[0]
	if c.Result != storage.CycleAborted {
		t.Errorf("cycle result = %q, want %q", c.Result, storage.CycleAborted)
	}
	if c.AbortReason == nil || !strings.Contains(*c.AbortReason, "safety_supervisor") {
		t.Errorf("abort reason = %v, want the supervisor's stop-all", c.AbortReason)
	}
	if zone2, _ := td.cycles.List("zone_2", 5); len(zone2) != 0 {
		t.Errorf("the queued zone_2 soak ran after the e-stop: %+v", zone2)
	}
	td.requireSafeOff(t)
}

// Cancelling the context (SIGTERM in main) mid-soak shuts down cleanly: the
// engine is idle and every safe-off relay is off on the board.
func TestDaemonShutdownLeavesRelaysSafe(t *testing.T) {
	td := startDaemon(t)
	td.startFlood(t)

	td.stop(t)

	// StopAll signals the worker; it records the aborted cycle a moment
	// later (its drain ends at once, the daemon context being cancelled).
	// The relays are already off whatever it is doing.
	deadline := time.Now().Add(5 * time.Second)
	for st := td.engine.Status(); st.Active != nil || len(st.Queue) != 0; st = td.engine.Status() {
		if time.Now().After(deadline) {
			t.Fatalf("engine not idle after shutdown: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	td.requireSafeOff(t)
	if _, err := http.Get("http://" + td.addr.String() + "/api/v1/health"); err == nil {
		t.Error("the API still answers after shutdown")
	}
}
