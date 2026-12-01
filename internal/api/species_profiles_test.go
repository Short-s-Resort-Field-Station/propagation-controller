package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

type profileReply struct {
	ID        int64           `json:"id"`
	SpeciesID string          `json:"species_id"`
	Stage     string          `json:"stage"`
	Name      string          `json:"name"`
	Settings  json.RawMessage `json:"settings"`
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
}

const buttonbushSettings = `{"moisture":{"trigger_below":35,"recovered_above":50,"run_duration_seconds":600},"ec":{"min":800,"max":1400}}`

func createProfile(t *testing.T, f *fullServer, species, stage, name string) profileReply {
	t.Helper()
	body := fmt.Sprintf(`{"species_id":%q,"stage":%q,"name":%q,"settings":%s}`, species, stage, name, buttonbushSettings)
	w := f.call("POST", "/species-profiles", rack, "", body)
	if w.Code != http.StatusCreated {
		t.Fatalf("create %s: %d %s", name, w.Code, w.Body.String())
	}
	var p profileReply
	decode(t, w, &p)
	return p
}

func TestSpeciesProfileCRUD(t *testing.T) {
	f := newFullServer(t)
	p := createProfile(t, f, "  cephalanthus-occidentalis ", " rooting ", "  Buttonbush cuttings ")
	if p.ID == 0 || p.SpeciesID != "cephalanthus-occidentalis" || p.Stage != "rooting" || p.Name != "Buttonbush cuttings" ||
		p.CreatedAt == "" || p.UpdatedAt == "" {
		t.Fatalf("created (fields trimmed): %+v", p)
	}
	var settings map[string]any
	if err := json.Unmarshal(p.Settings, &settings); err != nil || settings["ec"] == nil {
		t.Fatalf("settings must come back as an object: %s", p.Settings)
	}
	if n := len(f.eventsOfType(t, "species_profile_saved")); n != 1 {
		t.Fatalf("want one species_profile_saved event, got %d", n)
	}

	var got profileReply
	w := f.call("GET", fmt.Sprintf("/species-profiles/%d", p.ID), visitor, "", "")
	decode(t, w, &got)
	if w.Code != http.StatusOK || got.ID != p.ID || got.Name != p.Name {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	if w := f.call("GET", "/species-profiles/999", visitor, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("get unknown: want 404, got %d", w.Code)
	}
	if w := f.call("GET", "/species-profiles/abc", visitor, "", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("get non-integer id: want 400, got %d", w.Code)
	}

	// PUT: name and stage change, species does not; a blank name keeps the
	// old one, and no settings keeps the old settings.
	w = f.call("PUT", fmt.Sprintf("/species-profiles/%d", p.ID), rack, "",
		`{"species_id":"something-else","stage":"hardening","name":"Buttonbush, hardening"}`)
	decode(t, w, &got)
	if w.Code != http.StatusOK || got.SpeciesID != "cephalanthus-occidentalis" || got.Stage != "hardening" ||
		got.Name != "Buttonbush, hardening" || string(got.Settings) != buttonbushSettings {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	w = f.call("PUT", fmt.Sprintf("/species-profiles/%d", p.ID), rack, "", `{"name":"  ","settings":{"temp":{"min":18,"max":26}}}`)
	decode(t, w, &got)
	if w.Code != http.StatusOK || got.Name != "Buttonbush, hardening" || got.Stage != "hardening" || string(got.Settings) != `{"temp":{"min":18,"max":26}}` {
		t.Fatalf("put with a blank name and no stage keeps both: %d %s", w.Code, w.Body.String())
	}
	w = f.call("PUT", fmt.Sprintf("/species-profiles/%d", p.ID), rack, "", `{"stage":""}`)
	decode(t, w, &got)
	if w.Code != http.StatusOK || got.Stage != "" {
		t.Fatalf("an empty stage clears it: %d %s", w.Code, w.Body.String())
	}
	if w := f.call("PUT", "/species-profiles/999", rack, "", `{"name":"x"}`); w.Code != http.StatusNotFound {
		t.Fatalf("put unknown: want 404, got %d", w.Code)
	}
	if w := f.call("PUT", fmt.Sprintf("/species-profiles/%d", p.ID), rack, "", `{"name":`); w.Code != http.StatusBadRequest {
		t.Fatalf("put bad JSON: want 400, got %d", w.Code)
	}

	if w := f.call("DELETE", fmt.Sprintf("/species-profiles/%d", p.ID), visitor, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor delete: want 401, got %d", w.Code)
	}
	w = f.call("DELETE", fmt.Sprintf("/species-profiles/%d", p.ID), rack, "", "")
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("delete: want 204 with no body, got %d %q", w.Code, w.Body.String())
	}
	if w := f.call("GET", fmt.Sprintf("/species-profiles/%d", p.ID), visitor, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("get after delete: want 404, got %d", w.Code)
	}
	if w := f.call("DELETE", "/species-profiles/abc", rack, "", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("delete non-integer id: want 400, got %d", w.Code)
	}
}

func TestSpeciesProfileListFilter(t *testing.T) {
	f := newFullServer(t)
	var empty struct{ Profiles []profileReply }
	w := f.call("GET", "/species-profiles", visitor, "", "")
	decode(t, w, &empty)
	if w.Code != http.StatusOK || empty.Profiles == nil || len(empty.Profiles) != 0 {
		t.Fatalf("empty list must be [], got %s", w.Body.String())
	}
	createProfile(t, f, "cephalanthus-occidentalis", "rooting", "Buttonbush rooting")
	createProfile(t, f, "cephalanthus-occidentalis", "hardening", "Buttonbush hardening")
	createProfile(t, f, "taxodium-distichum", "seedling", "Bald cypress")

	var list struct{ Profiles []profileReply }
	decode(t, f.call("GET", "/species-profiles", visitor, "", ""), &list)
	if len(list.Profiles) != 3 {
		t.Fatalf("all profiles: %+v", list.Profiles)
	}
	decode(t, f.call("GET", "/species-profiles?species=cephalanthus-occidentalis", visitor, "", ""), &list)
	if len(list.Profiles) != 2 {
		t.Fatalf("filtered list: %+v", list.Profiles)
	}
	for _, p := range list.Profiles {
		if p.SpeciesID != "cephalanthus-occidentalis" {
			t.Fatalf("filter let through %+v", p)
		}
	}
	decode(t, f.call("GET", "/species-profiles?species=quercus-alba", visitor, "", ""), &list)
	if len(list.Profiles) != 0 {
		t.Fatalf("no match: %+v", list.Profiles)
	}
}

func TestSpeciesProfileInvalidSettings(t *testing.T) {
	f := newFullServer(t)
	for name, body := range map[string]string{
		"bad JSON":             `{"species_id":`,
		"no species":           `{"name":"x","settings":{}}`,
		"blank name":           `{"species_id":"s","name":"   ","settings":{}}`,
		"no settings":          `{"species_id":"s","name":"x"}`,
		"settings not object":  `{"species_id":"s","name":"x","settings":"wet"}`,
		"ec backwards":         `{"species_id":"s","name":"x","settings":{"ec":{"min":1400,"max":800}}}`,
		"temp empty band":      `{"species_id":"s","name":"x","settings":{"temp":{"min":20,"max":20}}}`,
		"recovered at trigger": `{"species_id":"s","name":"x","settings":{"moisture":{"trigger_below":40,"recovered_above":40}}}`,
	} {
		if w := f.call("POST", "/species-profiles", rack, "", body); w.Code != http.StatusBadRequest {
			t.Errorf("create, %s: want 400, got %d %s", name, w.Code, w.Body.String())
		}
	}
	p := createProfile(t, f, "s", "", "x")
	w := f.call("PUT", fmt.Sprintf("/species-profiles/%d", p.ID), rack, "", `{"settings":{"ec":{"min":5,"max":1}}}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("put with backwards EC: want 400, got %d", w.Code)
	}
	var got profileReply
	decode(t, f.call("GET", fmt.Sprintf("/species-profiles/%d", p.ID), visitor, "", ""), &got)
	if string(got.Settings) != buttonbushSettings {
		t.Fatalf("a refused PUT changed the settings: %s", got.Settings)
	}
}

func TestDeleteUnknownSpeciesProfile(t *testing.T) {
	f := newFullServer(t)
	if w := f.call("DELETE", fmt.Sprintf("/species-profiles/%d", 999), rack, "", ""); w.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d", w.Code)
	}
}
