package storage

import "testing"

// TestLastWateringSkipsDrainsAndRefusals: "Last Water" is the last cycle that
// ran the pump, not a later drain, purge or refused attempt.
func TestLastWateringSkipsDrainsAndRefusals(t *testing.T) {
	db := openTestDB(t)
	zones := NewZoneRepo(db)
	if err := zones.Insert(Zone{ZoneKey: "zone_1", Name: "Shelf 1", ValveRelayChannel: 1, Enabled: true}); err != nil {
		t.Fatalf("zone: %v", err)
	}
	z, _ := zones.GetByKey("zone_1")
	cycles := NewCycleRepo(db)
	secs := func(n int) *int { return &n }
	str := func(v string) *string { return &v }

	soak, _ := cycles.Insert(CycleStart{ZoneID: z.ID, RequestedSeconds: 900, TriggerType: "moisture"})
	cycles.Finish(soak, secs(900), "complete", nil, nil, nil, nil)
	drain, _ := cycles.Insert(CycleStart{ZoneID: z.ID, TriggerType: "system", TriggerSource: str("drain")})
	cycles.Finish(drain, secs(0), "complete", nil, nil, nil, nil)
	purge, _ := cycles.Insert(CycleStart{ZoneID: z.ID, TriggerType: "system", TriggerSource: str("purge")})
	cycles.Finish(purge, secs(0), "complete", nil, nil, nil, nil)
	refused, _ := cycles.Insert(CycleStart{ZoneID: z.ID, RequestedSeconds: 900, TriggerType: "manual_web"})
	cycles.Finish(refused, nil, "aborted", str("pump is locked out"), nil, nil, nil)

	last, err := cycles.LastForZone(z.ID)
	if err != nil || last == nil || last.ID != refused {
		t.Fatalf("LastForZone = %+v, %v; want the refused attempt", last, err)
	}
	lw, err := cycles.LastWateringForZone(z.ID)
	if err != nil || lw == nil || lw.ID != soak {
		t.Fatalf("LastWateringForZone = %+v, %v; want the soak (id %d)", lw, err, soak)
	}
}
