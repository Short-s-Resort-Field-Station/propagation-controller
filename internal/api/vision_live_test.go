package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func putLive(h http.Handler, token, key string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, "/api/v1/vision/live/"+key, bytes.NewReader(body))
	req.RemoteAddr = visitor
	req.Header.Set("Content-Type", "image/jpeg")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// TestVisionLiveFrames: a camera box pushes live frames with its token; only
// signed-in viewers (here the rack console) can see them; the box is told
// when someone is watching so it can send faster. Anyone may watch.
func TestVisionLiveFrames(t *testing.T) {
	_, h := newVisionServer(t)
	token := setupCamera(t, h)

	if w := putLive(h, "", "shelf-1", tinyJPEG); w.Code != http.StatusUnauthorized {
		t.Fatalf("live frame without a token: want 401, got %d", w.Code)
	}
	if w := putLive(h, "pv_wrong", "shelf-1", tinyJPEG); w.Code != http.StatusUnauthorized {
		t.Fatalf("live frame with a wrong token: want 401, got %d", w.Code)
	}
	if w := putLive(h, token, "no-such-camera", tinyJPEG); w.Code != http.StatusNotFound {
		t.Fatalf("live frame for an unknown camera: want 404, got %d", w.Code)
	}
	if w := putLive(h, token, "shelf-1", []byte("not a jpeg")); w.Code != http.StatusBadRequest {
		t.Fatalf("live frame that is not a JPEG: want 400, got %d", w.Code)
	}
	big := append(append([]byte{}, tinyJPEG[:4]...), make([]byte, maxLiveFrame+10)...)
	if w := putLive(h, token, "shelf-1", big); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized live frame: want 413, got %d", w.Code)
	}

	w := putLive(h, token, "shelf-1", tinyJPEG)
	var reply struct{ Watching bool }
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	if w.Code != 200 || reply.Watching {
		t.Fatalf("first live frame: %d %s (nobody is watching yet)", w.Code, w.Body.String())
	}

	// A signed-out visitor sees the live view.
	w = doJSON(h, "GET", "/vision/live/shelf-1", visitor, "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(w.Body.Bytes(), tinyJPEG) {
		t.Fatalf("visitor live view: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("live view Cache-Control = %q", cc)
	}

	// Having been watched, the next upload hears so.
	time.Sleep(liveMinGap + 50*time.Millisecond)
	w = putLive(h, token, "shelf-1", tinyJPEG)
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	if !reply.Watching {
		t.Error("box was not told someone is watching")
	}

	// Status reports when the last live frame came in.
	w = doJSON(h, "GET", "/vision", visitor, "")
	var st struct {
		Cameras []struct {
			LiveAt string `json:"live_at"`
		}
	}
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if len(st.Cameras) != 1 || st.Cameras[0].LiveAt == "" {
		t.Errorf("status live_at missing: %s", w.Body.String())
	}
}

// TestVisionInsightsNeedSignIn: pictures stay public; what the cameras
// measure (counts, green cover, alerts, history) is for signed-in people.
func TestVisionInsightsNeedSignIn(t *testing.T) {
	_, h := newVisionServer(t)
	token := setupCamera(t, h)
	w := upload(h, token, visitor, time.Now(), [2]int{14, 16}, 22.5, tinyJPEG)
	var made struct{ ID int64 }
	_ = json.Unmarshal(w.Body.Bytes(), &made)

	var st struct {
		Insights bool `json:"insights"`
		Cameras  []struct {
			Latest *struct {
				GreenPct *float64 `json:"green_pct"`
				HasImage bool     `json:"has_image"`
			} `json:"latest"`
			Batches []batchSeen `json:"batches"`
		} `json:"cameras"`
	}
	_ = json.Unmarshal(doJSON(h, "GET", "/vision", visitor, "").Body.Bytes(), &st)
	if st.Insights || len(st.Cameras) != 1 || st.Cameras[0].Latest == nil || !st.Cameras[0].Latest.HasImage ||
		st.Cameras[0].Latest.GreenPct != nil || len(st.Cameras[0].Batches) != 0 {
		t.Fatalf("visitor status leaks insights or hides the picture: %+v", st)
	}
	if w := doJSON(h, "GET", "/vision/captures/"+itoa(made.ID)+"/image", visitor, ""); w.Code != 200 {
		t.Fatalf("visitor picture: want 200, got %d", w.Code)
	}
	if w := doJSON(h, "GET", "/vision/alerts", visitor, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor alerts: want 401, got %d", w.Code)
	}
	_ = json.Unmarshal(doJSON(h, "GET", "/vision", rack, "").Body.Bytes(), &st)
	if !st.Insights || len(st.Cameras[0].Batches) != 2 {
		t.Fatalf("signed-in status is missing insights: %+v", st)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// TestVisionPlantCorrections: the camera's boxes come in with a still; a
// signed-in Grower corrects them; visitors see neither; undoing goes back to
// the camera's boxes; bad boxes are refused.
func TestVisionPlantCorrections(t *testing.T) {
	_, h := newVisionServer(t)
	token := setupCamera(t, h)

	// A still with two found plants, posted the way shelfwatch does.
	meta := `{"camera_key":"shelf-1","captured_at":"` + time.Now().UTC().Format(time.RFC3339) + `","width":100,"height":100,
		"plants":[{"x":0.1,"y":0.1,"w":0.2,"h":0.2,"kind":"green","score":0.8},{"x":0.5,"y":0.5,"w":0.1,"h":0.1,"kind":"pink","score":0.4}]}`
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("meta", meta)
	fw, _ := mw.CreateFormFile("image", "shot.jpg")
	_, _ = fw.Write(tinyJPEG)
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/vision/captures", &buf)
	req.RemoteAddr = visitor
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var made struct{ ID int64 }
	_ = json.Unmarshal(w.Body.Bytes(), &made)
	if w.Code != 201 {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	path := "/vision/captures/" + itoa(made.ID)

	type pv struct {
		Plants struct {
			Found     []visionPlant `json:"found"`
			Corrected *struct {
				Plants    []visionPlant `json:"plants"`
				LabeledBy string        `json:"labeled_by"`
			} `json:"corrected"`
		} `json:"plants"`
	}
	var got pv
	_ = json.Unmarshal(doJSON(h, "GET", path, rack, "").Body.Bytes(), &got)
	if len(got.Plants.Found) != 2 || got.Plants.Corrected != nil {
		t.Fatalf("signed-in read: %+v", got)
	}
	got = pv{}
	_ = json.Unmarshal(doJSON(h, "GET", path, visitor, "").Body.Bytes(), &got)
	if len(got.Plants.Found) != 0 {
		t.Fatalf("a visitor must not see the plant boxes: %+v", got)
	}

	// Visitors cannot correct; bad boxes are refused; a good correction wins.
	if w := doJSON(h, "PUT", path+"/plants", visitor, `{"plants":[]}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor correction: want 401, got %d", w.Code)
	}
	if w := doJSON(h, "PUT", path+"/plants", rack, `{"plants":[{"x":0.9,"y":0.1,"w":0.3,"h":0.1}]}`); w.Code != http.StatusBadRequest {
		t.Fatalf("box outside the picture: want 400, got %d", w.Code)
	}
	if w := doJSON(h, "PUT", path+"/plants", rack, `{"plants":[{"x":0.1,"y":0.1,"w":0.2,"h":0.2,"kind":"green","score":0.8},
		{"x":0.7,"y":0.7,"w":0.1,"h":0.1},{"x":0.3,"y":0.6,"w":0.1,"h":0.1}]}`); w.Code != 200 {
		t.Fatalf("correction: %d %s", w.Code, w.Body.String())
	}
	got = pv{}
	_ = json.Unmarshal(doJSON(h, "GET", path, rack, "").Body.Bytes(), &got)
	c := got.Plants.Corrected
	if c == nil || len(c.Plants) != 3 || c.LabeledBy != "Rack Console" || c.Plants[0].Score != nil || len(got.Plants.Found) != 2 {
		t.Fatalf("correction not kept as sent: %+v", got.Plants)
	}
	var st struct {
		Cameras []struct {
			Plants    *int `json:"plants"`
			Corrected int  `json:"corrected_stills"`
		} `json:"cameras"`
	}
	_ = json.Unmarshal(doJSON(h, "GET", "/vision", rack, "").Body.Bytes(), &st)
	if st.Cameras[0].Plants == nil || *st.Cameras[0].Plants != 3 || st.Cameras[0].Corrected != 1 {
		t.Fatalf("status should count the corrected plants: %+v", st)
	}
	if w := doJSON(h, "DELETE", path+"/plants", rack, ""); w.Code != 200 {
		t.Fatalf("undo correction: %d", w.Code)
	}
	got = pv{}
	_ = json.Unmarshal(doJSON(h, "GET", path, rack, "").Body.Bytes(), &got)
	if got.Plants.Corrected != nil {
		t.Fatalf("correction still there after undo")
	}
}

// TestVisionLivePlants: boxes ride on a live frame and only signed-in people
// read them; a malformed header is ignored, not refused.
func TestVisionLivePlants(t *testing.T) {
	_, h := newVisionServer(t)
	token := setupCamera(t, h)
	send := func(hdr string) int {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/vision/live/shelf-1", bytes.NewReader(tinyJPEG))
		req.RemoteAddr = visitor
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Plants", hdr)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	if c := send(`[{"x":0.1,"y":0.1,"w":0.2,"h":0.2,"kind":"green"}]`); c != 200 {
		t.Fatalf("live frame with boxes: %d", c)
	}
	if w := doJSON(h, "GET", "/vision/live/shelf-1/plants", visitor, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor live boxes: want 401, got %d", w.Code)
	}
	var r struct{ Plants []visionPlant }
	_ = json.Unmarshal(doJSON(h, "GET", "/vision/live/shelf-1/plants", rack, "").Body.Bytes(), &r)
	if len(r.Plants) != 1 {
		t.Fatalf("live boxes: %+v", r)
	}
	time.Sleep(liveMinGap + 50*time.Millisecond)
	if c := send(`not json`); c != 200 {
		t.Fatalf("a bad X-Plants header must not refuse the frame, got %d", c)
	}
}
