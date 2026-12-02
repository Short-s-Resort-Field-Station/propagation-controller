package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // photoperiod must not fall back to UTC on a box without zoneinfo

	"propagation-controller/internal/addons"
	"propagation-controller/internal/api"
	"propagation-controller/internal/auth"
	"propagation-controller/internal/automation"
	"propagation-controller/internal/bus"
	"propagation-controller/internal/config"
	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/modbus"
	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/devices/sensors"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/irrigation"
	"propagation-controller/internal/lighting"
	"propagation-controller/internal/logging"
	"propagation-controller/internal/notify"
	"propagation-controller/internal/retention"
	"propagation-controller/internal/safety"
	"propagation-controller/internal/storage"
	"propagation-controller/internal/version"

	"github.com/rs/zerolog"
)

func main() {
	cfg := config.Load()
	log := logging.New(cfg.LogLevel, cfg.LogPretty)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, cfg, log)
	stop()
	if err != nil {
		// run has already logged the failure at fatal level.
		os.Exit(1)
	}
}

// run starts the daemon, serves until ctx ends, then shuts down in order.
// A startup failure is logged at fatal level and returned; the caller exits.
func run(ctx context.Context, cfg config.Config, log zerolog.Logger) error {
	d, err := start(ctx, cfg, log)
	if err != nil {
		return err
	}
	d.serveUntil(ctx)
	return nil
}

// daemon holds the running services that shutdown and the tests need.
type daemon struct {
	log        zerolog.Logger
	db         *sql.DB
	ctrl       relay.Controller
	mgr        *devices.Manager
	modbusBus  modbus.Bus
	supervisor *safety.Supervisor
	engine     *irrigation.Engine
	readings   *storage.ReadingRepo
	cycles     *storage.CycleRepo
	eventLog   *eventlog.Logger
	srv        *http.Server
	addr       net.Addr // where the API listens, resolved (":0" becomes a real port)
}

// fatal logs a startup failure at fatal level without exiting, so the
// deferred closes in start still run, and returns err for run to pass up.
func fatal(log zerolog.Logger, err error) *zerolog.Event {
	return log.WithLevel(zerolog.FatalLevel).Err(err)
}

// start builds and starts every service in the startup order of spec §12.2
// and returns once the API is listening. On error, what it opened is closed.
func start(ctx context.Context, cfg config.Config, log zerolog.Logger) (_ *daemon, err error) {
	log.Info().
		Str("version", version.Version).
		Bool("simulation", cfg.Simulation).
		Str("listen", cfg.ListenAddr).
		Msg("propagationd starting")

	if err := cfg.EnsureDataDir(); err != nil {
		fatal(log, err).Str("dir", cfg.DataDir).Msg("cannot create data directory")
		return nil, err
	}

	// Startup sequence per spec §12.2: database, logger, config, relay
	// controller, safe relay state, then API.
	db, err := storage.Open(cfg.DatabasePath())
	if err != nil {
		fatal(log, err).Str("path", cfg.DatabasePath()).Msg("cannot open database")
		return nil, err
	}
	defer func() {
		if err != nil {
			db.Close()
		}
	}()
	if err := storage.Migrate(db); err != nil {
		fatal(log, err).Msg("database migration failed")
		return nil, err
	}

	events := storage.NewEventRepo(db)
	actions := storage.NewRelayActionRepo(db)
	deviceRepo := storage.NewDeviceRepo(db)
	readingRepo := storage.NewReadingRepo(db)
	settingsRepo := storage.NewSettingsRepo(db)
	hub := bus.New()
	eventLog := eventlog.New(log, events, hub)

	var ctrl relay.Controller
	driverName := "numato_usb"
	if cfg.Simulation {
		ctrl = relay.NewMock()
		driverName = "mock"
	} else {
		port := cfg.RelayPort
		if port == "" {
			port, err = relay.DetectNumatoPort()
			if err != nil {
				log.Error().Err(err).Msg("relay port autodetection failed; running degraded (set -relay-port)")
				port = "/dev/ttyACM0"
			}
		}
		log.Info().Str("port", port).Msg("using relay serial port")
		ctrl = relay.NewNumatoUSB(port)
	}

	mgr := devices.NewManager(devices.Deps{
		Controller: ctrl,
		Driver:     driverName,
		Actions:    actions,
		Devices:    deviceRepo,
		Events:     eventLog,
		Simulation: cfg.Simulation,
		Hub:        hub,
	})
	if err := mgr.Start(ctx); err != nil {
		// Degraded but alive: the API and diagnostics still work so the
		// operator can see what is wrong (spec: relay offline suspends
		// automation, not the whole appliance).
		log.Error().Err(err).Msg("relay controller unavailable; API running degraded")
	}

	var modbusBus modbus.Bus
	if cfg.Simulation {
		modbusBus = modbus.NewMockBus()
	} else {
		port := cfg.ModbusPort
		if port == "" {
			port, err = modbus.DetectRS485Port()
			if err != nil {
				log.Error().Err(err).Msg("RS485 port autodetection failed; running degraded (set -modbus-port)")
				port = "/dev/ttyUSB0"
			}
		}
		log.Info().Str("port", port).Int("baud", cfg.ModbusBaud).Msg("using RS485 serial port")
		modbusBus = modbus.NewRTUBus(port, cfg.ModbusBaud)
	}
	if err := modbusBus.Open(ctx); err != nil {
		log.Error().Err(err).Msg("modbus bus unavailable; sensor polling degraded")
	}
	defer func() {
		if err != nil {
			modbusBus.Close()
		}
	}()
	sensorSvc := sensors.NewService(sensors.Deps{Bus: modbusBus, Readings: readingRepo, Devices: deviceRepo, Events: eventLog, Log: log, Simulation: cfg.Simulation, Hub: hub})
	if err := sensorSvc.EnsureDefaults(); err != nil {
		log.Error().Err(err).Msg("failed to seed default sensors")
	}
	if err := sensorSvc.Start(ctx); err != nil {
		log.Error().Err(err).Msg("sensor service failed to start")
	}

	// Safety supervisor starts before the API accepts commands (spec §12.2).
	// The e-stop hook is registered before the supervisor's loop starts, so
	// no e-stop can fire without it.
	supervisor := safety.NewSupervisor(safety.Deps{
		Manager:  mgr,
		Readings: readingRepo,
		Settings: settingsRepo,
		Events:   eventLog,
		Log:      log,
		Interval: time.Second,
	})
	zoneRepo := storage.NewZoneRepo(db)
	cycleRepo := storage.NewCycleRepo(db)
	moistureRepo := storage.NewMoistureRuleRepo(db)
	engine := irrigation.NewEngine(irrigation.EngineDeps{
		Manager:            mgr,
		Moisture:           moistureRepo,
		Safety:             supervisor,
		Zones:              zoneRepo,
		Cycles:             cycleRepo,
		Readings:           readingRepo,
		Events:             eventLog,
		Log:                log,
		ReservoirSensorKey: "reservoir_level_level",
		Hub:                hub,
	})
	// E-stop aborts the active cycle and clears the queue before the relays
	// are forced, so the engine never sits "draining" against a closed
	// valve.
	supervisor.OnEmergencyStop(func(ctx context.Context) { engine.StopAll(ctx, "safety_supervisor") })
	if err := supervisor.Start(ctx); err != nil {
		fatal(log, err).Msg("safety supervisor failed to start")
		return nil, err
	}

	if err := engine.SeedDefaults(); err != nil {
		log.Error().Err(err).Msg("failed to seed irrigation zones")
	}
	engine.Start(ctx)

	scheduleRepo := storage.NewScheduleRepo(db)
	schedDeps := lighting.Deps{Manager: mgr, Safety: supervisor, Schedules: scheduleRepo, Settings: settingsRepo,
		Events: eventLog, Log: log, Interval: 15 * time.Second}
	lightSvc := lighting.NewService(schedDeps)
	if err := lightSvc.EnsureDefault("America/Chicago"); err != nil {
		log.Error().Err(err).Msg("failed to seed lighting schedule")
	}
	lightSvc.Start(ctx)
	fanSvc := lighting.NewFanService(schedDeps)
	if err := fanSvc.EnsureDefault("America/Chicago"); err != nil {
		log.Error().Err(err).Msg("failed to seed fan schedule")
	}
	fanSvc.Start(ctx)
	// An emergency stop switches fans (and, if so configured, lights) off;
	// after the reset they return to their schedule or override.
	supervisor.OnReset(lightSvc.Reassert)
	supervisor.OnReset(fanSvc.Reassert)

	// Phone notifications over Web Push: VAPID keys live
	// in the data dir; subscriptions in the DB; nothing else to configure.
	pushRepo := storage.NewPushRepo(db)
	vapid, err := notify.LoadOrCreateKeys(cfg.DataDir)
	if err != nil {
		fatal(log, err).Msg("web push keys")
		return nil, err
	}
	autoSvc := automation.NewService(automation.Deps{
		Engine:    engine,
		Zones:     zoneRepo,
		Cycles:    cycleRepo,
		Rules:     moistureRepo,
		Readings:  readingRepo,
		Schedules: scheduleRepo,
		Settings:  settingsRepo,
		Events:    eventLog,
		Log:       log,
		Interval:  10 * time.Second,
	})
	notifySvc := notify.New(notify.Deps{
		Keys:        vapid,
		Subs:        pushRepo,
		Hub:         hub,
		Zones:       zoneRepo,
		Rules:       moistureRepo,
		Readings:    readingRepo,
		Maintenance: autoSvc.MaintenanceActive,
		Log:         log,
	})
	notifySvc.Start(ctx)
	// Monday-morning summary of the week before.
	batchRepo := storage.NewBatchRepo(db)
	notifySvc.StartWeekly(ctx, batchRepo, settingsRepo)
	autoSvc.Start(ctx)

	aggregateRepo := storage.NewAggregateRepo(db)
	retentionSvc := retention.NewService(retention.Deps{Aggregates: aggregateRepo, Readings: readingRepo, Settings: settingsRepo, Events: eventLog, Log: log})
	retentionSvc.Start(ctx)

	// Add-ons (docs/ADDONS.md): read now, again on SIGHUP (the add-on
	// installers send one), health-checked every 15 s.
	addonReg := addons.New(addons.Options{
		Path:   cfg.AddonsPath(),
		Routes: api.ControllerRoutes(),
		Events: eventLog,
		Log:    log,
	})
	_ = addonReg.Reload() // a bad file is logged and means no add-ons
	addonReg.Start(ctx, addons.CheckInterval)
	reloadAddonsOnHangup(ctx, addonReg, log)

	authSvc := auth.NewService(storage.NewUserRepo(db), storage.NewSessionRepo(db), eventLog)

	router := api.NewRouter(api.Deps{
		Manager:      mgr,
		Sensors:      sensorSvc,
		Safety:       supervisor,
		Irrigation:   engine,
		Lighting:     lightSvc,
		Fans:         fanSvc,
		PowerOff:     powerOffFunc(cfg, log),
		Auth:         authSvc,
		Bus:          hub,
		Moisture:     moistureRepo,
		Schedules:    scheduleRepo,
		Aggregates:   aggregateRepo,
		EventHistory: events,
		Actions:      actions,
		Readings:     readingRepo,
		Devices:      deviceRepo,
		Settings:     settingsRepo,
		Zones:        zoneRepo,
		Cycles:       cycleRepo,
		Profiles:     storage.NewSpeciesProfileRepo(db),
		Batches:      batchRepo,
		Addons:       addonReg,
		EventLog:     eventLog,
		Push:         notifySvc,
		PushRepo:     pushRepo,
		DB:           db,
		Log:          log,
		Simulation:   cfg.Simulation,
	})
	srv := &http.Server{
		Addr:    cfg.ListenAddr,
		Handler: router,
		// Slow-loris protection on a box with port 80 open to the subnet;
		// no WriteTimeout because /events/stream is long-lived SSE.
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// Bound here rather than inside the serving goroutine so a test can
	// listen on ":0" and learn the port.
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		fatal(log, err).Msg("http server failed")
		return nil, err
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal().Err(err).Msg("http server failed")
		}
	}()

	eventLog.Info("startup_complete", "propagationd started", "system", map[string]any{
		"version":       version.Version,
		"simulation":    cfg.Simulation,
		"notifications": "web_push",
	})

	return &daemon{
		log:        log,
		db:         db,
		ctrl:       ctrl,
		mgr:        mgr,
		modbusBus:  modbusBus,
		supervisor: supervisor,
		engine:     engine,
		readings:   readingRepo,
		cycles:     cycleRepo,
		eventLog:   eventLog,
		srv:        srv,
		addr:       ln.Addr(),
	}, nil
}

// serveUntil blocks until ctx ends, then shuts the daemon down.
func (d *daemon) serveUntil(ctx context.Context) {
	<-ctx.Done()
	d.log.Info().Msg("shutdown signal received")

	// Order: stop taking requests, stop the engine's cycle, queue and purges,
	// then force the relays off, so nothing can switch one on after the
	// safe-off pass. The schedulers' loops have already seen ctx end.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d.srv.Shutdown(shutdownCtx)
	d.engine.StopAll(shutdownCtx, "shutdown")
	d.mgr.Shutdown(shutdownCtx)
	d.eventLog.Info("shutdown_complete", "propagationd stopped cleanly", "system", nil)
	d.modbusBus.Close()
	d.db.Close()
}

// reloadAddonsOnHangup re-reads addons.json and re-checks every add-on on
// each SIGHUP until ctx ends. Without it SIGHUP would end the daemon.
func reloadAddonsOnHangup(ctx context.Context, reg *addons.Registry, log zerolog.Logger) {
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		defer signal.Stop(hup)
		for {
			select {
			case <-ctx.Done():
				return
			case <-hup:
				log.Info().Str("path", reg.Path()).Msg("SIGHUP: reloading add-ons")
				if reg.Reload() == nil {
					reg.CheckAll(ctx)
				}
			}
		}
	}()
}

// powerOffFunc returns the shutdown hook for POST /system/shutdown: nil in
// simulation (log only), otherwise the configured command via sh -c.
func powerOffFunc(cfg config.Config, log zerolog.Logger) func() error {
	if cfg.Simulation || cfg.PowerOffCmd == "" {
		return nil
	}
	return func() error {
		log.Warn().Str("cmd", cfg.PowerOffCmd).Msg("powering off")
		out, err := exec.Command("sh", "-c", cfg.PowerOffCmd).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
}
