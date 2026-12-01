package storage

import "testing"

func TestSettingsGetUnsetIsNotOK(t *testing.T) {
	v, ok, err := NewSettingsRepo(openTestDB(t)).Get("missing")
	if v != "" || ok || err != nil {
		t.Fatalf("unset = %q ok=%v err=%v", v, ok, err)
	}
}

func TestSettingsSetOverwrites(t *testing.T) {
	r := NewSettingsRepo(openTestDB(t))
	r.Set("pump_seconds", "1020")
	if err := r.Set("pump_seconds", "600"); err != nil {
		t.Fatal(err)
	}
	v, ok, _ := r.Get("pump_seconds")
	if !ok || v != "600" {
		t.Fatalf("after overwrite = %q ok=%v", v, ok)
	}
	all, _ := r.All()
	if len(all) != 1 {
		t.Errorf("All = %v, want one key", all)
	}
}

// SetString stores JSON (quotes and escapes included) and GetString decodes
// it; GetString gives "" with no error for unset or non-string values.
func TestSettingsStringHelpers(t *testing.T) {
	r := NewSettingsRepo(openTestDB(t))
	tricky := `Shelf "2" \ back`
	if err := r.SetString("label", tricky); err != nil {
		t.Fatal(err)
	}
	raw, _, _ := r.Get("label")
	if raw != `"Shelf \"2\" \\ back"` {
		t.Errorf("stored raw = %s", raw)
	}
	if got, err := r.GetString("label"); err != nil || got != tricky {
		t.Errorf("GetString = %q (%v)", got, err)
	}
	if got, err := r.GetString("unset"); got != "" || err != nil {
		t.Errorf("unset = %q (%v)", got, err)
	}
	r.Set("number", "42")
	if got, err := r.GetString("number"); got != "" || err != nil {
		t.Errorf("non-string = %q (%v), want empty", got, err)
	}
	r.Set("broken", "{not json")
	if got, err := r.GetString("broken"); got != "" || err != nil {
		t.Errorf("invalid json = %q (%v), want empty", got, err)
	}
}

func TestSettingsAllReturnsRawValues(t *testing.T) {
	r := NewSettingsRepo(openTestDB(t))
	if all, err := r.All(); err != nil || all == nil || len(all) != 0 {
		t.Fatalf("empty All = %v (%v), want empty non-nil map", all, err)
	}
	r.Set("b", `{"x":1}`)
	r.SetString("a", "hi")
	all, err := r.All()
	if err != nil || len(all) != 2 || all["a"] != `"hi"` || all["b"] != `{"x":1}` {
		t.Fatalf("All = %v (%v)", all, err)
	}
}
