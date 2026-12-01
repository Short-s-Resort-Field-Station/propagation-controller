package storage

import "testing"

func TestZoneInsertGetRoundTripsNullables(t *testing.T) {
	r := NewZoneRepo(openTestDB(t))
	sensor, minRes := "soil_zone_1_moisture", 12.5
	if err := r.Insert(Zone{ZoneKey: "zone_1", Name: "Shelf 1", ValveRelayChannel: 2, SoilSensorKey: &sensor, Enabled: true,
		MaxFloodSeconds: 1200, MaxPumpSeconds: 1100, MinReservoirLevel: &minRes, ConfigJSON: `{"species_list":[]}`}); err != nil {
		t.Fatal(err)
	}
	if err := r.Insert(Zone{ZoneKey: "zone_2", Name: "Shelf 2", ValveRelayChannel: 3, Enabled: false, ConfigJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
	z, err := r.GetByKey("zone_1")
	if err != nil || z == nil {
		t.Fatalf("get: %v %v", z, err)
	}
	if z.ID == 0 || z.Name != "Shelf 1" || z.ValveRelayChannel != 2 || z.SoilSensorKey == nil || *z.SoilSensorKey != sensor || !z.Enabled ||
		z.MaxFloodSeconds != 1200 || z.MaxPumpSeconds != 1100 || z.MinReservoirLevel == nil || *z.MinReservoirLevel != 12.5 || z.ConfigJSON != `{"species_list":[]}` {
		t.Errorf("zone_1 = %+v", z)
	}
	z2, _ := r.GetByKey("zone_2")
	if z2.SoilSensorKey != nil || z2.MinReservoirLevel != nil || z2.Enabled {
		t.Errorf("zone_2 = %+v, want nil sensor/reservoir and disabled", z2)
	}
	if err := r.Insert(Zone{ZoneKey: "zone_1", Name: "dup", ConfigJSON: "{}"}); err == nil {
		t.Error("duplicate zone_key accepted")
	}
}

func TestZoneGetByKeyMissingReturnsNilNil(t *testing.T) {
	z, err := NewZoneRepo(openTestDB(t)).GetByKey("zone_9")
	if z != nil || err != nil {
		t.Fatalf("missing = %+v, %v", z, err)
	}
}

// Update targets the row by id and rewrites every editable field; zone_key
// is not editable through it.
func TestZoneUpdateByID(t *testing.T) {
	r := NewZoneRepo(openTestDB(t))
	sensor := "s"
	r.Insert(Zone{ZoneKey: "zone_1", Name: "Shelf 1", ValveRelayChannel: 2, SoilSensorKey: &sensor, Enabled: true, MaxFloodSeconds: 60, MaxPumpSeconds: 60, ConfigJSON: "{}"})
	r.Insert(Zone{ZoneKey: "zone_2", Name: "Shelf 2", ValveRelayChannel: 3, Enabled: true, MaxFloodSeconds: 60, MaxPumpSeconds: 60, ConfigJSON: "{}"})
	z, _ := r.GetByKey("zone_1")

	lvl := 3.0
	upd := Zone{ID: z.ID, ZoneKey: "renamed", Name: "Top shelf", ValveRelayChannel: 4, SoilSensorKey: nil, Enabled: false,
		MaxFloodSeconds: 900, MaxPumpSeconds: 800, MinReservoirLevel: &lvl, ConfigJSON: `{"x":1}`}
	if err := r.Update(upd); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.GetByKey("renamed"); got != nil {
		t.Error("Update changed zone_key")
	}
	got, _ := r.GetByKey("zone_1")
	if got.Name != "Top shelf" || got.ValveRelayChannel != 4 || got.SoilSensorKey != nil || got.Enabled ||
		got.MaxFloodSeconds != 900 || got.MaxPumpSeconds != 800 || got.MinReservoirLevel == nil || *got.MinReservoirLevel != 3 || got.ConfigJSON != `{"x":1}` {
		t.Errorf("updated = %+v", got)
	}
	if other, _ := r.GetByKey("zone_2"); other.Name != "Shelf 2" || other.ValveRelayChannel != 3 {
		t.Errorf("update touched zone_2: %+v", other)
	}
}

func TestZoneListOrderedByKey(t *testing.T) {
	r := NewZoneRepo(openTestDB(t))
	if got, err := r.List(); err != nil || got != nil {
		t.Fatalf("empty list = %+v (%v)", got, err)
	}
	for _, k := range []string{"zone_3", "zone_1", "zone_2"} {
		r.Insert(Zone{ZoneKey: k, Name: k, ConfigJSON: "{}"})
	}
	got, err := r.List()
	if err != nil || len(got) != 3 || got[0].ZoneKey != "zone_1" || got[1].ZoneKey != "zone_2" || got[2].ZoneKey != "zone_3" {
		t.Fatalf("List = %+v (%v)", got, err)
	}
	// Insert writes the limits it is given, so a zero limit is stored as zero
	// rather than the schema default of 300.
	if got[0].MaxFloodSeconds != 0 {
		t.Errorf("MaxFloodSeconds = %d, Insert should write the given 0", got[0].MaxFloodSeconds)
	}
}
