package irrigation

import (
	"encoding/json"
	"testing"
)

// TestSpeciesListMirrorsFirstTwo: a shelf's species list keeps the old two
// slots filled from its first two entries, and old configs read as a list.
func TestSpeciesListMirrorsFirstTwo(t *testing.T) {
	var c ZoneConfig
	c.SetSpecies([]SpeciesEntry{{"Texas Mountain Laurel", "Sophora secundiflora"}, {"Chickasaw Plum", "Prunus angustifolia"}, {"Agarita", "Mahonia trifoliolata"}})
	if c.Species != "Texas Mountain Laurel" || c.Species2 != "Chickasaw Plum" || c.Species2Latin != "Prunus angustifolia" || len(c.AllSpecies()) != 3 {
		t.Fatalf("mirror wrong: %+v", c)
	}
	c.SetSpecies([]SpeciesEntry{{"Agarita", ""}})
	if c.Species != "Agarita" || c.Species2 != "" || len(c.AllSpecies()) != 1 {
		t.Fatalf("shrinking to one: %+v", c)
	}
	c.SetSpecies(nil)
	if c.Species != "" || c.SpeciesList != nil || len(c.AllSpecies()) != 0 {
		t.Fatalf("clearing: %+v", c)
	}
	var old ZoneConfig
	_ = json.Unmarshal([]byte(`{"species":"Buttonbush","species2":"Inland Sea Oats"}`), &old)
	if l := old.AllSpecies(); len(l) != 2 || l[1].Name != "Inland Sea Oats" {
		t.Fatalf("an old two-slot config should read as a list: %+v", l)
	}
}
