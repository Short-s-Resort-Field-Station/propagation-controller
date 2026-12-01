package irrigation

import (
	"testing"

	"propagation-controller/internal/storage"
)

func TestConfigOf(t *testing.T) {
	if c, err := ConfigOf(nil); err != nil || c.DrainSeconds != 0 {
		t.Fatalf("nil zone: %+v, %v", c, err)
	}
	if c, err := ConfigOf(&storage.Zone{ZoneKey: "zone_1"}); err != nil || c.DrainSeconds != 0 {
		t.Fatalf("empty config: %+v, %v", c, err)
	}
	c, err := ConfigOf(&storage.Zone{ZoneKey: "zone_1", ConfigJSON: `{"drain_seconds":300,"purge_seconds":60}`})
	if err != nil || c.DrainSeconds != 300 || c.PurgeSeconds != 60 {
		t.Fatalf("good config: %+v, %v", c, err)
	}
	c, err = ConfigOf(&storage.Zone{ZoneKey: "zone_1", ConfigJSON: `{"drain_seconds":`})
	if err == nil {
		t.Fatal("a malformed config should return an error")
	}
	if c.DrainSeconds != 0 {
		t.Fatalf("a malformed config should give the zero config, got %+v", c)
	}
}

func TestSoakSeconds(t *testing.T) {
	zone := &storage.Zone{ZoneKey: "zone_1", ConfigJSON: `{"default_run_seconds":90}`}
	if n, _ := SoakSeconds(zone, &storage.MoistureRule{RunDurationSeconds: 1020}); n != 1020 {
		t.Errorf("rule soak should win, got %d", n)
	}
	if n, _ := SoakSeconds(zone, &storage.MoistureRule{}); n != 90 {
		t.Errorf("a rule with no soak time falls back to the zone default, got %d", n)
	}
	if n, _ := SoakSeconds(zone, nil); n != 90 {
		t.Errorf("no rule: zone default, got %d", n)
	}
	if n, _ := SoakSeconds(&storage.Zone{}, nil); n != 60 {
		t.Errorf("no rule, no default: 60 s, got %d", n)
	}
	if n, _ := SoakSeconds(nil, nil); n != 60 {
		t.Errorf("unknown zone: 60 s, got %d", n)
	}
	if n, err := SoakSeconds(&storage.Zone{ConfigJSON: "{"}, nil); n != 60 || err == nil {
		t.Errorf("unreadable config: 60 s and an error, got %d, %v", n, err)
	}
}
