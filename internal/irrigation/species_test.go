package irrigation

import "testing"

// TestSetSpecies: a shelf's species are its list, in order; an empty list
// clears them.
func TestSetSpecies(t *testing.T) {
	var c ZoneConfig
	c.SetSpecies([]SpeciesEntry{{"Texas Mountain Laurel", "Sophora secundiflora"}, {"Chickasaw Plum", "Prunus angustifolia"}, {"Agarita", "Mahonia trifoliolata"}})
	if l := c.SpeciesList; len(l) != 3 || l[1].Name != "Chickasaw Plum" {
		t.Fatalf("list wrong: %+v", l)
	}
	c.SetSpecies([]SpeciesEntry{})
	if c.SpeciesList != nil || len(c.SpeciesList) != 0 {
		t.Fatalf("clearing: %+v", c)
	}
}
