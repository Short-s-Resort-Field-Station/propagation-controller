package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"propagation-controller/internal/storage"
)

func f(v float64) *float64 { return &v }

// TestNamePlants: shape names a grass apart from a broad-leaved plant; two
// broad-leaved species stay unsure; a person's name always wins.
func TestNamePlants(t *testing.T) {
	grassShelf := []shelfSpecies{{Name: "Buttonbush", Category: "shrub"}, {Name: "Inland Sea Oats", Category: "grass"}}
	got := namePlants(grassShelf, []visionPlant{
		{Elong: f(7.1), Fill: f(0.21)},                       // grass blade
		{Elong: f(1.1), Fill: f(0.3)},                        // broad seedling
		{Elong: f(2.5), Fill: f(0.3)},                        // in between
		{Elong: f(7.1), Fill: f(0.2), Species: "Buttonbush"}, // a person said so
		{}, // drawn by hand, no shape
		{Elong: f(4.2), Fill: f(0.16), Kind: "pink"}, // a long pink leaf
	})
	want := []string{"Inland Sea Oats", "Buttonbush", "", "Buttonbush", "", "Buttonbush"}
	for i, w := range want {
		if got[i].Species != w {
			t.Errorf("plant %d: got %q (%s), want %q", i, got[i].Species, got[i].Why, w)
		}
	}
	if !got[3].Sure || got[3].Why != "named by a person" {
		t.Errorf("a person's name must win: %+v", got[3])
	}
	broad := []shelfSpecies{{Name: "Texas Mountain Laurel", Category: "shrub"}, {Name: "Chickasaw Plum", Category: "wildlife"}}
	if n := namePlants(broad, []visionPlant{{Elong: f(1.0), Fill: f(0.5)}}); n[0].Species != "" || n[0].Sure {
		t.Errorf("two broad-leaved species must stay unsure: %+v", n[0])
	}
	if n := namePlants(broad[:1], []visionPlant{{}}); n[0].Species != "Texas Mountain Laurel" || !n[0].Sure {
		t.Errorf("a one-species shelf names every plant: %+v", n[0])
	}
}

// TestVisionMeasuresAndWater: the box posts tray measurements with its
// token; signed-in people read them back on the water chart.
func TestVisionMeasuresAndWater(t *testing.T) {
	_, h := newVisionServer(t)
	token := setupCamera(t, h)
	post := func(tok, body string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/vision/measures", bytes.NewReader([]byte(body)))
		req.RemoteAddr = visitor
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	now := time.Now().UTC()
	if c := post("", `{"camera_key":"shelf-1","plants":3,"leaf_pct":12}`); c != http.StatusUnauthorized {
		t.Fatalf("measure without a token: want 401, got %d", c)
	}
	if c := post(token, `{"camera_key":"shelf-1","plants":3,"leaf_pct":120}`); c != http.StatusBadRequest {
		t.Fatalf("leaf cover over 100%%: want 400, got %d", c)
	}
	for i := 3; i >= 1; i-- {
		at := now.Add(-time.Duration(i*10) * time.Minute).Format(time.RFC3339)
		if c := post(token, `{"camera_key":"shelf-1","at":"`+at+`","plants":3,"leaf_pct":12.5}`); c != http.StatusNoContent {
			t.Fatalf("measure: want 204, got %d", c)
		}
	}
	if w := doJSON(h, "GET", "/vision/water?camera=shelf-1", visitor, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor water chart: want 401, got %d", w.Code)
	}
	var got struct {
		Measures []storage.VisionMeasure `json:"measures"`
	}
	w := doJSON(h, "GET", "/vision/water?camera=shelf-1&hours=24", rack, "")
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != 200 || len(got.Measures) != 3 || got.Measures[0].LeafPct != 12.5 {
		t.Fatalf("water chart: %d %s", w.Code, w.Body.String())
	}
}
