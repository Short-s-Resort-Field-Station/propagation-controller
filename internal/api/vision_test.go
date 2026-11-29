package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog"

	"propagation-controller/internal/auth"
	"propagation-controller/internal/logging"
	"propagation-controller/internal/storage"
)

// newVisionServer builds a Server with a real database and the vision routes
// behind the real auth middleware. Requests from 127.0.0.1 are the rack
// console (a Steward); any other address is an anonymous visitor.
func newVisionServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := storage.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s := &Server{
		vision: storage.NewVisionRepo(db), batches: storage.NewBatchRepo(db), zones: storage.NewZoneRepo(db),
		settingsRepo: storage.NewSettingsRepo(db), dataDir: dir, log: zerolog.Nop(),
		eventLog: logging.NewEventLogger(zerolog.Nop(), storage.NewEventRepo(db)),
	}
	r := chi.NewRouter()
	r.Route("/api/v1", func(r chi.Router) {
		r.Use(s.authMiddleware)
		r.Get("/vision", s.handleVisionStatus)
		r.Get("/vision/config", s.handleVisionConfig)
		r.Get("/vision/alerts", s.handleVisionAlerts)
		r.Post("/vision/alerts/{id}/ack", s.handleVisionAckAlert)
		r.Post("/vision/captures", s.handleVisionIngest)
		r.Get("/vision/captures/{id}/image", s.handleVisionImage)
		r.Get("/vision/live/{key}", s.handleVisionLiveGet)
		r.Put("/vision/live/{key}", s.handleVisionLivePut)
		r.Get("/vision/live/{key}/plants", s.handleVisionLivePlants)
		r.Post("/vision/measures", s.handleVisionPostMeasure)
		r.Get("/vision/water", s.handleVisionWater)
		r.Get("/vision/captures/{id}", s.handleVisionCapture)
		r.Put("/vision/captures/{id}/plants", s.handleVisionPutPlants)
		r.Delete("/vision/captures/{id}/plants", s.handleVisionDeletePlants)
		r.Post("/vision/captures/{id}/assess", s.handleVisionAssess)
		r.Get("/vision/training-set.zip", s.handleVisionTrainingSet)
		r.Post("/vision/capture-now", s.handleVisionCaptureNow)
		r.Put("/vision/cameras/{key}", s.handleVisionPutCamera)
		r.Get("/vision/devices", s.handleVisionDevices)
		r.Post("/vision/devices", s.handleVisionCreateDevice)
		r.Put("/settings", s.handlePutSettings)
	})
	for _, code := range []string{"M-07", "M-08"} {
		n := 16
		if _, err := s.batches.Insert(storage.Batch{BatchCode: code, Species: "Cephalanthus occidentalis",
			StartedOn: "2026-11-01", Status: "active", CountStarted: &n, CountCurrent: &n}, nil); err != nil {
			t.Fatalf("seed batch: %v", err)
		}
	}
	return s, r
}

const rack, visitor = "127.0.0.1:5000", "203.0.113.9:5000"

func doJSON(h http.Handler, method, path, from, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.RemoteAddr = from
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

var tinyJPEG = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0xFF, 0xD9}

// upload posts one capture. plants is how many of the 16 pots of each block
// show a plant; green is every pot's green cover.
func upload(h http.Handler, token, from string, at time.Time, plants [2]int, green float64, img []byte) *httptest.ResponseRecorder {
	cells := []visionCell{}
	for n := 1; n <= 32; n++ {
		block, idx := 0, n
		if n > 16 {
			block, idx = 1, n-16
		}
		cells = append(cells, visionCell{N: n, GreenPct: green, Plant: idx <= plants[block]})
	}
	meta, _ := json.Marshal(visionMeta{CameraKey: "shelf-1", CapturedAt: storage.VisionTime(at), Width: 1640, Height: 1232,
		Trays: []visionTrayResult{{Found: true, Cells: cells}}})
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("meta", string(meta))
	if img != nil {
		fw, _ := mw.CreateFormFile("image", "shot.jpg")
		_, _ = fw.Write(img)
	}
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/vision/captures", &buf)
	req.RemoteAddr = from
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

const twoBlockLayout = `{"name":"Shelf 1 camera","layout":{"trays":[{"name":"Tray A","quad":[[0.1,0.1],[0.9,0.1],[0.9,0.9],[0.1,0.9]],
	"rows":4,"cols":8,"blocks":[{"batch_code":"M-07","from":1,"to":16},{"batch_code":"M-08","from":17,"to":32}]}]}}`

func setupCamera(t *testing.T, h http.Handler) string {
	t.Helper()
	if w := doJSON(h, "PUT", "/vision/cameras/shelf-1", rack, twoBlockLayout); w.Code != 200 {
		t.Fatalf("add camera: %d %s", w.Code, w.Body.String())
	}
	w := doJSON(h, "POST", "/vision/devices", rack, `{"name":"Jetson"}`)
	var dev struct{ Token string }
	_ = json.Unmarshal(w.Body.Bytes(), &dev)
	if w.Code != 201 || !strings.HasPrefix(dev.Token, "pv_") {
		t.Fatalf("add device: %d %s", w.Code, w.Body.String())
	}
	return dev.Token
}

func TestVisionCaptureFlow(t *testing.T) {
	_, h := newVisionServer(t)
	token := setupCamera(t, h)
	now := time.Now()

	// Uploads need the camera box's token: no token, a wrong token, or an
	// anonymous visitor all get nothing in.
	if w := upload(h, "", visitor, now, [2]int{16, 16}, 20, tinyJPEG); w.Code != http.StatusUnauthorized {
		t.Fatalf("upload without a token: want 401, got %d", w.Code)
	}
	if w := upload(h, "pv_wrong", visitor, now, [2]int{16, 16}, 20, tinyJPEG); w.Code != http.StatusUnauthorized {
		t.Fatalf("upload with a wrong token: want 401, got %d", w.Code)
	}
	if w := upload(h, token, visitor, now, [2]int{16, 16}, 20, []byte("not a jpeg")); w.Code != http.StatusBadRequest {
		t.Fatalf("upload of a non-JPEG: want 400, got %d", w.Code)
	}
	w := upload(h, token, visitor, now, [2]int{14, 16}, 22.5, tinyJPEG)
	if w.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	var made struct{ ID int64 }
	_ = json.Unmarshal(w.Body.Bytes(), &made)

	// The signed-in status shows the picture and one row per batch, with the
	// species and recorded count beside what the camera saw.
	w = doJSON(h, "GET", "/vision", rack, "")
	var st struct {
		Cameras []struct {
			CameraKey string `json:"camera_key"`
			Latest    *struct {
				ID       int64 `json:"id"`
				HasImage bool  `json:"has_image"`
			} `json:"latest"`
			Batches []batchSeen `json:"batches"`
		} `json:"cameras"`
		BoxLastSeen string `json:"box_last_seen"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || len(st.Cameras) != 1 {
		t.Fatalf("status: %v %s", err, w.Body.String())
	}
	c := st.Cameras[0]
	if c.Latest == nil || c.Latest.ID != made.ID || !c.Latest.HasImage || st.BoxLastSeen == "" {
		t.Fatalf("status does not show the capture: %s", w.Body.String())
	}
	if len(c.Batches) != 2 || c.Batches[0].BatchCode != "M-07" || c.Batches[0].WithPlant != 14 || c.Batches[0].Pots != 16 ||
		c.Batches[1].WithPlant != 16 || c.Batches[0].Species == "" || c.Batches[0].CountCurrent == nil || c.Batches[0].GreenPct != 22.5 {
		t.Fatalf("per-batch rows wrong: %+v", c.Batches)
	}
	// A camera count never rewrites the batch record.
	if b, _ := newBatchLookup(t, h); b != 16 {
		t.Fatalf("batch count_current changed to %d; the camera must not write it", b)
	}
	w = doJSON(h, "GET", fmt.Sprintf("/vision/captures/%d/image", made.ID), visitor, "")
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), tinyJPEG) || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("picture: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
}

// newBatchLookup reads M-07's recorded count through the status endpoint.
func newBatchLookup(t *testing.T, h http.Handler) (int, error) {
	t.Helper()
	w := doJSON(h, "GET", "/vision", rack, "")
	var st struct {
		Cameras []struct {
			Batches []batchSeen `json:"batches"`
		} `json:"cameras"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		return 0, err
	}
	return *st.Cameras[0].Batches[0].CountCurrent, nil
}

func TestVisionVisitorsCannotManage(t *testing.T) {
	_, h := newVisionServer(t)
	for _, c := range []struct{ method, path, body string }{
		{"PUT", "/vision/cameras/shelf-9", `{"name":"x"}`},
		{"POST", "/vision/devices", `{"name":"x"}`},
		{"POST", "/vision/capture-now", `{}`},
		{"POST", "/vision/alerts/1/ack", `{}`},
		{"PUT", "/settings", `{"vision":{"enabled":false}}`},
	} {
		if w := doJSON(h, c.method, c.path, visitor, c.body); w.Code != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: want 401, got %d", c.method, c.path, w.Code)
		}
	}
	// The list of camera boxes is not public either, although it is a GET.
	if w := doJSON(h, "GET", "/vision/devices", visitor, ""); w.Code != http.StatusForbidden {
		t.Errorf("anonymous GET /vision/devices: want 403, got %d", w.Code)
	}
}

func TestVisionRoles(t *testing.T) {
	for _, c := range []struct{ method, path, want string }{
		{"POST", "/api/v1/vision/captures", ""},
		{"POST", "/api/v1/vision/capture-now", auth.RoleOperator},
		{"POST", "/api/v1/vision/alerts/4/ack", auth.RoleOperator},
		{"PUT", "/api/v1/vision/cameras/shelf-1", auth.RoleAdmin},
		{"DELETE", "/api/v1/vision/cameras/shelf-1", auth.RoleAdmin},
		{"POST", "/api/v1/vision/devices", auth.RoleAdmin},
		{"DELETE", "/api/v1/vision/devices/2", auth.RoleAdmin},
	} {
		if got := mutationRole(c.method, c.path); got != c.want {
			t.Errorf("%s %s needs %q, want %q", c.method, c.path, got, c.want)
		}
	}
}

func TestVisionLayoutIsChecked(t *testing.T) {
	_, h := newVisionServer(t)
	tray := func(rest string) string {
		return `{"name":"cam","layout":{"trays":[{"rows":4,"cols":8,` + rest + `}]}}`
	}
	for name, body := range map[string]string{
		"no corners":      tray(`"blocks":[]`),
		"tags and a quad": tray(`"tags":[1,2,3,4],"quad":[[0,0],[1,0],[1,1],[0,1]],"blocks":[]`),
		"repeated tag":    tray(`"tags":[1,1,3,4],"blocks":[]`),
		"corner off page": tray(`"quad":[[0,0],[1.4,0],[1,1],[0,1]],"blocks":[]`),
		"unknown batch":   tray(`"tags":[1,2,3,4],"blocks":[{"batch_code":"ZZ-1","from":1,"to":4}]`),
		"past the tray":   tray(`"tags":[1,2,3,4],"blocks":[{"batch_code":"M-07","from":30,"to":40}]`),
		"overlap":         tray(`"tags":[1,2,3,4],"blocks":[{"batch_code":"M-07","from":1,"to":10},{"batch_code":"M-08","from":10,"to":20}]`),
	} {
		if w := doJSON(h, "PUT", "/vision/cameras/shelf-1", rack, body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: want 400, got %d %s", name, w.Code, w.Body.String())
		}
	}
	if w := doJSON(h, "PUT", "/vision/cameras/Shelf_1", rack, `{"name":"x"}`); w.Code != http.StatusBadRequest {
		t.Errorf("an upper-case camera key: want 400, got %d", w.Code)
	}
}

func TestPlantsLostNeedsTwoPicturesToAgree(t *testing.T) {
	obs := func(counts ...int) []storage.VisionObservation { // newest first
		out := []storage.VisionObservation{}
		for _, n := range counts {
			out = append(out, storage.VisionObservation{WithPlant: n, Pots: 16})
		}
		return out
	}
	for _, c := range []struct {
		name string
		in   []storage.VisionObservation
		want int
	}{
		{"too little history", obs(10, 16), 0},
		{"one bad picture", obs(10, 16, 16, 16), 0},
		{"two agree", obs(13, 12, 16, 16, 16), 3},
		{"growing", obs(16, 15, 12), 0},
		{"old history is ignored", obs(12, 12, 12, 12, 12, 16), 0},
	} {
		if got := plantsLost(c.in); got != c.want {
			t.Errorf("%s: plantsLost = %d, want %d", c.name, got, c.want)
		}
	}
	if d := greenDrop(40, 20); d != 50 {
		t.Errorf("greenDrop(40,20) = %v, want 50", d)
	}
	if d := greenDrop(1.5, 0); d != 0 {
		t.Errorf("greenDrop from under 2%% should not be judged, got %v", d)
	}
	if d := greenDrop(20, 30); d != 0 {
		t.Errorf("a rise is not a drop, got %v", d)
	}
}

func openKinds(t *testing.T, h http.Handler, from string) map[string]storage.VisionAlert {
	t.Helper()
	w := doJSON(h, "GET", "/vision", from, "")
	var st struct {
		Alerts []storage.VisionAlert `json:"alerts"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("status: %v", err)
	}
	out := map[string]storage.VisionAlert{}
	for _, a := range st.Alerts {
		out[a.Kind+":"+a.BatchCode] = a
	}
	return out
}

func TestVisionAlertsOpenAndClear(t *testing.T) {
	_, h := newVisionServer(t)
	token := setupCamera(t, h)
	base := time.Now().Add(-26 * time.Hour)
	shot := func(minutes int, m07 int, green float64) {
		t.Helper()
		if w := upload(h, token, visitor, base.Add(time.Duration(minutes)*time.Minute), [2]int{m07, 16}, green, nil); w.Code != 201 {
			t.Fatalf("upload: %d %s", w.Code, w.Body.String())
		}
	}
	shot(0, 16, 40)
	shot(15, 16, 40)
	shot(30, 16, 40)
	shot(45, 12, 40) // one low picture: no alert yet
	if a := openKinds(t, h, rack); len(a) != 0 {
		t.Fatalf("one low picture raised %v", a)
	}
	shot(60, 12, 40) // a second agrees: M-07 is down four, over the default of two
	a := openKinds(t, h, rack)
	if _, ok := a["plants_lost:M-07"]; !ok || len(a) != 1 {
		t.Fatalf("want one plants_lost alert for M-07, got %v", a)
	}
	// A day later the green cover has halved on both batches.
	shot(25*60, 12, 18)
	a = openKinds(t, h, rack)
	if _, ok := a["green_drop:M-08"]; !ok {
		t.Fatalf("want a green_drop alert for M-08, got %v", a)
	}
	// Acknowledging records who saw it; a visitor sees no camera alerts.
	id := a["plants_lost:M-07"].ID
	if w := doJSON(h, "POST", fmt.Sprintf("/vision/alerts/%d/ack", id), rack, `{}`); w.Code != 200 {
		t.Fatalf("ack: %d %s", w.Code, w.Body.String())
	}
	if got := openKinds(t, h, rack)["plants_lost:M-07"]; got.AckedAt == "" || got.AckedBy != "Rack Console" {
		t.Fatalf("signed-in view should show the acknowledgement, got %+v", got)
	}
	if got := openKinds(t, h, visitor); len(got) != 0 {
		t.Fatalf("a visitor must not see camera alerts at all, got %+v", got)
	}
	// The count and the green come back: both alerts close by themselves.
	shot(25*60+15, 16, 40)
	shot(25*60+30, 16, 40)
	if a := openKinds(t, h, rack); len(a) != 0 {
		t.Fatalf("alerts should have cleared, got %v", a)
	}
}

func TestVisionSilentCamera(t *testing.T) {
	s, h := newVisionServer(t)
	token := setupCamera(t, h)
	// The lights are not wired in this test, so judge silence regardless of them.
	if w := doJSON(h, "PUT", "/settings", rack, `{"vision":{"only_when_lit":false,"interval_minutes":30,"silent_minutes":60}}`); w.Code != 200 {
		t.Fatalf("settings: %d %s", w.Code, w.Body.String())
	}
	if got := s.visionSettings(); got.IntervalMinutes != 30 || got.SilentMinutes != 60 || got.KeepDays != 14 || got.OnlyWhenLit {
		t.Fatalf("a partial settings update must keep the other fields, got %+v", got)
	}
	if w := doJSON(h, "PUT", "/settings", rack, `{"vision":{"interval_minutes":1}}`); w.Code != http.StatusBadRequest {
		t.Fatalf("a 1-minute interval should be refused, got %d", w.Code)
	}
	s.visionWatchTick(context.Background(), time.Now().Add(30*time.Minute))
	if a := openKinds(t, h, rack); len(a) != 0 {
		t.Fatalf("30 minutes of silence raised %v", a)
	}
	later := time.Now().Add(2 * time.Hour)
	s.visionWatchTick(context.Background(), later)
	if _, ok := openKinds(t, h, rack)["camera_silent:"]; !ok {
		t.Fatalf("two hours of silence should raise camera_silent")
	}
	if w := upload(h, token, visitor, time.Now(), [2]int{16, 16}, 20, nil); w.Code != 201 {
		t.Fatalf("upload: %d", w.Code)
	}
	if a := openKinds(t, h, rack); len(a) != 0 {
		t.Fatalf("a new picture should clear camera_silent, got %v", a)
	}
}

func TestVisionCaptureNowIsAnsweredByTheNextPicture(t *testing.T) {
	_, h := newVisionServer(t)
	token := setupCamera(t, h)
	requested := func() string {
		var cfg struct {
			Req string `json:"capture_requested_at"`
		}
		_ = json.Unmarshal(doJSON(h, "GET", "/vision/config", visitor, "").Body.Bytes(), &cfg)
		return cfg.Req
	}
	if requested() != "" {
		t.Fatal("no request should be pending at start")
	}
	if w := doJSON(h, "POST", "/vision/capture-now", rack, `{}`); w.Code != http.StatusAccepted {
		t.Fatalf("capture-now: %d", w.Code)
	}
	if requested() == "" {
		t.Fatal("the camera box should be told a picture was asked for")
	}
	if w := upload(h, token, visitor, time.Now(), [2]int{16, 16}, 20, nil); w.Code != 201 {
		t.Fatalf("upload: %d", w.Code)
	}
	if requested() != "" {
		t.Fatal("the request should be cleared once a picture arrives")
	}
}
