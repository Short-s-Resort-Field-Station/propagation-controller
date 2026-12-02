package api

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/rs/zerolog"

	"propagation-controller/internal/addons"
	"propagation-controller/internal/auth"
	"propagation-controller/internal/bus"
	"propagation-controller/internal/devices"
	"propagation-controller/internal/devices/sensors"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/irrigation"
	"propagation-controller/internal/lighting"
	"propagation-controller/internal/notify"
	"propagation-controller/internal/safety"
	"propagation-controller/internal/storage"
)

// Server is the HTTP layer: the dependencies it was built with and when it
// started.
type Server struct {
	Deps
	startedAt time.Time
	// See limits.go.
	logins         *loginLimiter
	anonymousReads chan struct{}
}

type Deps struct {
	Manager    *devices.Manager
	Sensors    *sensors.Service
	Safety     *safety.Supervisor
	Irrigation *irrigation.Engine
	Lighting   *lighting.Service
	Fans       *lighting.Service
	// PowerOff powers the controller down after the unit is made safe (nil =
	// log only, e.g. simulation).
	PowerOff     func() error
	Auth         *auth.Service
	Bus          *bus.Hub
	Moisture     *storage.MoistureRuleRepo
	Schedules    *storage.ScheduleRepo
	Aggregates   *storage.AggregateRepo
	EventHistory *storage.EventRepo // reads the event log; EventLog writes it
	Actions      *storage.RelayActionRepo
	Readings     *storage.ReadingRepo
	Devices      *storage.DeviceRepo
	Settings     *storage.SettingsRepo
	Zones        *storage.ZoneRepo
	Cycles       *storage.CycleRepo
	Profiles     *storage.SpeciesProfileRepo
	Batches      *storage.BatchRepo
	// Addons is the add-on list (docs/ADDONS.md); nil means none.
	Addons     *addons.Registry
	EventLog   *eventlog.Logger
	Push       *notify.Service
	PushRepo   *storage.PushRepo
	DB         *sql.DB
	Log        zerolog.Logger
	Simulation bool
}

func NewRouter(d Deps) http.Handler {
	return withPublicPrefix(newRouter(d))
}

// newRouter builds the route table; split from NewRouter so a test can walk it.
func newRouter(d Deps) chi.Router {
	s := &Server{Deps: d, startedAt: time.Now(), logins: newLoginLimiter(),
		anonymousReads: make(chan struct{}, anonymousReadsAtOnce)}

	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(s.requestLogger)
	// An add-on's prefix goes to the add-on before any route or role gate.
	r.Use(s.addonProxy)

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(s.authMiddleware)

		r.Get("/auth/session", s.handleAuthSession)
		r.Post("/auth/setup", s.handleAuthSetup)
		r.Post("/auth/login", s.handleAuthLogin)
		r.Post("/auth/logout", s.handleAuthLogout)
		// Web Push: phone notifications for signed-in operators.
		r.Get("/push/vapid", s.handlePushVAPID)
		r.Post("/push/subscriptions/lookup", s.handlePushLookup)
		r.Put("/push/subscriptions", s.handlePushUpsert)
		r.Delete("/push/subscriptions", s.handlePushDelete)
		r.Post("/push/subscriptions/test", s.handlePushTest)
		r.Get("/users", s.handleListUsers)
		r.Post("/users", s.handleCreateUser)
		r.Patch("/users/{username}", s.handleUpdateUser)
		r.Delete("/users/{username}", s.handleDeleteUser)

		r.Get("/health", s.handleHealth)

		// Add-ons: the list the dashboard builds its tabs from, and the door
		// an add-on on this box writes events through.
		r.Get("/addons", s.handleListAddons)
		r.Post("/addons/{name}/events", s.handleAddonEvent)

		r.Get("/relays", s.handleListRelays)
		r.Get("/relays/{channel}", s.handleGetRelay)
		r.Post("/relays/{channel}/set", s.handleSetRelay)
		r.Post("/relays/all-off", s.handleAllOff)
		r.Post("/system/shutdown", s.handleSystemShutdown)
		r.Get("/system/box", s.handleBox)

		r.Get("/devices", s.handleListDevices)

		r.Get("/sensors", s.handleListSensors)
		r.Get("/sensors/{key}", s.handleGetSensor)
		r.Get("/sensors/{key}/latest", s.handleSensorLatest)
		r.Get("/sensors/{key}/readings", s.handleSensorReadings)
		r.Post("/sensors/{key}/poll", s.handleSensorPoll)
		r.Patch("/sensors/{key}/config", s.handleSensorConfig)

		r.Get("/diagnostics/modbus", s.handleModbusDiagnostics)
		r.Post("/diagnostics/modbus/scan", s.handleModbusScan)

		r.Get("/irrigation/zones", s.handleListZones)
		r.Get("/irrigation/zones/{zone_key}", s.handleGetZone)
		r.Patch("/irrigation/zones/{zone_key}", s.handlePatchZone)
		r.Post("/irrigation/zones/{zone_key}/run", s.handleRunZone)
		r.Post("/irrigation/zones/{zone_key}/drain", s.handleDrainZone)
		r.Post("/irrigation/zones/{zone_key}/stop", s.handleStopZone)
		r.Get("/irrigation/cycles", s.handleListCycles)
		r.Get("/irrigation/cycles/{cycle_id}", s.handleGetCycle)
		r.Get("/irrigation/zones/{zone_key}/moisture-control", s.handleGetMoistureControl)
		r.Put("/irrigation/zones/{zone_key}/moisture-control", s.handlePutMoistureControl)

		r.Get("/schedules", s.handleListSchedules)
		r.Get("/schedules/{schedule_key}", s.handleGetSchedule)
		r.Post("/schedules", s.handleCreateSchedule)
		r.Put("/schedules/{schedule_key}", s.handlePutSchedule)
		r.Delete("/schedules/{schedule_key}", s.handleDeleteSchedule)

		r.Get("/lighting/status", s.handleLightingStatus)
		r.Post("/lighting/on", s.handleLightingOn)
		r.Post("/lighting/off", s.handleLightingOff)
		r.Post("/lighting/auto", s.handleLightingAuto)
		r.Post("/lighting/override", s.handleLightingOverride)
		r.Get("/lighting/schedule", s.handleGetLightingSchedule)
		r.Put("/lighting/schedule", s.handlePutLightingSchedule)
		// Circulation fans: same scheduler as the lights, own relay/rows.
		r.Get("/fans/status", s.handleFanStatus)
		r.Post("/fans/on", s.handleFanOn)
		r.Post("/fans/off", s.handleFanOff)
		r.Post("/fans/auto", s.handleFanAuto)
		r.Post("/fans/override", s.handleFanOverride)
		r.Get("/fans/schedule", s.handleGetFanSchedule)
		r.Put("/fans/schedule", s.handlePutFanSchedule)

		r.Get("/species", s.handleListSpecies)
		// Species profiles CRUD (per-species, per-stage saved settings),
		// propagation batches + dated log, and the two-sheet export.
		r.Get("/batches", s.handleListBatches)
		r.Post("/batches", s.handleCreateBatch)
		r.Get("/batches/{id}", s.handleGetBatch)
		r.Patch("/batches/{id}", s.handlePatchBatch)
		r.Delete("/batches/{id}", s.handleDeleteBatch)
		r.Post("/batches/{id}/log", s.handleBatchLog)
		r.Get("/export/batches.csv", s.handleExportBatches)
		r.Get("/export/batch-log.csv", s.handleExportBatchLog)
		r.Get("/species-profiles", s.handleListSpeciesProfiles)
		r.Post("/species-profiles", s.handleCreateSpeciesProfile)
		r.Get("/species-profiles/{id}", s.handleGetSpeciesProfile)
		r.Put("/species-profiles/{id}", s.handlePutSpeciesProfile)
		r.Delete("/species-profiles/{id}", s.handleDeleteSpeciesProfile)

		r.Get("/safety/status", s.handleSafetyStatus)
		r.Post("/safety/emergency-stop", s.handleEmergencyStop)
		r.Post("/safety/reset", s.handleSafetyReset)
		r.Get("/safety/lockouts", s.handleListLockouts)
		r.Post("/safety/lockouts/{lockout_key}/clear", s.handleClearLockout)

		r.Get("/settings", s.handleGetSettings)
		r.Put("/settings", s.handlePutSettings)

		r.Get("/events", s.handleListEvents)
		r.Get("/events/stream", s.handleEventStream)
		r.Get("/relay-actions", s.handleListRelayActions)
	})

	s.uiRoutes(r)
	return r
}

// PublicPrefix is the path the whole app is also served under, so the same
// build works behind the shortsfieldstation.org/propagate reverse proxy
// (Cloudflare Worker → Tunnel → this box). The web bundle is built with
// base "/propagate/", so the kiosk and the LAN dashboard use the prefixed
// URLs too; the bare root keeps serving the API and assets for scripts, and
// the two page URLs redirect to their prefixed form.
const PublicPrefix = "/propagate"

func withPublicPrefix(app http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(PublicPrefix+"/", http.StripPrefix(PublicPrefix, app))
	mux.Handle(PublicPrefix, http.RedirectHandler(PublicPrefix+"/", http.StatusFound))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/ui/touch":
			http.Redirect(w, r, PublicPrefix+r.URL.Path, http.StatusFound)
			return
		}
		app.ServeHTTP(w, r)
	})
	return mux
}

func (s *Server) requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		s.Log.Debug().
			Str("method", r.Method).
			Str("path", r.URL.Path).
			Int("status", ww.Status()).
			Dur("duration", time.Since(start)).
			Msg("http request")
	})
}
