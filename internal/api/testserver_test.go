package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog"

	"propagation-controller/internal/addons"
	"propagation-controller/internal/auth"
	"propagation-controller/internal/bus"
	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/modbus"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/devices/sensors"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/irrigation"
	"propagation-controller/internal/lighting"
	"propagation-controller/internal/notify"
	"propagation-controller/internal/safety"
	"propagation-controller/internal/storage"
)

// newGuardServer builds just enough of a Server (mock relays, supervisor,
// engine) to exercise the handler guard rails without the full router.
func newGuardServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := storage.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	deviceRepo := storage.NewDeviceRepo(db)
	readings := storage.NewReadingRepo(db)
	settings := storage.NewSettingsRepo(db)
	eventLog := eventlog.New(zerolog.Nop(), storage.NewEventRepo(db), nil)

	mgr := devices.NewManager(devices.Deps{Controller: relay.NewMock(), Driver: "mock", Actions: storage.NewRelayActionRepo(db), Devices: deviceRepo, Events: eventLog, Simulation: true})
	if err := mgr.Start(context.Background()); err != nil {
		t.Fatalf("manager start: %v", err)
	}
	deviceRepo.Upsert(storage.Device{DeviceKey: "reservoir_level", Name: "Reservoir", Type: "reservoir_sensor", Driver: "generic_modbus", ConfigJSON: "{}", Status: "simulated"})
	dev, _ := deviceRepo.GetByKey("reservoir_level")
	cfg := safety.DefaultConfig()
	cfg.SensorStaleAfterSeconds = 3600
	body, _ := json.Marshal(cfg)
	settings.Set("safety", string(body))
	readings.InsertBatch(dev.ID, []storage.ReadingInsert{
		{SensorKey: "reservoir_level_level", Value: 80, Unit: "%", Quality: "good", ReadAt: time.Now()},
	})

	sup := safety.NewSupervisor(safety.Deps{Manager: mgr, Readings: readings, Settings: settings, Events: eventLog, Log: zerolog.Nop(), Interval: 20 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("supervisor start: %v", err)
	}
	zones := storage.NewZoneRepo(db)
	engine := irrigation.NewEngine(irrigation.EngineDeps{Manager: mgr, Safety: sup, Zones: zones, Moisture: storage.NewMoistureRuleRepo(db), Cycles: storage.NewCycleRepo(db), Readings: readings, Events: eventLog, Log: zerolog.Nop(), ReservoirSensorKey: "reservoir_level_level", Hub: nil})
	if err := engine.SeedDefaults(); err != nil {
		t.Fatalf("seed zones: %v", err)
	}
	engine.Start(ctx)
	t.Cleanup(func() { engine.StopAll(context.Background(), "test") })

	s := &Server{Deps: Deps{Manager: mgr, Safety: sup, Irrigation: engine, EventLog: eventLog, Log: zerolog.Nop()}}
	r := chi.NewRouter()
	r.Post("/relays/{channel}/set", s.handleSetRelay)
	r.Post("/diagnostics/modbus/scan", s.handleModbusScan)
	r.Post("/system/shutdown", s.handleSystemShutdown)
	r.Post("/irrigation/zones/{zone_key}/run", s.handleRunZone)
	r.Post("/irrigation/zones/{zone_key}/drain", s.handleDrainZone)
	r.Post("/irrigation/zones/{zone_key}/stop", s.handleStopZone)
	s.Zones = zones
	s.Moisture = storage.NewMoistureRuleRepo(db)
	return s, r
}

func post(h http.Handler, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func waitFlooding(t *testing.T, engine *irrigation.Engine) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st := engine.Status(); st.Active != nil && st.Active.State == irrigation.StateFlooding {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("cycle never reached flooding")
}

func waitIdle(t *testing.T, engine *irrigation.Engine) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st := engine.Status(); st.Active == nil && len(st.Queue) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("engine never went idle")
}

// fullServer is the whole API behind newRouter, wired the way propagationd
// wires it: a migrated SQLite database, the mock relay board and Modbus bus,
// a started safety supervisor and sensor service, the event hub, sign-in and
// Web Push. The lighting and fan schedulers are built but not started, so no
// scheduled transition moves a relay under a test. The irrigation engine is
// built but not started either; a test that needs cycles to run calls
// startEngine.
type fullServer struct {
	h          http.Handler
	db         *sql.DB
	relay      *relay.Mock
	modbus     *modbus.MockBus
	hub        *bus.Hub
	auth       *auth.Service
	safety     *safety.Supervisor
	engine     *irrigation.Engine
	lights     *lighting.Service
	fans       *lighting.Service
	eventLog   *eventlog.Logger
	events     *storage.EventRepo
	readings   *storage.ReadingRepo
	aggregates *storage.AggregateRepo
	devices    *storage.DeviceRepo
	schedules  *storage.ScheduleRepo
	pushRepo   *storage.PushRepo
	// addons starts with the shelf cameras configured as on the unit
	// (upstream closed); setAddons replaces the list.
	addons     *addons.Registry
	addonsPath string
}

func newFullServer(t *testing.T) *fullServer {
	t.Helper()
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := storage.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// Cancelled before the database closes (cleanups run last-in first-out).
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	f := &fullServer{
		db: db, relay: relay.NewMock(), modbus: modbus.NewMockBus(), hub: bus.New(),
		events: storage.NewEventRepo(db), readings: storage.NewReadingRepo(db),
		aggregates: storage.NewAggregateRepo(db), devices: storage.NewDeviceRepo(db),
		schedules: storage.NewScheduleRepo(db), pushRepo: storage.NewPushRepo(db),
	}
	settings := storage.NewSettingsRepo(db)
	zones, cycles := storage.NewZoneRepo(db), storage.NewCycleRepo(db)
	moisture := storage.NewMoistureRuleRepo(db)
	f.eventLog = eventlog.New(zerolog.Nop(), f.events, f.hub)

	mgr := devices.NewManager(devices.Deps{Controller: f.relay, Driver: "mock", Actions: storage.NewRelayActionRepo(db), Devices: f.devices, Events: f.eventLog, Simulation: true, Hub: f.hub})
	if err := mgr.Start(ctx); err != nil {
		t.Fatalf("manager start: %v", err)
	}
	if err := f.modbus.Open(ctx); err != nil {
		t.Fatalf("modbus open: %v", err)
	}
	sensorSvc := sensors.NewService(sensors.Deps{Bus: f.modbus, Readings: f.readings, Devices: f.devices, Events: f.eventLog, Log: zerolog.Nop(), Simulation: true, Hub: f.hub})
	if err := sensorSvc.EnsureDefaults(); err != nil {
		t.Fatalf("seed sensors: %v", err)
	}
	// A fresh reservoir reading and a long stale window keep the supervisor
	// from latching anything on its own while a test runs.
	cfg := safety.DefaultConfig()
	cfg.SensorStaleAfterSeconds = 3600
	body, _ := json.Marshal(cfg)
	settings.Set("safety", string(body))
	if dev, _ := f.devices.GetByKey("reservoir_level"); dev != nil {
		f.readings.InsertBatch(dev.ID, []storage.ReadingInsert{
			{SensorKey: "reservoir_level_level", Value: 80, Unit: "%", Quality: "good", ReadAt: time.Now()},
		})
	}
	if err := sensorSvc.Start(ctx); err != nil {
		t.Fatalf("sensors start: %v", err)
	}
	f.safety = safety.NewSupervisor(safety.Deps{Manager: mgr, Readings: f.readings, Settings: settings, Events: f.eventLog, Log: zerolog.Nop(), Interval: 20 * time.Millisecond})
	if err := f.safety.Start(ctx); err != nil {
		t.Fatalf("supervisor start: %v", err)
	}
	engine := irrigation.NewEngine(irrigation.EngineDeps{Manager: mgr, Safety: f.safety, Zones: zones, Moisture: moisture, Cycles: cycles, Readings: f.readings, Events: f.eventLog, Log: zerolog.Nop(), ReservoirSensorKey: "reservoir_level_level", Hub: f.hub})
	f.engine = engine
	if err := engine.SeedDefaults(); err != nil {
		t.Fatalf("seed zones: %v", err)
	}
	schedDeps := lighting.Deps{Manager: mgr, Safety: f.safety, Schedules: f.schedules, Settings: settings,
		Events: f.eventLog, Log: zerolog.Nop(), Interval: time.Hour}
	f.lights = lighting.NewService(schedDeps)
	f.fans = lighting.NewFanService(schedDeps)
	for _, svc := range []*lighting.Service{f.lights, f.fans} {
		if err := svc.EnsureDefault("America/Chicago"); err != nil {
			t.Fatalf("seed schedule: %v", err)
		}
	}
	keys, err := notify.LoadOrCreateKeys(dir)
	if err != nil {
		t.Fatalf("vapid keys: %v", err)
	}
	push := notify.New(notify.Deps{Keys: keys, Subs: f.pushRepo, Hub: nil, Zones: zones, Rules: moisture, Readings: f.readings, Maintenance: nil, Log: zerolog.Nop()})
	f.auth = auth.NewService(storage.NewUserRepo(db), storage.NewSessionRepo(db), f.eventLog)
	f.addonsPath = filepath.Join(dir, "addons.json")
	f.addons = addons.New(addons.Options{Path: f.addonsPath, Routes: ControllerRoutes(), Events: f.eventLog, Log: zerolog.Nop()})
	f.setAddons(t, addons.Addon{Name: "vision", Title: "Cameras", Prefix: "/api/v1/vision",
		Upstream: "http://127.0.0.1:1", Tab: "/api/v1/vision/ui/tab.js"})

	f.h = newRouter(Deps{
		Manager: mgr, Sensors: sensorSvc, Safety: f.safety, Irrigation: engine,
		Lighting: f.lights, Fans: f.fans, Auth: f.auth, Bus: f.hub,
		Moisture: moisture, Schedules: f.schedules, Aggregates: f.aggregates, EventHistory: f.events,
		Actions: storage.NewRelayActionRepo(db), Readings: f.readings, Devices: f.devices,
		Settings: settings, Zones: zones, Cycles: cycles, Profiles: storage.NewSpeciesProfileRepo(db),
		Batches: storage.NewBatchRepo(db), Addons: f.addons, EventLog: f.eventLog, Push: push, PushRepo: f.pushRepo,
		DB: db, Log: zerolog.Nop(), Simulation: true,
	})
	return f
}

// setAddons writes addons.json with these entries and reloads the list,
// as a SIGHUP does on the unit.
func (f *fullServer) setAddons(t *testing.T, list ...addons.Addon) {
	t.Helper()
	b, _ := json.Marshal(addons.File{Addons: list})
	if err := os.WriteFile(f.addonsPath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.addons.Reload(); err != nil {
		t.Fatal(err)
	}
}

// startEngine runs the irrigation engine's worker until the test ends.
func (f *fullServer) startEngine(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	f.engine.Start(ctx)
	t.Cleanup(func() {
		f.engine.StopAll(context.Background(), "test")
		cancel()
	})
}

// signIn creates an account with the given role (the first one through
// first-boot setup, as on a real unit) and returns its session token.
func (f *fullServer) signIn(t *testing.T, username, role string) string {
	t.Helper()
	const password = "correct horse battery"
	var err error
	if f.auth.SetupRequired() {
		if role != auth.RoleAdmin {
			t.Fatalf("the first account is always a Steward; asked for %q", role)
		}
		err = f.auth.Setup(username, password)
	} else {
		err = f.auth.CreateUser(username, password, role)
	}
	if err != nil {
		t.Fatalf("create %s: %v", username, err)
	}
	_, token, err := f.auth.Login(username, password)
	if err != nil {
		t.Fatalf("login %s: %v", username, err)
	}
	return token
}

// call sends one API request (path below /api/v1) from the given address,
// with a session cookie when token is set.
func (f *fullServer) call(method, path, from, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.RemoteAddr = from
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w
}

// decode unmarshals a response body into v, failing the test on bad JSON.
func decode(t *testing.T, w *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
}

// eventsOfType returns the logged events of one type, newest first.
func (f *fullServer) eventsOfType(t *testing.T, typ string) []storage.Event {
	t.Helper()
	list, err := f.events.List(storage.EventFilter{EventType: typ, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// httptestRequest is a bodiless request from the given address, for tests
// that need to set headers before serving it.
func httptestRequest(method, target, from string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	req.RemoteAddr = from
	return req
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// Remote addresses for requests built by hand: 127.0.0.1 with no forwarding
// headers is the rack console (a Steward); any other address is an
// anonymous visitor.
const rack, visitor = "127.0.0.1:5000", "203.0.113.9:5000"

func doJSON(h http.Handler, method, path, from, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.RemoteAddr = from
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}
