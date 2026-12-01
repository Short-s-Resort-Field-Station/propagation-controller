package api

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"propagation-controller/internal/devices/sensors"
	"propagation-controller/internal/storage"
)

func (s *Server) handleListSensors(w http.ResponseWriter, r *http.Request) {
	list, err := s.Sensors.ListSensors(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []sensors.SensorStatus{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sensors": list,
		"bus":     s.Sensors.BusHealth(r.Context()),
	})
}

// handleSensorLatest accepts either a sensor device key (returns all of its
// measurements) or a measurement sensor_key like soil_zone_1_moisture.
// handleGetSensor is one sensor device: its config, status and latest
// measurements.
func (s *Server) handleGetSensor(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	dev, err := s.Sensors.GetSensor(r.Context(), key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if dev == nil {
		writeError(w, http.StatusNotFound, "unknown sensor "+key)
		return
	}
	writeJSON(w, http.StatusOK, dev)
}

// handleSensorLatest is the newest reading for a measurement key
// (soil_zone_1_moisture). Device status lives at GET /sensors.
func (s *Server) handleSensorLatest(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	latest, err := s.Readings.Latest(key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if latest == nil {
		writeError(w, http.StatusNotFound, "unknown sensor key "+key)
		return
	}
	writeJSON(w, http.StatusOK, latest)
}

// handleSensorReadings is a measurement's series. Every reply has the same
// shape: {sensor_key, interval, points[, bucket_seconds]}. interval "raw"
// (the default) gives stored readings; "hour" the hourly aggregates; a
// bucket width such as "5m" raw readings summarised per bucket, in the
// aggregate shape.
func (s *Server) handleSensorReadings(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	q := r.URL.Query()
	from, to, ok := timeRange(w, q)
	if !ok {
		return
	}

	// interval=hour serves the hourly aggregates (spec §15.3's interval
	// param) — the long-term series that outlives raw retention.
	switch q.Get("interval") {
	case "", "raw":
		readings, err := s.Readings.List(key, from, to, parseIntOr(q.Get("limit"), 1000))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if readings == nil {
			readings = []storage.StoredReading{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"sensor_key": key, "interval": "raw", "points": readings})
	case "hour":
		aggs, err := s.Aggregates.List(key, from, to, parseIntOr(q.Get("limit"), 720))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if aggs == nil {
			aggs = []storage.HourlyAggregate{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"sensor_key": key, "interval": "hour", "points": aggs})
	default:
		// interval=5m / 15m / 30m…: raw readings summarised into fixed buckets
		// (min/avg/max) for the dashboard's 24-hour timeline.
		// Sub-hour buckets scan raw rows, so the window is capped at 7 days.
		bucket, err := time.ParseDuration(q.Get("interval"))
		if err != nil || bucket < time.Minute || bucket > 6*time.Hour {
			writeError(w, http.StatusBadRequest, `interval must be "raw", "hour", or a bucket width between 1m and 6h (e.g. 5m)`)
			return
		}
		end := time.Now().UTC()
		if to != nil {
			end = *to
		}
		start := end.Add(-24 * time.Hour)
		if from != nil {
			start = *from
		}
		if end.Sub(start) > 7*24*time.Hour {
			writeError(w, http.StatusBadRequest, "bucketed readings cover at most 7 days; use interval=hour for longer ranges")
			return
		}
		aggs, err := s.Readings.Bucketed(key, start, end, bucket)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"sensor_key": key, "interval": q.Get("interval"), "bucket_seconds": int(bucket.Seconds()), "points": aggs})
	}
}

func (s *Server) handleSensorPoll(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	readings, err := s.Sensors.PollNow(r.Context(), key)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"readings": readings})
}

func (s *Server) handleSensorConfig(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	var cfg sensors.Config
	if err := readJSON(w, r, &cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if err := s.Sensors.UpdateConfig(key, cfg, eventActor(r)); err != nil {
		writeError(w, refusalStatus(err), err.Error())
		return
	}
	s.handleGetSensor(w, r) // the sensor as saved
}

func (s *Server) handleModbusDiagnostics(w http.ResponseWriter, r *http.Request) {
	list, err := s.Sensors.ListSensors(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"bus":     s.Sensors.BusHealth(r.Context()),
		"sensors": list,
	})
}

func (s *Server) handleModbusScan(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	start := parseIntOr(q.Get("start"), 1)
	end := parseIntOr(q.Get("end"), 32)
	if start < 1 || end > 247 || end < start {
		writeError(w, http.StatusBadRequest, "scan range must satisfy 1 <= start <= end <= 247")
		return
	}
	// A scan holds the bus for up to ~50 s; the reservoir reading goes stale
	// and the supervisor aborts a running flood.
	if active := s.Irrigation.Status().Active; active != nil {
		writeError(w, http.StatusConflict,
			"irrigation cycle active on "+active.ZoneKey+" — wait for it to finish before scanning the bus")
		return
	}
	found, err := s.Sensors.ScanBus(r.Context(), uint8(start), uint8(end))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	// []uint8 is []byte to encoding/json (base64), so widen to ints.
	addresses := make([]int, 0, len(found))
	for _, a := range found {
		addresses = append(addresses, int(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{"responding_addresses": addresses, "start": start, "end": end})
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	list, err := s.Devices.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": list})
}
