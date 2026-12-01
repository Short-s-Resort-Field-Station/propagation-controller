package sensors

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/bus"
	"propagation-controller/internal/devices/health"
	"propagation-controller/internal/devices/modbus"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/fault"
	"propagation-controller/internal/storage"
)

// Service owns all Modbus sensors: it seeds default configs, runs one poller
// per enabled sensor, stores readings, and tracks online/offline state.
type Service struct {
	bus        modbus.Bus
	readings   *storage.ReadingRepo
	devices    *storage.DeviceRepo
	events     *eventlog.Logger
	log        zerolog.Logger
	simulation bool

	hub *bus.Hub

	mu      sync.Mutex
	rootCtx context.Context
	pollers map[string]*poller // by device_key
}

type poller struct {
	cancel   context.CancelFunc
	deviceID int64
	cfg      Config

	mu       sync.Mutex
	failures int
	offline  bool

	// Probe-in-air tracking (see flagOutOfMedia).
	inAir       bool
	settleUntil time.Time
}

// reseatSettle is how long after a probe goes back into its pot its readings
// are still set aside — the media needs a moment to close around the tines.
const reseatSettle = 2 * time.Minute

// flagOutOfMedia marks a soil probe's readings as taken in air when its
// moisture channel reads under storage.OutOfMediaBelow (pulling a probe to
// move it must not drag the averages down or trigger a soak). The rows are still stored, with quality "out_of_media"; charts,
// aggregates and the moisture automation skip them.
func (s *Service) flagOutOfMedia(deviceKey string, p *poller, readings []Reading) {
	moisture, found := 0.0, false
	for _, rd := range readings {
		if rd.Name == "moisture" {
			moisture, found = rd.Value, true
		}
	}
	if !found {
		return
	}
	now := time.Now()
	p.mu.Lock()
	air := moisture < storage.OutOfMediaBelow
	wasAir := p.inAir
	if air {
		p.inAir = true
	} else if wasAir {
		p.inAir = false
		p.settleUntil = now.Add(reseatSettle)
	}
	flag := air || now.Before(p.settleUntil)
	p.mu.Unlock()
	if flag {
		for i := range readings {
			readings[i].Quality = storage.QualityOutOfMedia
		}
	}
	switch {
	case air && !wasAir:
		s.events.Warn("probe_out_of_media",
			fmt.Sprintf("probe %s reads air — readings set aside until it is back in the pot", deviceKey),
			"system", map[string]any{eventlog.DetailDeviceKey: deviceKey})
	case !air && wasAir:
		s.events.Info("probe_reseated",
			fmt.Sprintf("probe %s is back in media — readings count again in %s", deviceKey, reseatSettle),
			"system", map[string]any{eventlog.DetailDeviceKey: deviceKey})
	}
}

type Deps struct {
	Bus        modbus.Bus
	Readings   *storage.ReadingRepo
	Devices    *storage.DeviceRepo
	Events     *eventlog.Logger
	Log        zerolog.Logger
	Simulation bool
	Hub        *bus.Hub
}

func NewService(d Deps) *Service {
	return &Service{
		hub:        d.Hub,
		bus:        d.Bus,
		readings:   d.Readings,
		devices:    d.Devices,
		events:     d.Events,
		log:        d.Log,
		simulation: d.Simulation,
		pollers:    map[string]*poller{},
	}
}

// EnsureDefaults seeds sensor devices. Each key is seeded independently if
// missing, so an existing install picks up new shelves without a reset.
// Register maps are bench-verified (docs/AS-BUILT.md, 2026-11-09) and remain
// editable at runtime via PATCH /api/v1/sensors/{key}/config.
func (s *Service) EnsureDefaults() error {
	soil := func(addr uint8) Config {
		return Config{
			ModbusAddress:       addr,
			PollIntervalSeconds: 10,
			Registers: []RegisterSpec{
				{Name: "moisture", Register: 0, FunctionCode: 3, DataType: "uint16", Scale: 0.1, Unit: "%"},
				{Name: "temperature", Register: 1, FunctionCode: 3, DataType: "int16", Scale: 0.1, Unit: "°C"},
				// ZTS-3000 probe: EC in µS/cm at register 2, no scaling (verified
				// against the real sensor 2026-07-10; it has no pH channel). The
				// channel pins at 20000 — readings there are clipped, not real.
				{Name: "ec", Register: 2, FunctionCode: 3, DataType: "uint16", Scale: 1, Unit: "µS/cm", ClipAt: f64(20000)},
			},
		}
	}
	// Hydrostatic level transmitter at its FACTORY settings: address 1, 9600
	// baud. It does not persist configuration writes across power loss (proven
	// three times 2026-11-10), so the bus runs at 9600 and the soil probes —
	// which do persist — were moved to 11-13 instead. Nothing on this bus ever
	// needs re-commissioning after an outage.
	// Register 4 is level ×10 in cm (1 decimal, unit code 17, range 100.0 cm).
	// "level" is the percent-of-full figure the safety supervisor and the tank
	// gauge consume: scale = 100 / full-depth-in-mm. ReservoirFullDepthMM is a
	// placeholder until the reservoir is measured at calibration.
	reservoir := Config{
		ModbusAddress:       1,
		PollIntervalSeconds: 10,
		Registers: []RegisterSpec{
			{Name: "level", Register: 4, FunctionCode: 3, DataType: "uint16", Scale: 100.0 / ReservoirFullDepthMM, Unit: "%"},
			{Name: "level_cm", Register: 4, FunctionCode: 3, DataType: "uint16", Scale: 0.1, Unit: "cm"},
		},
	}
	seeded := 0
	for _, seed := range []struct {
		key, name, typ string
		cfg            Config
	}{
		// ZTS-3000 probes at 11-13 @ 9600; see docs/AS-BUILT.md. Addresses are
		// NOT shelf + 10: the cable-"1" (addr 11) and cable-"2"
		// (addr 12) probes were swapped between shelves 1 and 2 for cord
		// length, and the live DB was patched to match. Keys stay per
		// shelf so moisture rules (soil_zone_N_moisture) never move.
		{"soil_zone_1", "Soil Sensor Shelf 1", "soil_sensor", soil(12)},
		{"soil_zone_2", "Soil Sensor Shelf 2", "soil_sensor", soil(11)},
		{"soil_zone_3", "Soil Sensor Shelf 3", "soil_sensor", soil(13)},
		{"reservoir_level", "Reservoir Level", "reservoir_sensor", reservoir},
	} {
		if existing, err := s.devices.GetByKey(seed.key); err == nil && existing != nil {
			continue
		}
		body, err := json.Marshal(seed.cfg)
		if err != nil {
			return err
		}
		if err := s.devices.Upsert(storage.Device{DeviceKey: seed.key, Name: seed.name, Type: seed.typ, Driver: "generic_modbus", ConfigJSON: string(body), Status: "unknown"}); err != nil {
			return err
		}
		seeded++
	}
	if seeded > 0 {
		s.events.Info("sensors_seeded", fmt.Sprintf("%d sensor configuration(s) created", seeded), "startup", nil)
	}
	return nil
}

// ReservoirFullDepthMM is the water depth, sensor tip to surface, when the
// reservoir is full: a 5-gallon bucket, 13 in. The
// transmitter reads ~1 cm high at 6 in; calibrate zero/span against a ruler
// before trusting litres-on-hand.
const ReservoirFullDepthMM = 330.0

// Start launches a poller per enabled sensor. Also registers the bus itself
// as a device.
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	s.rootCtx = ctx
	s.mu.Unlock()

	busStatus := "online"
	if s.simulation {
		busStatus = "simulated"
	}
	if h := s.bus.Health(ctx); h.Status == "offline" || h.Status == "error" {
		busStatus = "offline"
	}
	if err := s.devices.Upsert(storage.Device{DeviceKey: "modbus_bus", Name: "RS485 Modbus RTU bus", Type: "modbus_bus", Driver: "rtu", ConfigJSON: "{}", Status: busStatus}); err != nil {
		return err
	}

	sensors, err := s.sensorDevices()
	if err != nil {
		return err
	}
	for _, dev := range sensors {
		if !dev.Enabled {
			continue
		}
		if err := s.startPoller(dev); err != nil {
			s.events.Error("sensor_start_failed", fmt.Sprintf("sensor %s failed to start", dev.DeviceKey),
				"startup", map[string]any{eventlog.DetailDeviceKey: dev.DeviceKey, "error": err.Error()})
		}
	}
	return nil
}

// isSensor: the devices this service owns are the ones on the generic
// Modbus driver; relay channels and the bus itself share the devices table.
func isSensor(d storage.Device) bool { return d.Driver == "generic_modbus" }

// sensorDevice is the sensor with this key, or nil if there is none (or the
// key names a relay channel or other non-sensor device).
func (s *Service) sensorDevice(deviceKey string) (*storage.Device, error) {
	dev, err := s.devices.GetByKey(deviceKey)
	if err != nil || dev == nil || !isSensor(*dev) {
		return nil, err
	}
	return dev, nil
}

func (s *Service) sensorDevices() ([]storage.Device, error) {
	all, err := s.devices.List()
	if err != nil {
		return nil, err
	}
	var out []storage.Device
	for _, d := range all {
		if isSensor(d) {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s *Service) startPoller(dev storage.Device) error {
	var cfg Config
	if err := json.Unmarshal([]byte(dev.ConfigJSON), &cfg); err != nil {
		return fmt.Errorf("bad config for %s: %w", dev.DeviceKey, err)
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid config for %s: %w", dev.DeviceKey, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.pollers[dev.DeviceKey]; ok {
		old.cancel()
		delete(s.pollers, dev.DeviceKey)
	}
	ctx, cancel := context.WithCancel(s.rootCtx)
	p := &poller{cancel: cancel, deviceID: dev.ID, cfg: cfg}
	s.pollers[dev.DeviceKey] = p
	go s.run(ctx, dev.DeviceKey, p)
	return nil
}

func (s *Service) run(ctx context.Context, deviceKey string, p *poller) {
	interval := time.Duration(p.cfg.PollIntervalSeconds) * time.Second
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	s.pollOnce(ctx, deviceKey, p) // first reading immediately, not after one interval
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.pollOnce(ctx, deviceKey, p)
		}
	}
}

func (s *Service) pollOnce(ctx context.Context, deviceKey string, p *poller) {
	readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	readings, err := ReadAll(readCtx, s.bus, deviceKey, p.cfg)

	threshold := p.cfg.OfflineAfterFailures
	if threshold <= 0 {
		threshold = 3
	}

	p.mu.Lock()
	if err != nil {
		p.failures++
		wentOffline := !p.offline && p.failures >= threshold
		if wentOffline {
			p.offline = true
		}
		p.mu.Unlock()

		s.log.Warn().Str("sensor", deviceKey).Err(err).Msg("sensor poll failed")
		if wentOffline {
			errMsg := err.Error()
			s.devices.SetStatus(deviceKey, "offline", &errMsg)
			s.events.Warn(eventlog.EventDeviceStatusChanged,
				fmt.Sprintf("sensor %s is offline after %d consecutive failures", deviceKey, threshold),
				"system", map[string]any{eventlog.DetailDeviceKey: deviceKey, eventlog.DetailStatus: "offline", "error": errMsg})
		}
		return
	}
	cameBack := p.offline
	p.failures = 0
	p.offline = false
	p.mu.Unlock()

	s.flagOutOfMedia(deviceKey, p, readings)
	inserts := make([]storage.ReadingInsert, len(readings))
	for i, rd := range readings {
		inserts[i] = storage.ReadingInsert{
			SensorKey: rd.SensorKey, Value: rd.Value, Unit: rd.Unit, Quality: rd.Quality, ReadAt: rd.ReadAt,
		}
	}
	if err := s.readings.InsertBatch(p.deviceID, inserts); err != nil {
		s.log.Error().Str("sensor", deviceKey).Err(err).Msg("failed to store readings")
		return
	}

	status := "online"
	if s.simulation {
		status = "simulated"
	}
	s.devices.SetStatus(deviceKey, status, nil)
	s.hub.Publish("sensor_reading", map[string]any{"device_key": deviceKey, "readings": readings})
	if cameBack {
		s.events.Info(eventlog.EventDeviceStatusChanged, fmt.Sprintf("sensor %s is back online", deviceKey),
			"system", map[string]any{eventlog.DetailDeviceKey: deviceKey, eventlog.DetailStatus: status})
	}
}

// PollNow forces an immediate synchronous poll (POST /sensors/{key}/poll).
func (s *Service) PollNow(ctx context.Context, deviceKey string) ([]Reading, error) {
	s.mu.Lock()
	p, ok := s.pollers[deviceKey]
	s.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("no running poller for sensor %q", deviceKey)
	}
	readings, err := ReadAll(ctx, s.bus, deviceKey, p.cfg)
	if err != nil {
		return nil, err
	}
	s.flagOutOfMedia(deviceKey, p, readings)
	inserts := make([]storage.ReadingInsert, len(readings))
	for i, rd := range readings {
		inserts[i] = storage.ReadingInsert{
			SensorKey: rd.SensorKey, Value: rd.Value, Unit: rd.Unit, Quality: rd.Quality, ReadAt: rd.ReadAt,
		}
	}
	if err := s.readings.InsertBatch(p.deviceID, inserts); err != nil {
		return nil, err
	}
	return readings, nil
}

// Kinds of refusal from UpdateConfig, for errors.Is; the message is the reason.
var (
	ErrInvalidConfig = fault.NewKind(fault.Invalid, "invalid sensor config")
	ErrUnknownSensor = fault.NewKind(fault.NotFound, "unknown sensor")
)

// UpdateConfig validates and persists a new sensor config, then restarts the
// poller so changes apply without a service restart (spec §11.1).
func (s *Service) UpdateConfig(deviceKey string, cfg Config, actor string) error {
	if err := cfg.Validate(); err != nil {
		return fault.Refuse(ErrInvalidConfig, "%v", err)
	}
	dev, err := s.sensorDevice(deviceKey)
	if err != nil {
		return err
	}
	if dev == nil {
		return fault.Refuse(ErrUnknownSensor, "unknown sensor %q", deviceKey)
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err := s.devices.UpdateConfig(deviceKey, string(body)); err != nil {
		return err
	}
	s.events.Info("sensor_config_updated", fmt.Sprintf("sensor %s configuration updated", deviceKey),
		actor, map[string]any{eventlog.DetailDeviceKey: deviceKey})
	dev.ConfigJSON = string(body)
	return s.startPoller(*dev)
}

// SensorStatus is the API view of one sensor device with latest values.
type SensorStatus struct {
	DeviceKey           string        `json:"device_key"`
	Name                string        `json:"name"`
	Type                string        `json:"type"`
	Status              string        `json:"status"`
	ModbusAddress       uint8         `json:"modbus_address"`
	PollIntervalSeconds int           `json:"poll_interval_seconds"`
	Enabled             bool          `json:"enabled"`
	Measurements        []Measurement `json:"measurements"`
}

type Measurement struct {
	SensorKey string     `json:"sensor_key"`
	Name      string     `json:"name"`
	Value     *float64   `json:"value"`
	Unit      string     `json:"unit"`
	ReadAt    *time.Time `json:"read_at,omitempty"`
}

func (s *Service) ListSensors(ctx context.Context) ([]SensorStatus, error) {
	devices, err := s.sensorDevices()
	if err != nil {
		return nil, err
	}
	out := make([]SensorStatus, 0, len(devices))
	for _, dev := range devices {
		st, err := s.statusFor(dev)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

func (s *Service) GetSensor(ctx context.Context, deviceKey string) (*SensorStatus, error) {
	dev, err := s.sensorDevice(deviceKey)
	if err != nil || dev == nil {
		return nil, err
	}
	st, err := s.statusFor(*dev)
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *Service) statusFor(dev storage.Device) (SensorStatus, error) {
	var cfg Config
	if err := json.Unmarshal([]byte(dev.ConfigJSON), &cfg); err != nil {
		return SensorStatus{}, fmt.Errorf("bad config for %s: %w", dev.DeviceKey, err)
	}
	st := SensorStatus{
		DeviceKey:           dev.DeviceKey,
		Name:                dev.Name,
		Type:                dev.Type,
		Status:              dev.Status,
		ModbusAddress:       cfg.ModbusAddress,
		PollIntervalSeconds: cfg.PollIntervalSeconds,
		Enabled:             dev.Enabled,
	}
	for _, reg := range cfg.Registers {
		key := reg.SensorKey
		if key == "" {
			key = dev.DeviceKey + "_" + reg.Name
		}
		m := Measurement{SensorKey: key, Name: reg.Name, Unit: reg.Unit}
		if latest, err := s.readings.Latest(key); err == nil && latest != nil {
			m.Value = &latest.Value
			m.ReadAt = &latest.ReadAt
		}
		st.Measurements = append(st.Measurements, m)
	}
	return st, nil
}

func (s *Service) BusHealth(ctx context.Context) health.Health {
	return s.bus.Health(ctx)
}

func (s *Service) ScanBus(ctx context.Context, start, end uint8) ([]uint8, error) {
	return s.bus.Scan(ctx, start, end)
}

func f64(v float64) *float64 { return &v }
