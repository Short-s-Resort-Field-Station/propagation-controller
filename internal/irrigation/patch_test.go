package irrigation

import (
	"errors"
	"fmt"
	"testing"

	"propagation-controller/internal/storage"
)

func TestCleanSpeciesList(t *testing.T) {
	got, err := CleanSpeciesList([]SpeciesEntry{{Name: " Agarita "}, {Name: ""}, {Name: "agarita"}, {Name: "Chickasaw Plum", Latin: "Prunus angustifolia"}})
	if err != nil || len(got) != 2 || got[0].Name != "Agarita" || got[1].Latin != "Prunus angustifolia" {
		t.Fatalf("clean: %+v %v", got, err)
	}
	long := make([]SpeciesEntry, MaxShelfSpecies+1)
	for i := range long {
		long[i].Name = fmt.Sprintf("Species %d", i)
	}
	if _, err := CleanSpeciesList(long); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("too many species should be an invalid request, got %v", err)
	}
}

func TestApplyPatch(t *testing.T) {
	i := func(n int) *int { return &n }
	f := func(v float64) *float64 { return &v }
	str := func(v string) *string { return &v }
	z := storage.Zone{ZoneKey: "zone_1", Name: "Shelf 1", MaxFloodSeconds: 1800, MaxPumpSeconds: 1800,
		ConfigJSON: `{"drain_seconds":300,"purge_seconds":60,"ec_min":500}`}
	err := ApplyPatch(&z, ZonePatch{Name: str("Shelf One"), DrainSeconds: i(600), ECMin: f(0), TempMinF: f(65),
		SpeciesList: &[]SpeciesEntry{{Name: "Agarita"}}, SoilSensorKey: str("")})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := ConfigOf(&z)
	if z.Name != "Shelf One" || c.DrainSeconds != 600 || c.PurgeSeconds != 60 || c.ECMin != nil ||
		c.TempMinF == nil || *c.TempMinF != 65 || len(c.SpeciesList) != 1 || z.SoilSensorKey != nil {
		t.Fatalf("patch applied wrong: %+v %+v", z, c)
	}
	before := z
	for name, p := range map[string]ZonePatch{
		"drain too long":    {Name: str("x"), DrainSeconds: i(MaxDrainSeconds + 1)},
		"negative purge":    {PurgeSeconds: i(-1)},
		"purge delay > day": {PurgeDelaySeconds: i(MaxPurgeDelaySeconds + 1)},
		"tiny flood cap":    {MaxFloodSeconds: i(4)},
	} {
		if err := ApplyPatch(&z, p); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%s: want ErrInvalidRequest, got %v", name, err)
		}
		if z != before {
			t.Errorf("%s: a refused patch changed the zone: %+v", name, z)
		}
	}
	bad := storage.Zone{ConfigJSON: "{"}
	if err := ApplyPatch(&bad, ZonePatch{Name: str("x")}); err == nil || errors.Is(err, ErrInvalidRequest) {
		t.Errorf("an unreadable config must be an error but not a bad request, got %v", err)
	}
	if bad.ConfigJSON != "{" {
		t.Error("an unreadable config must not be overwritten")
	}
}
