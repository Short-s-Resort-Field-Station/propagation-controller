package storage

import (
	"testing"
	"time"
)

// SettingsJSON is stored and returned verbatim, and the insert returns the
// row's id; timestamps are filled by the database.
func TestSpeciesProfileInsertGetVerbatim(t *testing.T) {
	r := NewSpeciesProfileRepo(openTestDB(t))
	settings := `{"trigger_below": 25.0,  "ph":[5.5,6.5]}` // odd spacing kept as is
	id, err := r.Insert(SpeciesProfile{SpeciesID: "TADI", Stage: "Seeds", Name: "Cypress seeds", SettingsJSON: settings})
	if err != nil || id == 0 {
		t.Fatalf("insert = %d (%v)", id, err)
	}
	p, err := r.Get(id)
	if err != nil || p == nil {
		t.Fatalf("get: %v %v", p, err)
	}
	if p.ID != id || p.SpeciesID != "TADI" || p.Stage != "Seeds" || p.Name != "Cypress seeds" || p.SettingsJSON != settings {
		t.Errorf("profile = %+v", p)
	}
	if p.CreatedAt.IsZero() || p.UpdatedAt.IsZero() || time.Since(p.CreatedAt) > time.Hour {
		t.Errorf("timestamps = %v / %v", p.CreatedAt, p.UpdatedAt)
	}
}

func TestSpeciesProfileGetMissingReturnsNilNil(t *testing.T) {
	p, err := NewSpeciesProfileRepo(openTestDB(t)).Get(99)
	if p != nil || err != nil {
		t.Fatalf("missing = %+v, %v", p, err)
	}
}

// List with no species orders by species, stage, name; with a species it
// filters and orders by stage, name; no rows is an empty, non-nil slice (the
// API encodes it as [] not null).
func TestSpeciesProfileListOrderingAndFilter(t *testing.T) {
	r := NewSpeciesProfileRepo(openTestDB(t))
	if got, err := r.List(""); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty List = %#v (%v), want empty non-nil", got, err)
	}
	for _, p := range []SpeciesProfile{
		{SpeciesID: "TADI", Stage: "Trimmings", Name: "b"},
		{SpeciesID: "QUFU", Stage: "Seeds", Name: "z"},
		{SpeciesID: "TADI", Stage: "Seeds", Name: "b"},
		{SpeciesID: "TADI", Stage: "Seeds", Name: "a"},
	} {
		p.SettingsJSON = "{}"
		if _, err := r.Insert(p); err != nil {
			t.Fatal(err)
		}
	}
	key := func(ps []SpeciesProfile) string {
		s := ""
		for _, p := range ps {
			s += p.SpeciesID + "/" + p.Stage + "/" + p.Name + " "
		}
		return s
	}
	all, _ := r.List("")
	if got, want := key(all), "QUFU/Seeds/z TADI/Seeds/a TADI/Seeds/b TADI/Trimmings/b "; got != want {
		t.Errorf("List(\"\") = %q, want %q", got, want)
	}
	tadi, _ := r.List("TADI")
	if got, want := key(tadi), "TADI/Seeds/a TADI/Seeds/b TADI/Trimmings/b "; got != want {
		t.Errorf("List(TADI) = %q, want %q", got, want)
	}
	if none, err := r.List("NOPE"); err != nil || none == nil || len(none) != 0 {
		t.Errorf("List(NOPE) = %#v (%v)", none, err)
	}
}

func TestSpeciesProfileUpdateAndDelete(t *testing.T) {
	r := NewSpeciesProfileRepo(openTestDB(t))
	id, _ := r.Insert(SpeciesProfile{SpeciesID: "TADI", Stage: "Seeds", Name: "old", SettingsJSON: `{"a":1}`})
	other, _ := r.Insert(SpeciesProfile{SpeciesID: "QUFU", Stage: "", Name: "keep", SettingsJSON: `{}`})
	if err := r.Update(SpeciesProfile{ID: id, SpeciesID: "QUFU", Stage: "Suckers", Name: "new", SettingsJSON: `{"a":2}`}); err != nil {
		t.Fatal(err)
	}
	p, _ := r.Get(id)
	if p.SpeciesID != "QUFU" || p.Stage != "Suckers" || p.Name != "new" || p.SettingsJSON != `{"a":2}` {
		t.Errorf("updated = %+v", p)
	}
	if o, _ := r.Get(other); o.Name != "keep" {
		t.Errorf("update touched another row: %+v", o)
	}
	if err := r.Delete(id); err != nil {
		t.Fatal(err)
	}
	if p, _ := r.Get(id); p != nil {
		t.Error("deleted profile still present")
	}
	if o, _ := r.Get(other); o == nil {
		t.Error("delete removed another row")
	}
}
