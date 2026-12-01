package storage

import (
	"testing"
	"time"
)

// Upsert writes config_json only on first insert: an operator's later config
// edits survive the seed config a restart passes again, while name, type,
// driver and status are refreshed.
func TestDeviceUpsertKeepsConfigOnConflict(t *testing.T) {
	r := NewDeviceRepo(openTestDB(t))
	seed := Device{DeviceKey: "soil_zone_1", Name: "Probe", Type: "soil_sensor", Driver: "generic_modbus", ConfigJSON: `{"scale":1}`, Status: "unknown"}
	if err := r.Upsert(seed); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := r.UpdateConfig("soil_zone_1", `{"scale":0.1,"offset":2}`); err != nil {
		t.Fatalf("update config: %v", err)
	}
	again := Device{DeviceKey: "soil_zone_1", Name: "Shelf 1 probe", Type: "soil_probe", Driver: "zts3000", ConfigJSON: `{"scale":1}`, Status: "online"}
	if err := r.Upsert(again); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	d, err := r.GetByKey("soil_zone_1")
	if err != nil || d == nil {
		t.Fatalf("get: %v %v", d, err)
	}
	if d.ConfigJSON != `{"scale":0.1,"offset":2}` {
		t.Errorf("config_json = %s, want the operator edit kept", d.ConfigJSON)
	}
	if d.Name != "Shelf 1 probe" || d.Type != "soil_probe" || d.Driver != "zts3000" || d.Status != "online" {
		t.Errorf("refreshed fields = %+v", d)
	}
	if list, _ := r.List(); len(list) != 1 {
		t.Errorf("devices = %d, want 1 (upsert must not duplicate)", len(list))
	}
}

// A new device is enabled by default and has no last-seen time or error.
func TestDeviceDefaultsOnInsert(t *testing.T) {
	r := NewDeviceRepo(openTestDB(t))
	r.Upsert(Device{DeviceKey: "k", Name: "n", Type: "t", Driver: "d", ConfigJSON: "{}", Status: "simulated"})
	d, _ := r.GetByKey("k")
	if d == nil || !d.Enabled || d.LastSeenAt != nil || d.LastError != nil || d.ID == 0 {
		t.Fatalf("new device = %+v", d)
	}
}

func TestDeviceGetByKeyMissingReturnsNilNil(t *testing.T) {
	r := NewDeviceRepo(openTestDB(t))
	d, err := r.GetByKey("nope")
	if d != nil || err != nil {
		t.Fatalf("missing = %+v, %v; want nil, nil", d, err)
	}
}

// SetStatus records the status, the error (nil clears it) and stamps
// last_seen_at with the current time.
func TestDeviceSetStatusStampsLastSeenAndError(t *testing.T) {
	r := NewDeviceRepo(openTestDB(t))
	r.Upsert(Device{DeviceKey: "relay", Name: "Relay", Type: "relay_controller", Driver: "numato", ConfigJSON: "{}", Status: "unknown"})

	before := time.Now().Add(-time.Second)
	msg := "port vanished"
	if err := r.SetStatus("relay", "error", &msg); err != nil {
		t.Fatalf("set status: %v", err)
	}
	d, _ := r.GetByKey("relay")
	if d.Status != "error" || d.LastError == nil || *d.LastError != msg {
		t.Errorf("after error: status %q err %v", d.Status, d.LastError)
	}
	if d.LastSeenAt == nil || d.LastSeenAt.Before(before) || d.LastSeenAt.After(time.Now().Add(time.Second)) {
		t.Errorf("last_seen_at = %v, want about now", d.LastSeenAt)
	}

	if err := r.SetStatus("relay", "online", nil); err != nil {
		t.Fatalf("set status: %v", err)
	}
	d, _ = r.GetByKey("relay")
	if d.Status != "online" || d.LastError != nil {
		t.Errorf("after recovery: status %q err %v, want error cleared", d.Status, d.LastError)
	}

	// An unknown key is a silent no-op.
	if err := r.SetStatus("ghost", "online", nil); err != nil {
		t.Errorf("unknown key: %v", err)
	}
	if d, _ := r.GetByKey("ghost"); d != nil {
		t.Errorf("SetStatus created a device: %+v", d)
	}
}

// List and ListByType sort by device_key; ListByType filters on type.
func TestDeviceListsSortAndFilter(t *testing.T) {
	r := NewDeviceRepo(openTestDB(t))
	for _, d := range []Device{
		{DeviceKey: "soil_zone_3", Type: "soil_sensor"},
		{DeviceKey: "relay", Type: "relay_controller"},
		{DeviceKey: "soil_zone_1", Type: "soil_sensor"},
	} {
		d.Name, d.Driver, d.ConfigJSON, d.Status = d.DeviceKey, "mock", "{}", "simulated"
		if err := r.Upsert(d); err != nil {
			t.Fatal(err)
		}
	}
	all, err := r.List()
	if err != nil || len(all) != 3 || all[0].DeviceKey != "relay" || all[1].DeviceKey != "soil_zone_1" || all[2].DeviceKey != "soil_zone_3" {
		t.Fatalf("List = %+v (%v)", all, err)
	}
	soil, err := r.ListByType("soil_sensor")
	if err != nil || len(soil) != 2 || soil[0].DeviceKey != "soil_zone_1" || soil[1].DeviceKey != "soil_zone_3" {
		t.Fatalf("ListByType = %+v (%v)", soil, err)
	}
	if none, err := r.ListByType("camera"); err != nil || none != nil {
		t.Errorf("ListByType(camera) = %+v (%v), want nil", none, err)
	}
}
