package api

import (
	"bytes"
	"encoding/json"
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
