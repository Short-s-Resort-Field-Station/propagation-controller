package api

import (
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
)

// Live shelf views (2026-11-28). The camera box pushes a small JPEG of each
// shelf every few seconds; the controller keeps only the newest one per
// camera, in memory, and hands it to anyone who asks: the box crops each feed
// to its tray before sending (Austin, 2026-11-28: "Cropping each feed to its
// tray is the logical step. anyone should be able to live view"). Nothing here touches
// the disk or the database: the record is the timed stills in vision.go.
//
// Austin's constraint: keep a record without overloading the Piconium. So
// frames flow fast only while someone is watching. Each upload's reply says
// whether anyone has asked for that camera in the last liveWatchWindow; the
// box sends every couple of seconds while that is true and rarely otherwise.

const (
	maxLiveFrame    = 1 << 20 // a live frame is a small JPEG; 1 MB is generous
	liveMinGap      = 500 * time.Millisecond
	liveStaleAfter  = 30 * time.Second // older than this is not "live"
	liveWatchWindow = 20 * time.Second
)

type liveFrame struct {
	jpeg      []byte
	at        time.Time
	watchedAt time.Time
	plants    []visionPlant // boxes the camera box found in this frame
}

type liveStore struct {
	mu     sync.Mutex
	frames map[string]*liveFrame
}

func (l *liveStore) put(key string, jpeg []byte, plants []visionPlant, now time.Time) (watching bool, accepted bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.frames == nil {
		l.frames = map[string]*liveFrame{}
	}
	f := l.frames[key]
	if f == nil {
		f = &liveFrame{}
		l.frames[key] = f
	}
	watching = now.Sub(f.watchedAt) < liveWatchWindow
	if now.Sub(f.at) < liveMinGap {
		return watching, false // a box sending too fast is ignored, not refused
	}
	f.jpeg, f.at, f.plants = jpeg, now, plants
	return watching, true
}

// get returns the newest frame and marks the camera as watched.
func (l *liveStore) get(key string, now time.Time) ([]byte, time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.frames == nil {
		l.frames = map[string]*liveFrame{}
	}
	f := l.frames[key]
	if f == nil {
		f = &liveFrame{}
		l.frames[key] = f
	}
	f.watchedAt = now
	return f.jpeg, f.at
}

// plants returns the boxes found in the newest frame and when it arrived.
// Reading them counts as watching, like reading the frame.
func (l *liveStore) plants(key string) ([]visionPlant, time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.frames[key]
	if f == nil {
		return nil, time.Time{}
	}
	f.watchedAt = time.Now()
	if f.plants == nil {
		return []visionPlant{}, f.at
	}
	return f.plants, f.at
}

// lastAt reports when the newest frame for key arrived (zero if never).
func (l *liveStore) lastAt(key string) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	if f := l.frames[key]; f != nil {
		return f.at
	}
	return time.Time{}
}

// handleVisionLivePut takes one live frame from a camera box: raw JPEG body,
// the box's token, a camera that exists and is switched on.
func (s *Server) handleVisionLivePut(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	tok := bearerToken(r)
	if tok == "" {
		writeError(w, http.StatusUnauthorized, "a camera box token is required")
		return
	}
	if d, err := s.vision.DeviceByHash(hashToken(tok), now); err != nil || d == nil {
		writeError(w, http.StatusUnauthorized, "a camera box token is required")
		return
	}
	key := chi.URLParam(r, "key")
	cam, err := s.vision.Camera(key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if cam == nil || !cam.Enabled {
		writeError(w, http.StatusNotFound, fmt.Sprintf("no camera %q switched on; add it on the Cameras tab first", key))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLiveFrame))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "a live frame must be a JPEG of at most 1 MB")
		return
	}
	if len(body) < 4 || body[0] != 0xFF || body[1] != 0xD8 {
		writeError(w, http.StatusBadRequest, "a live frame must be a JPEG")
		return
	}
	watching, _ := s.visionLive.put(key, body, parseLivePlants(r), now)
	writeJSON(w, http.StatusOK, map[string]any{"watching": watching})
}

// handleVisionLiveGet serves the newest live frame to anyone, like every
// other read on the unit.
func (s *Server) handleVisionLiveGet(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	jpeg, at := s.visionLive.get(key, time.Now())
	if jpeg == nil || time.Since(at) > liveStaleAfter {
		writeError(w, http.StatusNotFound, "this camera is not sending a live view right now")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-At", at.UTC().Format(time.RFC3339))
	_, _ = w.Write(jpeg)
}
