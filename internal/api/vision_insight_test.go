package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"propagation-controller/internal/assess"
	"propagation-controller/internal/irrigation"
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

// TestAINames: the vision model's confident species wins over the shape
// rule, a low-confidence one does not, a person's name wins over both, and a
// box it calls not-a-plant is marked.
func TestAINames(t *testing.T) {
	cands := []shelfSpecies{{Name: "Texas Mountain Laurel"}, {Name: "Chickasaw Plum"}}
	plants := []visionPlant{{}, {}, {Species: "Chickasaw Plum"}, {}, {}}
	names := namePlants(cands, plants)
	r := &assess.Result{
		Plants: []assess.PlantReading{
			{N: 1, Species: "texas mountain laurel", Confidence: "high", Health: "healthy", Note: "glossy pinnate leaves"},
			{N: 2, Species: "Chickasaw Plum", Confidence: "low", Health: "wilting", Note: "drooping"},
			{N: 3, Species: "Texas Mountain Laurel", Confidence: "high", Health: "healthy"},
			{N: 5, Species: "Chickasaw Plum (prunus angustifolia)", Confidence: "medium", Health: "healthy"},
		},
		NotPlantBoxes: []int{4},
	}
	got := aiNames(names, plants, r, cands)
	if got[0].Species != "Texas Mountain Laurel" || !got[0].Sure || got[0].Note == "" {
		t.Errorf("confident model name should win: %+v", got[0])
	}
	if got[1].Species != "" || got[1].Health != "wilting" {
		t.Errorf("low confidence must not name, but health still shows: %+v", got[1])
	}
	if got[2].Species != "Chickasaw Plum" || got[2].Why != "named by a person" {
		t.Errorf("a person's name must win over the model: %+v", got[2])
	}
	if got[3].Why != "vision model: not a plant" {
		t.Errorf("not-a-plant box not marked: %+v", got[3])
	}
	if got[4].Species != "Chickasaw Plum" {
		t.Errorf("a name with the Latin in brackets should still match: %+v", got[4])
	}
}

// TestAssessWithoutKey: asking for an assessment with no key installed says so.
func TestAssessWithoutKey(t *testing.T) {
	s, h := newVisionServer(t)
	s.aiRunning = map[int64]bool{}
	token := setupCamera(t, h)
	w := upload(h, token, visitor, time.Now(), [2]int{16, 16}, 20, tinyJPEG)
	var made struct{ ID int64 }
	_ = json.Unmarshal(w.Body.Bytes(), &made)
	if w := doJSON(h, "POST", "/vision/captures/"+itoa(made.ID)+"/assess", rack, ""); w.Code != http.StatusConflict {
		t.Fatalf("assess without a key: want 409, got %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(h, "POST", "/vision/captures/"+itoa(made.ID)+"/assess", visitor, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor assess: want 401, got %d", w.Code)
	}
}

// TestTrainingSet: only checked stills go in, in the YOLO layout, Steward only.
func TestTrainingSet(t *testing.T) {
	_, h := newVisionServer(t)
	token := setupCamera(t, h)
	// Two stills; only the second gets a person's correction.
	for i := 0; i < 2; i++ {
		upload(h, token, visitor, time.Now().Add(time.Duration(i)*time.Minute), [2]int{16, 16}, 20, tinyJPEG)
	}
	if w := doJSON(h, "PUT", "/vision/captures/2/plants", rack,
		`{"plants":[{"x":0.1,"y":0.1,"w":0.2,"h":0.2,"species":"Buttonbush"},{"x":0.5,"y":0.5,"w":0.1,"h":0.1}]}`); w.Code != 200 {
		t.Fatalf("correction: %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(h, "GET", "/vision/training-set.zip", visitor, ""); w.Code != http.StatusForbidden {
		t.Fatalf("visitor export: want 403, got %d", w.Code)
	}
	w := doJSON(h, "GET", "/vision/training-set.zip", rack, "")
	if w.Code != 200 {
		t.Fatalf("export: %d %s", w.Code, w.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = string(b)
	}
	if _, ok := files["images/1.jpg"]; ok {
		t.Error("an unchecked still must not be exported")
	}
	if files["classes.txt"] != "plant\nButtonbush\n" {
		t.Errorf("classes: %q", files["classes.txt"])
	}
	if files["labels/2.txt"] != "1 0.20000 0.20000 0.20000 0.20000\n0 0.55000 0.55000 0.10000 0.10000\n" {
		t.Errorf("labels: %q", files["labels/2.txt"])
	}
}

// TestNamePlantsManySpecies: with one grass among several shrubs the grass
// is still picked out by shape, and a broad plant says which shrubs it could be.
func TestNamePlantsManySpecies(t *testing.T) {
	cands := []shelfSpecies{{Name: "Texas Mountain Laurel", Category: "shrub"}, {Name: "Chickasaw Plum", Category: "wildlife"},
		{Name: "Agarita", Category: "shrub"}, {Name: "Inland Sea Oats", Category: "grass"}}
	got := namePlants(cands, []visionPlant{{Elong: f(6), Fill: f(0.2)}, {Elong: f(1.1), Fill: f(0.5)}})
	if got[0].Species != "Inland Sea Oats" {
		t.Errorf("grass not picked out: %+v", got[0])
	}
	if got[1].Species != "" || !strings.Contains(got[1].Why, "Agarita") {
		t.Errorf("a broad plant among three shrubs must stay unsure and list them: %+v", got[1])
	}
}

func TestCleanSpeciesList(t *testing.T) {
	got, err := cleanSpeciesList([]irrigation.SpeciesEntry{{Name: " Agarita "}, {Name: ""}, {Name: "agarita"}, {Name: "Chickasaw Plum", Latin: "Prunus angustifolia"}})
	if err != nil || len(got) != 2 || got[0].Name != "Agarita" || got[1].Latin != "Prunus angustifolia" {
		t.Fatalf("clean: %+v %v", got, err)
	}
	long := make([]irrigation.SpeciesEntry, irrigation.MaxShelfSpecies+1)
	for i := range long {
		long[i].Name = fmt.Sprintf("Species %d", i)
	}
	if _, err := cleanSpeciesList(long); err == nil {
		t.Error("too many species should be refused")
	}
}
