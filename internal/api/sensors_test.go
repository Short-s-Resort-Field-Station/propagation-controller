package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"propagation-controller/internal/devices/sensors"
	"propagation-controller/internal/storage"
)

func TestListSensors(t *testing.T) {
	f := newFullServer(t)
	var out struct {
		Sensors []sensors.SensorStatus
		Bus     struct{ Status string }
	}
	w := f.call("GET", "/sensors", visitor, "", "")
	decode(t, w, &out)
	if w.Code != http.StatusOK || out.Bus.Status != "simulated" {
		t.Fatalf("sensors: %d %s", w.Code, w.Body.String())
	}
	keys := map[string]sensors.SensorStatus{}
	for _, s := range out.Sensors {
		keys[s.DeviceKey] = s
	}
	for _, k := range []string{"soil_zone_1", "soil_zone_2", "soil_zone_3", "reservoir_level"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("seeded sensor %s missing from %v", k, out.Sensors)
		}
	}
	if s := keys["soil_zone_1"]; s.ModbusAddress != 12 || len(s.Measurements) != 3 || s.Measurements[0].SensorKey != "soil_zone_1_moisture" {
		t.Fatalf("soil_zone_1: %+v", s)
	}
	// The relay channels are devices too, but not sensors.
	if _, ok := keys["relay_1"]; ok {
		t.Fatal("a relay channel is listed as a sensor")
	}

	var diag struct {
		Sensors []sensors.SensorStatus
		Bus     struct{ Status string }
	}
	decode(t, f.call("GET", "/diagnostics/modbus", visitor, "", ""), &diag)
	if len(diag.Sensors) != len(out.Sensors) || diag.Bus.Status != "simulated" {
		t.Fatalf("diagnostics: %+v", diag)
	}
}

// seedReadings stores readings for a key no poller writes, one per minute
// ending at end.
func seedReadings(t *testing.T, f *fullServer, key string, end time.Time, values ...float64) {
	t.Helper()
	dev, _ := f.devices.GetByKey("soil_zone_1")
	var rows []storage.ReadingInsert
	for i, v := range values {
		rows = append(rows, storage.ReadingInsert{SensorKey: key, Value: v, Unit: "%", Quality: "good",
			ReadAt: end.Add(time.Duration(i-len(values)+1) * time.Minute)})
	}
	if err := f.readings.InsertBatch(dev.ID, rows); err != nil {
		t.Fatal(err)
	}
}

func TestSensorLatest(t *testing.T) {
	f := newFullServer(t)
	// A device key answers at /sensors/{key} with the device and its
	// measurements; /latest is for measurement keys only.
	var dev sensors.SensorStatus
	w := f.call("GET", "/sensors/reservoir_level", visitor, "", "")
	decode(t, w, &dev)
	if w.Code != http.StatusOK || dev.DeviceKey != "reservoir_level" || len(dev.Measurements) != 2 {
		t.Fatalf("device latest: %d %s", w.Code, w.Body.String())
	}
	// A measurement key answers with its newest reading.
	seedReadings(t, f, "test_probe_moisture", time.Now().UTC(), 31, 32, 33.5)
	var r storage.StoredReading
	w = f.call("GET", "/sensors/test_probe_moisture/latest", visitor, "", "")
	decode(t, w, &r)
	if w.Code != http.StatusOK || r.SensorKey != "test_probe_moisture" || r.Value != 33.5 {
		t.Fatalf("measurement latest: %d %s", w.Code, w.Body.String())
	}
	if w := f.call("GET", "/sensors/reservoir_level/latest", visitor, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("device key on /latest: want 404, got %d", w.Code)
	}
	if w := f.call("GET", "/sensors/no_such_sensor", visitor, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("unknown device: want 404, got %d", w.Code)
	}
	if w := f.call("GET", "/sensors/no_such_sensor/latest", visitor, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("unknown key: want 404, got %d", w.Code)
	}
}

func TestSensorReadingsQueries(t *testing.T) {
	f := newFullServer(t)
	end := time.Now().UTC().Truncate(time.Minute)
	seedReadings(t, f, "test_probe_moisture", end, 10, 20, 30, 40, 50, 60)
	path := "/sensors/test_probe_moisture/readings"
	q := func(params string) map[string]any {
		t.Helper()
		w := f.call("GET", path+params, visitor, "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", params, w.Code, w.Body.String())
		}
		var out map[string]any
		decode(t, w, &out)
		return out
	}

	raw := q("")
	if raw["interval"] != "raw" || raw["sensor_key"] != "test_probe_moisture" || len(raw["points"].([]any)) != 6 {
		t.Fatalf("raw: %v", raw)
	}
	if got := q("?interval=raw&limit=2"); len(got["points"].([]any)) != 2 {
		t.Fatalf("limit=2: %v", got)
	}
	from := url.QueryEscape(end.Add(-90 * time.Second).Format(time.RFC3339))
	if got := q("?from=" + from); len(got["points"].([]any)) != 2 {
		t.Fatalf("from the last 90 s: %v", got)
	}
	if got := q(""); got["points"] == nil {
		t.Fatal("readings must be a list")
	}
	if got := f.call("GET", "/sensors/nothing_here/readings", visitor, "", ""); !strings.Contains(got.Body.String(), `"points":[]`) {
		t.Fatalf("no readings must be an empty list: %s", got.Body.String())
	}

	// Bucketed: six one-minute readings into 5-minute buckets.
	b := q("?interval=5m")
	if b["interval"] != "5m" || b["bucket_seconds"] != float64(300) {
		t.Fatalf("bucketed: %v", b)
	}
	total := 0.0
	for _, a := range b["points"].([]any) {
		total += a.(map[string]any)["sample_count"].(float64)
	}
	if total != 6 {
		t.Fatalf("buckets should hold all six samples, got %v: %v", total, b)
	}

	// Hourly: the stored aggregates.
	if _, err := f.aggregates.AggregateRange(end.Add(-2*time.Hour), end.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	h := q("?interval=hour")
	aggs, _ := h["points"].([]any)
	if h["interval"] != "hour" || len(aggs) == 0 {
		t.Fatalf("hourly: %v", h)
	}

	for name, params := range map[string]string{
		"bad from":           "?from=today",
		"bad to":             "?to=later",
		"bucket too big":     "?interval=7h",
		"bucket too fine":    "?interval=30s",
		"not a duration":     "?interval=weekly",
		"window past 7 days": "?interval=5m&from=" + url.QueryEscape(end.Add(-8*24*time.Hour).Format(time.RFC3339)),
	} {
		if w := f.call("GET", path+params, visitor, "", ""); w.Code != http.StatusBadRequest {
			t.Errorf("%s: want 400, got %d %s", name, w.Code, w.Body.String())
		}
	}
}

func TestSensorConfigPatch(t *testing.T) {
	f := newFullServer(t)
	good := `{"modbus_address":14,"poll_interval_seconds":30,"registers":[
		{"name":"moisture","register":0,"function_code":3,"data_type":"uint16","scale":0.1,"unit":"%"}]}`
	if w := f.call("PATCH", "/sensors/soil_zone_3/config", visitor, "", good); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor: want 401, got %d", w.Code)
	}
	w := f.call("PATCH", "/sensors/soil_zone_3/config", rack, "", good)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"device_key":"soil_zone_3"`) {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	var dev sensors.SensorStatus
	decode(t, f.call("GET", "/sensors/soil_zone_3", visitor, "", ""), &dev)
	if dev.ModbusAddress != 14 || dev.PollIntervalSeconds != 30 || len(dev.Measurements) != 1 {
		t.Fatalf("config not saved: %+v", dev)
	}

	for name, body := range map[string]string{
		"bad JSON":      `{"modbus_address":`,
		"address 0":     `{"modbus_address":0,"poll_interval_seconds":10,"registers":[{"name":"m","data_type":"uint16"}]}`,
		"address 248":   `{"modbus_address":248,"poll_interval_seconds":10,"registers":[{"name":"m","data_type":"uint16"}]}`,
		"no interval":   `{"modbus_address":1,"poll_interval_seconds":0,"registers":[{"name":"m","data_type":"uint16"}]}`,
		"no registers":  `{"modbus_address":1,"poll_interval_seconds":10,"registers":[]}`,
		"unnamed":       `{"modbus_address":1,"poll_interval_seconds":10,"registers":[{"data_type":"uint16"}]}`,
		"bad data type": `{"modbus_address":1,"poll_interval_seconds":10,"registers":[{"name":"m","data_type":"uint9"}]}`,
		"bad function":  `{"modbus_address":1,"poll_interval_seconds":10,"registers":[{"name":"m","data_type":"uint16","function_code":6}]}`,
	} {
		if w := f.call("PATCH", "/sensors/soil_zone_3/config", rack, "", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: want 400, got %d %s", name, w.Code, w.Body.String())
		}
	}
	if w := f.call("PATCH", "/sensors/soil_zone_9/config", rack, "", good); w.Code != http.StatusNotFound {
		t.Errorf("unknown sensor: want 404, got %d %s", w.Code, w.Body.String())
	}
	decode(t, f.call("GET", "/sensors/soil_zone_3", visitor, "", ""), &dev)
	if dev.ModbusAddress != 14 {
		t.Fatalf("a refused PATCH changed the config: %+v", dev)
	}
}

func TestSensorPoll(t *testing.T) {
	f := newFullServer(t)
	w := f.call("POST", "/sensors/reservoir_level/poll", rack, "", "")
	var out struct{ Readings []sensors.Reading }
	decode(t, w, &out)
	if w.Code != http.StatusOK || len(out.Readings) != 2 {
		t.Fatalf("poll: %d %s", w.Code, w.Body.String())
	}
	for _, r := range out.Readings {
		if !strings.HasPrefix(r.SensorKey, "reservoir_level_") || r.Quality == "" {
			t.Fatalf("reading: %+v", r)
		}
	}
	if w := f.call("POST", "/sensors/soil_zone_9/poll", rack, "", ""); w.Code != http.StatusBadGateway {
		t.Fatalf("poll of an unknown sensor: want 502, got %d", w.Code)
	}
	f.modbus.SetFailing(true)
	if w := f.call("POST", "/sensors/reservoir_level/poll", rack, "", ""); w.Code != http.StatusBadGateway {
		t.Fatalf("poll on a failing bus: want 502, got %d", w.Code)
	}
	if w := f.call("POST", "/sensors/reservoir_level/poll", visitor, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor poll: want 401, got %d", w.Code)
	}
}

// Sensor routes do not reach relay channels, which share the devices table.
func TestSensorRoutesRefuseRelayChannels(t *testing.T) {
	f := newFullServer(t)
	if w := f.call("GET", "/sensors/relay_1", visitor, "", ""); w.Code != http.StatusNotFound {
		t.Errorf("GET relay as sensor: want 404, got %d %s", w.Code, w.Body.String())
	}
	before, _ := f.devices.GetByKey("relay_1")
	w := f.call("PATCH", "/sensors/relay_1/config", rack, "", `{"modbus_address":5,"registers":[]}`)
	if w.Code == http.StatusOK {
		t.Errorf("PATCH relay config through the sensor route was accepted")
	}
	if after, _ := f.devices.GetByKey("relay_1"); before == nil || after.ConfigJSON != before.ConfigJSON {
		t.Errorf("relay config changed: %+v -> %+v", before, after)
	}
}
