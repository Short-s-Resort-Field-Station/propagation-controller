package storage

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestMigration013FoldsSpeciesSlotsIntoList: every older shape of a shelf's
// species ends up as species_list only, and nothing else in the config moves.
func TestMigration013FoldsSpeciesSlotsIntoList(t *testing.T) {
	db := openTestDB(t)
	if _, err := db.Exec(`DELETE FROM schema_migrations WHERE version = 13`); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct{ before, after string }{
		"zone_1": { // two slots, no list
			`{"drain_seconds":300,"species":"Buttonbush","species_latin":"Cephalanthus occidentalis","species2":"Inland Sea Oats","species2_latin":"Chasmanthium latifolium"}`,
			`{"drain_seconds":300,"species_list":[{"name":"Buttonbush","latin":"Cephalanthus occidentalis"},{"name":"Inland Sea Oats","latin":"Chasmanthium latifolium"}]}`},
		"zone_2": { // list with mirrored slots: the list wins
			`{"species":"Agarita","species2":"Chickasaw Plum","species_list":[{"name":"Agarita"},{"name":"Chickasaw Plum"},{"name":"Eastern Cottonwood"}]}`,
			`{"species_list":[{"name":"Agarita"},{"name":"Chickasaw Plum"},{"name":"Eastern Cottonwood"}]}`},
		"zone_3": { // one slot
			`{"species":"Texas Mountain Laurel"}`,
			`{"species_list":[{"name":"Texas Mountain Laurel","latin":""}]}`},
		"zone_4": { // only the second slot
			`{"species2":"Butterfly Weed","species2_latin":"Asclepias tuberosa"}`,
			`{"species_list":[{"name":"Butterfly Weed","latin":"Asclepias tuberosa"}]}`},
		"zone_5": { // vacant
			`{"drain_seconds":300}`,
			`{"drain_seconds":300}`},
	}
	zones := NewZoneRepo(db)
	for key, c := range cases {
		if err := zones.Insert(Zone{ZoneKey: key, Name: key, ValveRelayChannel: 1, Enabled: true, ConfigJSON: c.before}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO irrigation_zones (zone_key, name, valve_relay_channel, config_json) VALUES ('zone_bad', 'bad', 1, '{not json')`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for key, c := range cases {
		z, _ := zones.GetByKey(key)
		var got, want any
		if err := json.Unmarshal([]byte(z.ConfigJSON), &got); err != nil {
			t.Fatalf("%s: %v (%s)", key, err, z.ConfigJSON)
		}
		_ = json.Unmarshal([]byte(c.after), &want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got  %s\n want %s", key, z.ConfigJSON, c.after)
		}
	}
	if bad, _ := zones.GetByKey("zone_bad"); bad.ConfigJSON != "{not json" {
		t.Errorf("an unreadable config must be left alone, got %q", bad.ConfigJSON)
	}
}

// TestMigration014AddsRequestedBy: the migration applies on a database that
// already holds relay actions and cycles, leaves those rows' requested_by
// NULL, and new rows store the person.
func TestMigration014AddsRequestedBy(t *testing.T) {
	db := openTestDB(t)
	// Rewind to the schema before 014, then write rows as the old code did.
	for _, stmt := range []string{
		`ALTER TABLE relay_actions DROP COLUMN requested_by`,
		`ALTER TABLE irrigation_cycles DROP COLUMN requested_by`,
		`DELETE FROM schema_migrations WHERE version = 14`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	zones := NewZoneRepo(db)
	if err := zones.Insert(Zone{ZoneKey: "zone_1", Name: "Shelf 1", ValveRelayChannel: 1, Enabled: true, ConfigJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
	zone, _ := zones.GetByKey("zone_1")
	if _, err := db.Exec(`INSERT INTO relay_actions (relay_channel, requested_state, actor, success, occurred_at)
		VALUES (1, 'on', 'manual_web', 1, '2026-11-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO irrigation_cycles (zone_id, started_at, trigger_type, result)
		VALUES (?, '2026-11-01T00:00:00Z', 'manual_web', 'complete')`, zone.ID); err != nil {
		t.Fatal(err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	actions, err := NewRelayActionRepo(db).List(nil, nil, 10)
	if err != nil || len(actions) != 1 {
		t.Fatalf("relay actions: %v %+v", err, actions)
	}
	if actions[0].RequestedBy != nil {
		t.Errorf("an old relay action must stay NULL, got %q", *actions[0].RequestedBy)
	}
	cycles := NewCycleRepo(db)
	old, err := cycles.List("", 10)
	if err != nil || len(old) != 1 {
		t.Fatalf("cycles: %v %+v", err, old)
	}
	if old[0].RequestedBy != nil {
		t.Errorf("an old cycle must stay NULL, got %q", *old[0].RequestedBy)
	}

	id, err := cycles.Insert(CycleStart{ZoneID: zone.ID, RequestedSeconds: 60, TriggerType: "manual_web", RequestedBy: "grower1"})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := cycles.Get(id); c.RequestedBy == nil || *c.RequestedBy != "grower1" {
		t.Errorf("new cycle requested_by = %v, want grower1", c.RequestedBy)
	}
	name := "grower1"
	if err := NewRelayActionRepo(db).Insert(RelayAction{RelayChannel: 2, RequestedState: "on", Actor: "manual_web", RequestedBy: &name, Success: true}); err != nil {
		t.Fatal(err)
	}
	if actions, _ := NewRelayActionRepo(db).List(nil, nil, 1); actions[0].RequestedBy == nil || *actions[0].RequestedBy != "grower1" {
		t.Errorf("new relay action requested_by = %v, want grower1", actions[0].RequestedBy)
	}
	// A cycle nobody asked for stores NULL, not "".
	id, _ = cycles.Insert(CycleStart{ZoneID: zone.ID, RequestedSeconds: 60, TriggerType: TriggerSchedule})
	if c, _ := cycles.Get(id); c.RequestedBy != nil {
		t.Errorf("scheduled cycle requested_by = %q, want NULL", *c.RequestedBy)
	}
}

// TestMigration015DropsCameraTables: on a database from before the split, with
// the camera tables and rows in them, the migration removes the tables and the
// cameras' settings row and leaves the other settings alone. On a fresh
// database (no camera tables) it is a no-op.
func TestMigration015DropsCameraTables(t *testing.T) {
	db := openTestDB(t)
	for _, stmt := range []string{
		`DELETE FROM schema_migrations WHERE version = 15`,
		`CREATE TABLE vision_cameras (camera_key TEXT PRIMARY KEY)`,
		`CREATE TABLE vision_devices (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE vision_captures (id INTEGER PRIMARY KEY, camera_key TEXT)`,
		`CREATE TABLE vision_observations (id INTEGER PRIMARY KEY, capture_id INTEGER NOT NULL REFERENCES vision_captures(id) ON DELETE CASCADE)`,
		`CREATE TABLE vision_alerts (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE vision_labels (capture_id INTEGER PRIMARY KEY REFERENCES vision_captures(id) ON DELETE CASCADE)`,
		`CREATE TABLE vision_measures (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE vision_assessments (capture_id INTEGER PRIMARY KEY REFERENCES vision_captures(id) ON DELETE CASCADE)`,
		`INSERT INTO vision_captures (id, camera_key) VALUES (1, 'shelf-2')`,
		`INSERT INTO vision_labels (capture_id) VALUES (1)`,
		`INSERT INTO vision_assessments (capture_id) VALUES (1)`,
		`INSERT INTO settings (key, value_json) VALUES ('vision', '{}'), ('keep_me', '1')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name LIKE 'vision_%'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("camera tables left: %d (%v)", n, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'vision'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("vision settings rows left: %d (%v)", n, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'keep_me'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("other settings must stay: %d (%v)", n, err)
	}

	// Fresh database: applies cleanly with nothing to drop.
	if err := Migrate(openTestDB(t)); err != nil {
		t.Fatalf("fresh migrate: %v", err)
	}
}
