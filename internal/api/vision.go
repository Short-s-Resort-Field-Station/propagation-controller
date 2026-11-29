package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"propagation-controller/internal/auth"
	"propagation-controller/internal/storage"
)

// Shelf cameras (2026-11-21). A camera box on the network (a Jetson Nano)
// photographs the shelves, measures every pot, and posts the picture and the
// measurements here. This file is everything the controller does with them:
// keep the pictures, turn pots into per-batch numbers using the tray layouts
// kept here, raise and clear alerts, and tell the camera box what to do.
//
// The camera box is advisory. Nothing in this file touches a relay, and a
// camera count never overwrites a batch's recorded count: the dashboard shows
// both and a Grower logs the count if they agree with it.

// ---- settings (settings key "vision") ---------------------------------------

type visionSettings struct {
	Enabled         bool `json:"enabled"`
	IntervalMinutes int  `json:"interval_minutes"`
	OnlyWhenLit     bool `json:"only_when_lit"`
	KeepDays        int  `json:"keep_days"`
	// Alert thresholds; 0 switches that alert off.
	PlantsLostAlert int `json:"plants_lost_alert"`
	GreenDropPct    int `json:"green_drop_pct"`
	SilentMinutes   int `json:"silent_minutes"`
	// AIAssess has the vision model read each timed still (needs a key).
	AIAssess bool `json:"ai_assess"`
}

func defaultVisionSettings() visionSettings {
	// Four stills a day: one every 150 minutes while the lights are on
	// (07:30-17:05 gives about 07:30, 10:00, 12:30, 15:00). Austin,
	// 2026-11-28: "We could probably get by with 4/day." Every one kept for 14
	// days, then one a day per camera. Measuring happens on the camera box.
	// Silence is judged over six hours: two missed stills.
	return visionSettings{Enabled: true, IntervalMinutes: 150, OnlyWhenLit: true, KeepDays: 14,
		PlantsLostAlert: 2, GreenDropPct: 30, SilentMinutes: 360, AIAssess: true}
}

func (v visionSettings) validate() error {
	switch {
	case v.IntervalMinutes < 5 || v.IntervalMinutes > 240:
		return fmt.Errorf("interval_minutes must be between 5 and 240")
	case v.KeepDays < 1 || v.KeepDays > 365:
		return fmt.Errorf("keep_days must be between 1 and 365")
	case v.PlantsLostAlert < 0 || v.PlantsLostAlert > 500:
		return fmt.Errorf("plants_lost_alert must be between 0 and 500")
	case v.GreenDropPct < 0 || v.GreenDropPct > 100:
		return fmt.Errorf("green_drop_pct must be between 0 and 100")
	case v.SilentMinutes != 0 && v.SilentMinutes < 2*v.IntervalMinutes:
		return fmt.Errorf("silent_minutes must be 0 (off) or at least twice the interval")
	case v.SilentMinutes > 1440:
		return fmt.Errorf("silent_minutes must be at most 1440")
	}
	return nil
}

func (s *Server) visionSettings() visionSettings {
	v := defaultVisionSettings()
	if s.settingsRepo == nil {
		return v
	}
	if raw, ok, _ := s.settingsRepo.Get("vision"); ok {
		_ = json.Unmarshal([]byte(raw), &v)
	}
	return v
}

// ---- tray layout -------------------------------------------------------------

// A tray is a grid of pots. The camera finds it either by four AprilTags at
// its corners or by four fixed points in the picture. Pots are numbered from
// 1, left to right then top to bottom, and blocks of pots belong to batches.
type visionLayout struct {
	Trays []visionTray `json:"trays"`
}

type visionTray struct {
	Name string `json:"name"`
	// Tags: AprilTag (36h11) ids at the top-left, top-right, bottom-right and
	// bottom-left corners. Quad: the same four corners as fractions of the
	// picture, [x, y] each. One of the two is required.
	Tags   []int         `json:"tags,omitempty"`
	Quad   [][2]float64  `json:"quad,omitempty"`
	Rows   int           `json:"rows"`
	Cols   int           `json:"cols"`
	Blocks []visionBlock `json:"blocks"`
}

type visionBlock struct {
	BatchCode string `json:"batch_code"`
	From      int    `json:"from"`
	To        int    `json:"to"`
}

func (s *Server) validateLayout(l visionLayout) error {
	if len(l.Trays) > 8 {
		return fmt.Errorf("a camera can watch at most 8 trays")
	}
	for i, t := range l.Trays {
		where := fmt.Sprintf("tray %d", i+1)
		if strings.TrimSpace(t.Name) != "" {
			where = fmt.Sprintf("tray %q", t.Name)
		}
		if t.Rows < 1 || t.Rows > 30 || t.Cols < 1 || t.Cols > 30 {
			return fmt.Errorf("%s: rows and columns must each be between 1 and 30", where)
		}
		switch {
		case len(t.Tags) == 4 && len(t.Quad) == 0:
			seen := map[int]bool{}
			for _, id := range t.Tags {
				if id < 0 || id > 586 || seen[id] {
					return fmt.Errorf("%s: the four tag ids must be different numbers from 0 to 586", where)
				}
				seen[id] = true
			}
		case len(t.Quad) == 4 && len(t.Tags) == 0:
			for _, p := range t.Quad {
				if p[0] < 0 || p[0] > 1 || p[1] < 0 || p[1] > 1 {
					return fmt.Errorf("%s: corner points are fractions of the picture, from 0 to 1", where)
				}
			}
		default:
			return fmt.Errorf("%s: give either four corner tag ids or four corner points", where)
		}
		pots := t.Rows * t.Cols
		taken := make([]bool, pots+1)
		for _, b := range t.Blocks {
			code := strings.TrimSpace(b.BatchCode)
			if code == "" {
				return fmt.Errorf("%s: a block needs a batch code", where)
			}
			if b.From < 1 || b.To > pots || b.From > b.To {
				return fmt.Errorf("%s: block %s runs from pot %d to %d, but the tray has pots 1 to %d", where, code, b.From, b.To, pots)
			}
			if s.batches != nil {
				if got, err := s.batches.GetByCode(code); err != nil {
					return err
				} else if got == nil {
					return fmt.Errorf("%s: there is no batch %q", where, code)
				}
			}
			for n := b.From; n <= b.To; n++ {
				if taken[n] {
					return fmt.Errorf("%s: pot %d is in two blocks", where, n)
				}
				taken[n] = true
			}
		}
	}
	return nil
}

func parseLayout(raw string) visionLayout {
	var l visionLayout
	_ = json.Unmarshal([]byte(raw), &l)
	if l.Trays == nil {
		l.Trays = []visionTray{}
	}
	return l
}

// ---- what the camera box posts ----------------------------------------------

type visionCell struct {
	N        int     `json:"n"`         // pot number, from 1
	GreenPct float64 `json:"green_pct"` // share of the pot's area that is green
	Plant    bool    `json:"plant"`     // the box judges a plant is showing
}

type visionTrayResult struct {
	Found bool         `json:"found"`
	Cells []visionCell `json:"cells"`
}

type visionMeta struct {
	CameraKey  string             `json:"camera_key"`
	CapturedAt string             `json:"captured_at"`
	Width      int                `json:"width"`
	Height     int                `json:"height"`
	GreenPct   *float64           `json:"green_pct"`
	Trays      []visionTrayResult `json:"trays"` // same order as the layout
	Software   string             `json:"software,omitempty"`
	Plants     []visionPlant      `json:"plants,omitempty"` // one box per plant found
}

// batchRows turns per-pot results into one row per batch, using the layout
// kept on the controller. A tray the camera could not find adds nothing.
func batchRows(l visionLayout, results []visionTrayResult) []storage.VisionObservation {
	type acc struct {
		pots, with int
		green      float64
	}
	sums := map[string]*acc{}
	var order []string
	for ti, t := range l.Trays {
		if ti >= len(results) || !results[ti].Found {
			continue
		}
		cells := map[int]visionCell{}
		for _, c := range results[ti].Cells {
			cells[c.N] = c
		}
		for _, b := range t.Blocks {
			a := sums[b.BatchCode]
			if a == nil {
				a = &acc{}
				sums[b.BatchCode] = a
				order = append(order, b.BatchCode)
			}
			for n := b.From; n <= b.To; n++ {
				c, ok := cells[n]
				if !ok {
					continue
				}
				a.pots++
				a.green += c.GreenPct
				if c.Plant {
					a.with++
				}
			}
		}
	}
	out := []storage.VisionObservation{}
	for _, code := range order {
		a := sums[code]
		if a.pots == 0 {
			continue
		}
		out = append(out, storage.VisionObservation{BatchCode: code, Pots: a.pots, WithPlant: a.with,
			GreenPct: math.Round(a.green/float64(a.pots)*10) / 10})
	}
	return out
}

// ---- camera-box tokens ------------------------------------------------------

func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func (s *Server) handleVisionDevices(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	list, err := s.vision.Devices()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": list})
}

// handleVisionCreateDevice makes a token for a camera box. The token is shown
// once, in this reply, and only its hash is stored.
func (s *Server) handleVisionCreateDevice(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > 60 {
		writeError(w, http.StatusBadRequest, "give the camera box a name of up to 60 characters")
		return
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	token := "pv_" + hex.EncodeToString(raw)
	id, err := s.vision.InsertDevice(name, hashToken(token), time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.eventLog.Info("vision_device_added", fmt.Sprintf("camera box %q added", name), "api", nil)
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "name": name, "token": token})
}

func (s *Server) handleVisionDeleteDevice(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "device id must be a number")
		return
	}
	if err := s.vision.DeleteDevice(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.eventLog.Info("vision_device_removed", "camera box removed", "api", nil)
	w.WriteHeader(http.StatusNoContent)
}

// ---- cameras ----------------------------------------------------------------

var cameraKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

type cameraView struct {
	storage.VisionCamera
	Layout visionLayout `json:"layout"`
}

func viewCamera(c storage.VisionCamera) cameraView {
	return cameraView{VisionCamera: c, Layout: parseLayout(c.LayoutJSON)}
}

func (s *Server) handleVisionPutCamera(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if !cameraKeyRe.MatchString(key) {
		writeError(w, http.StatusBadRequest, "a camera key is lower-case letters, digits, - and _, up to 32 characters")
		return
	}
	var body struct {
		Name    *string       `json:"name"`
		ZoneKey *string       `json:"zone_key"`
		Enabled *bool         `json:"enabled"`
		Layout  *visionLayout `json:"layout"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	cam, err := s.vision.Camera(key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	created := cam == nil
	if created {
		cam = &storage.VisionCamera{CameraKey: key, Name: key, Enabled: true, LayoutJSON: `{"trays":[]}`}
	}
	if body.Name != nil {
		cam.Name = strings.TrimSpace(*body.Name)
	}
	if body.ZoneKey != nil {
		cam.ZoneKey = strings.TrimSpace(*body.ZoneKey)
	}
	if body.Enabled != nil {
		cam.Enabled = *body.Enabled
	}
	if cam.Name == "" || len(cam.Name) > 60 {
		writeError(w, http.StatusBadRequest, "give the camera a name of up to 60 characters")
		return
	}
	if cam.ZoneKey != "" {
		if z, err := s.zones.GetByKey(cam.ZoneKey); err != nil || z == nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("no shelf %q", cam.ZoneKey))
			return
		}
	}
	if body.Layout != nil {
		if body.Layout.Trays == nil {
			body.Layout.Trays = []visionTray{}
		}
		if err := s.validateLayout(*body.Layout); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		raw, _ := json.Marshal(body.Layout)
		cam.LayoutJSON = string(raw)
	}
	if err := s.vision.UpsertCamera(*cam, time.Now()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	saved, _ := s.vision.Camera(key)
	if saved == nil {
		writeError(w, http.StatusInternalServerError, "camera saved but could not be read back")
		return
	}
	if created {
		s.eventLog.Info("vision_camera_added", fmt.Sprintf("camera %q added", saved.Name), "api", nil)
	}
	writeJSON(w, http.StatusOK, viewCamera(*saved))
}

func (s *Server) handleVisionDeleteCamera(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if err := s.vision.DeleteCamera(key); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_, _ = s.vision.CloseAlert("silent:"+key, time.Now())
	s.eventLog.Info("vision_camera_removed", fmt.Sprintf("camera %q removed", key), "api", nil)
	w.WriteHeader(http.StatusNoContent)
}

// ---- what the camera box reads ----------------------------------------------

// visionRuntime is the little state that is not worth a table: a pending
// "take a picture now" request and how long the lights have been on.
type visionRuntime struct {
	mu          sync.Mutex
	requestedAt time.Time
	litSince    time.Time
}

func (s *Server) lightsOn(ctx context.Context) bool {
	if s.lighting == nil {
		return false
	}
	return s.lighting.Status(ctx).RelayState == "on"
}

// handleVisionConfig is polled by the camera box: whether to work, how often,
// which cameras, and their tray layouts. It holds no secrets, so like every
// other read it is public.
func (s *Server) handleVisionConfig(w http.ResponseWriter, r *http.Request) {
	cams, err := s.vision.Cameras()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]cameraView, 0, len(cams))
	for _, c := range cams {
		views = append(views, viewCamera(c))
	}
	set := s.visionSettings()
	s.visionRT.mu.Lock()
	req := ""
	if !s.visionRT.requestedAt.IsZero() {
		req = storage.VisionTime(s.visionRT.requestedAt)
	}
	s.visionRT.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":              set.Enabled,
		"interval_minutes":     set.IntervalMinutes,
		"only_when_lit":        set.OnlyWhenLit,
		"lights_on":            s.lightsOn(r.Context()),
		"capture_requested_at": req,
		"cameras":              views,
		"server_time":          storage.VisionTime(time.Now()),
	})
}

func (s *Server) handleVisionCaptureNow(w http.ResponseWriter, r *http.Request) {
	s.visionRT.mu.Lock()
	s.visionRT.requestedAt = time.Now()
	s.visionRT.mu.Unlock()
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "requested"})
}

// ---- ingest -----------------------------------------------------------------

const maxVisionUpload = 8 << 20

func (s *Server) handleVisionIngest(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	// A camera box proves itself with its token; a signed-in Grower may also
	// post (that is how a picture is loaded by hand).
	authed := false
	if tok := bearerToken(r); tok != "" {
		if d, err := s.vision.DeviceByHash(hashToken(tok), now); err == nil && d != nil {
			authed = true
		}
	}
	if u := currentUser(r); !authed && u != nil && auth.RoleLevel(u.Role) >= auth.RoleLevel(auth.RoleOperator) {
		authed = true
	}
	if !authed {
		writeError(w, http.StatusUnauthorized, "a camera box token is required")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxVisionUpload)
	if err := r.ParseMultipartForm(maxVisionUpload); err != nil {
		writeError(w, http.StatusBadRequest, "upload must be a multipart form of at most 8 MB: "+err.Error())
		return
	}
	var meta visionMeta
	if err := json.Unmarshal([]byte(r.FormValue("meta")), &meta); err != nil {
		writeError(w, http.StatusBadRequest, "meta must be JSON: "+err.Error())
		return
	}
	cam, err := s.vision.Camera(meta.CameraKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if cam == nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("no camera %q; add it on the Cameras tab first", meta.CameraKey))
		return
	}
	at, err := time.Parse(time.RFC3339, meta.CapturedAt)
	if err != nil || at.After(now.Add(10*time.Minute)) {
		at = now // a camera box with a wrong clock must not date pictures in the future
	}
	if meta.Width < 0 || meta.Height < 0 || meta.Width > 20000 || meta.Height > 20000 {
		writeError(w, http.StatusBadRequest, "width and height are out of range")
		return
	}
	for _, t := range meta.Trays {
		for _, c := range t.Cells {
			if c.N < 1 || c.N > 900 || c.GreenPct < 0 || c.GreenPct > 100 || math.IsNaN(c.GreenPct) {
				writeError(w, http.StatusBadRequest, "a pot measurement is out of range")
				return
			}
		}
	}
	if err := validatePlants(meta.Plants); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if meta.GreenPct != nil && (*meta.GreenPct < 0 || *meta.GreenPct > 100 || math.IsNaN(*meta.GreenPct)) {
		writeError(w, http.StatusBadRequest, "green_pct is out of range")
		return
	}

	// The picture is optional (a box may report numbers only) but must be a JPEG.
	var img []byte
	if f, _, err := r.FormFile("image"); err == nil {
		img, err = io.ReadAll(f)
		f.Close()
		if err != nil {
			writeError(w, http.StatusBadRequest, "could not read the picture: "+err.Error())
			return
		}
		if len(img) < 4 || img[0] != 0xFF || img[1] != 0xD8 {
			writeError(w, http.StatusBadRequest, "the picture must be a JPEG")
			return
		}
	}

	layout := parseLayout(cam.LayoutJSON)
	obs := batchRows(layout, meta.Trays)
	plants := meta.Plants
	if plants == nil {
		plants = []visionPlant{}
	}
	analysis, _ := json.Marshal(map[string]any{"trays": meta.Trays, "software": meta.Software, "plants": plants})
	capture := storage.VisionCapture{CameraKey: cam.CameraKey, CapturedAt: storage.VisionTime(at),
		Width: meta.Width, Height: meta.Height, GreenPct: meta.GreenPct, AnalysisJSON: string(analysis)}
	id, err := s.vision.InsertCapture(capture, obs, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if img != nil {
		rel := filepath.Join(cam.CameraKey, at.UTC().Format("2006-01-02"), strconv.FormatInt(id, 10)+".jpg")
		full := filepath.Join(s.visionDir(), rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err == nil {
			err = os.WriteFile(full, img, 0o644)
		}
		if err != nil {
			s.log.Warn().Err(err).Msg("vision: could not store picture")
		} else if err := s.vision.SetCaptureImage(id, rel); err != nil {
			s.log.Warn().Err(err).Msg("vision: could not record picture")
		}
	}

	// The request for a picture is answered by any capture taken after it.
	s.visionRT.mu.Lock()
	if !s.visionRT.requestedAt.IsZero() && !at.Before(s.visionRT.requestedAt.Add(-time.Minute)) {
		s.visionRT.requestedAt = time.Time{}
	}
	s.visionRT.mu.Unlock()

	s.visionEvaluate(*cam, obs, at)
	s.visionPrune(now)
	if img != nil && s.ai() != nil && s.visionSettings().AIAssess && len(meta.Plants) > 0 {
		go s.runAssessment(id)
	}
	if s.bus != nil {
		s.bus.Publish("vision_capture", map[string]any{"camera_key": cam.CameraKey, "capture_id": id})
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "batches": obs})
}

func (s *Server) visionDir() string { return filepath.Join(s.dataDir, "vision") }

// visionPrune drops pictures past the keep window, except each camera's first
// picture of a day. The numbers stay.
func (s *Server) visionPrune(now time.Time) {
	keep := s.visionSettings().KeepDays
	old, err := s.vision.ExpiredImages(storage.VisionTime(now.AddDate(0, 0, -keep)))
	if err != nil {
		return
	}
	for _, c := range old {
		_ = os.Remove(filepath.Join(s.visionDir(), c.ImageFile))
		_ = s.vision.SetCaptureImage(c.ID, "")
	}
}

// ---- alerts -----------------------------------------------------------------

func (s *Server) raiseVisionAlert(a storage.VisionAlert, now time.Time) {
	opened, err := s.vision.OpenAlert(a, now)
	if err != nil || !opened {
		return
	}
	s.eventLog.Warn("vision_alert", a.Message, "camera", map[string]any{
		"kind": a.Kind, "camera_key": a.CameraKey, "batch_code": a.BatchCode})
}

func (s *Server) clearVisionAlert(key, what string, now time.Time) {
	if closed, err := s.vision.CloseAlert(key, now); err == nil && closed {
		s.eventLog.Info("vision_alert_cleared", what, "camera", nil)
	}
}

// plantsLost reports how many plants a batch is down, given its observations
// newest first. It needs the two newest pictures to agree, against the best of
// the three before them, so one bad picture does not raise an alert.
func plantsLost(newestFirst []storage.VisionObservation) int {
	if len(newestFirst) < 3 {
		return 0
	}
	base := 0
	for i, o := range newestFirst {
		if i >= 2 && i < 5 && o.WithPlant > base {
			base = o.WithPlant
		}
	}
	lost := base - newestFirst[0].WithPlant
	if prev := base - newestFirst[1].WithPlant; prev < lost {
		lost = prev
	}
	if lost < 0 {
		return 0
	}
	return lost
}

// greenDrop is how far a batch's green cover has fallen from `ref`, as a
// percentage of ref. A ref under 2% is too little green to judge.
func greenDrop(ref, cur float64) float64 {
	if ref < 2 || cur >= ref {
		return 0
	}
	return (ref - cur) / ref * 100
}

func (s *Server) visionEvaluate(cam storage.VisionCamera, obs []storage.VisionObservation, at time.Time) {
	set := s.visionSettings()
	s.clearVisionAlert("silent:"+cam.CameraKey, cam.Name+" is reporting again", at)
	for _, o := range obs {
		lostKey := "lost:" + cam.CameraKey + ":" + o.BatchCode
		hist, err := s.vision.BatchHistory(cam.CameraKey, o.BatchCode, 5)
		if err == nil {
			if n := plantsLost(hist); set.PlantsLostAlert > 0 && n >= set.PlantsLostAlert {
				s.raiseVisionAlert(storage.VisionAlert{AlertKey: lostKey, Kind: "plants_lost", CameraKey: cam.CameraKey, BatchCode: o.BatchCode,
					Message: fmt.Sprintf("Batch %s: the camera sees %d fewer plants than before (%d of %d pots now).", o.BatchCode, n, o.WithPlant, o.Pots)}, at)
			} else {
				s.clearVisionAlert(lostKey, "Batch "+o.BatchCode+": plant count recovered", at)
			}
		}
		greenKey := "green:" + cam.CameraKey + ":" + o.BatchCode
		ref, err := s.vision.BatchAsOf(cam.CameraKey, o.BatchCode, storage.VisionTime(at.Add(-24*time.Hour)))
		if err == nil && ref != nil {
			if d := greenDrop(ref.GreenPct, o.GreenPct); set.GreenDropPct > 0 && d >= float64(set.GreenDropPct) {
				s.raiseVisionAlert(storage.VisionAlert{AlertKey: greenKey, Kind: "green_drop", CameraKey: cam.CameraKey, BatchCode: o.BatchCode,
					Message: fmt.Sprintf("Batch %s: green cover fell from %.0f%% to %.0f%% in a day.", o.BatchCode, ref.GreenPct, o.GreenPct)}, at)
			} else {
				s.clearVisionAlert(greenKey, "Batch "+o.BatchCode+": green cover recovered", at)
			}
		}
	}
}

// visionWatchTick raises "camera silent" when an enabled camera has sent
// nothing for the silent window while the lights have been on that long.
func (s *Server) visionWatchTick(ctx context.Context, now time.Time) {
	set := s.visionSettings()
	lit := s.lightsOn(ctx)
	s.visionRT.mu.Lock()
	if !lit {
		s.visionRT.litSince = time.Time{}
	} else if s.visionRT.litSince.IsZero() {
		s.visionRT.litSince = now
	}
	litSince := s.visionRT.litSince
	s.visionRT.mu.Unlock()

	cams, err := s.vision.Cameras()
	if err != nil {
		return
	}
	window := time.Duration(set.SilentMinutes) * time.Minute
	for _, c := range cams {
		key := "silent:" + c.CameraKey
		watching := set.Enabled && c.Enabled && set.SilentMinutes > 0 &&
			(!set.OnlyWhenLit || (!litSince.IsZero() && now.Sub(litSince) >= window))
		if !watching {
			if !set.Enabled || !c.Enabled || set.SilentMinutes == 0 {
				_, _ = s.vision.CloseAlert(key, now)
			}
			continue
		}
		last := c.UpdatedAt
		if cap, err := s.vision.LatestCapture(c.CameraKey); err == nil && cap != nil {
			last = cap.CapturedAt
		}
		t, err := time.Parse(time.RFC3339, last)
		if err == nil && now.Sub(t) >= window {
			s.raiseVisionAlert(storage.VisionAlert{AlertKey: key, Kind: "camera_silent", CameraKey: c.CameraKey,
				Message: fmt.Sprintf("%s has sent no picture for %d minutes.", c.Name, int(now.Sub(t).Minutes()))}, now)
		}
	}
}

func (s *Server) visionWatch() {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for now := range t.C {
		s.visionWatchTick(context.Background(), now)
	}
}

func (s *Server) handleVisionAckAlert(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "alert id must be a number")
		return
	}
	if _, err := s.vision.AckAlert(id, batchActor(r), time.Now()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ---- what the dashboard reads -----------------------------------------------

type batchSeen struct {
	storage.VisionObservation
	Species      string `json:"species"`
	CountCurrent *int   `json:"count_current"`
}

type cameraStatus struct {
	cameraView
	Latest  *storage.VisionCapture `json:"latest"`
	Batches []batchSeen            `json:"batches"`
	// TraysMissing names trays the newest picture could not find.
	TraysMissing []string `json:"trays_missing"`
	// LiveAt is when the newest live frame arrived; empty when none has.
	LiveAt string `json:"live_at,omitempty"`
	// Plants in the newest still (the correction if there is one) and how
	// many stills people have corrected. Signed-in only.
	Plants    *int `json:"plants,omitempty"`
	Corrected int  `json:"corrected_stills,omitempty"`
}

func (s *Server) seenWithBatch(obs []storage.VisionObservation) []batchSeen {
	out := make([]batchSeen, 0, len(obs))
	for _, o := range obs {
		row := batchSeen{VisionObservation: o}
		if b, err := s.batches.GetByCode(o.BatchCode); err == nil && b != nil {
			row.Species, row.CountCurrent = b.Species, b.CountCurrent
		}
		out = append(out, row)
	}
	return out
}

func traysMissing(l visionLayout, analysisJSON string) []string {
	var a struct {
		Trays []visionTrayResult `json:"trays"`
	}
	_ = json.Unmarshal([]byte(analysisJSON), &a)
	out := []string{}
	for i, t := range l.Trays {
		if i >= len(a.Trays) || !a.Trays[i].Found {
			name := strings.TrimSpace(t.Name)
			if name == "" {
				name = "Tray " + strconv.Itoa(i+1)
			}
			out = append(out, name)
		}
	}
	return out
}

// publicAlerts hides who acknowledged an alert from signed-out callers: no
// operator names on the public page.
func publicAlerts(list []storage.VisionAlert, signedIn bool) []storage.VisionAlert {
	if signedIn {
		return list
	}
	out := make([]storage.VisionAlert, len(list))
	for i, a := range list {
		a.AckedBy = ""
		out[i] = a
	}
	return out
}

// Insights (2026-11-28): what the cameras measure (plant counts, green cover,
// alerts, their history) is for signed-in people only. Pictures and live
// views stay public. Austin: "Only someone logged in should be able to see
// the AI insights."
func signedIn(r *http.Request) bool { return currentUser(r) != nil }

func withoutInsight(c *storage.VisionCapture) *storage.VisionCapture {
	if c == nil {
		return nil
	}
	cp := *c
	cp.GreenPct = nil
	return &cp
}

func (s *Server) handleVisionStatus(w http.ResponseWriter, r *http.Request) {
	insights := signedIn(r)
	cams, err := s.vision.Cameras()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]cameraStatus, 0, len(cams))
	for _, c := range cams {
		st := cameraStatus{cameraView: viewCamera(c), Batches: []batchSeen{}, TraysMissing: []string{}}
		if at := s.visionLive.lastAt(c.CameraKey); !at.IsZero() {
			st.LiveAt = at.UTC().Format(time.RFC3339)
		}
		if latest, err := s.vision.LatestCapture(c.CameraKey); err == nil && latest != nil {
			st.Latest = latest
			if obs, err := s.vision.ObservationsFor(latest.ID); err == nil {
				st.Batches = s.seenWithBatch(obs)
			}
			st.TraysMissing = traysMissing(st.Layout, latest.AnalysisJSON)
		}
		if !insights {
			st.Latest = withoutInsight(st.Latest)
			st.Batches, st.TraysMissing = []batchSeen{}, []string{}
		} else {
			if st.Latest != nil {
				n := s.plantsFor(st.Latest).count()
				st.Plants = &n
			}
			st.Corrected = s.vision.LabelCount(c.CameraKey)
		}
		out = append(out, st)
	}
	alerts, err := s.vision.OpenAlerts()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.visionRT.mu.Lock()
	requested := !s.visionRT.requestedAt.IsZero()
	s.visionRT.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":          s.visionSettings(),
		"lights_on":         s.lightsOn(r.Context()),
		"cameras":           out,
		"alerts":            insightAlerts(alerts, insights),
		"insights":          insights,
		"box_last_seen":     s.vision.LastSeen(),
		"capture_requested": requested,
	})
}

// insightAlerts: visitors get no camera alerts at all.
func insightAlerts(list []storage.VisionAlert, insights bool) []storage.VisionAlert {
	if !insights {
		return []storage.VisionAlert{}
	}
	return publicAlerts(list, true)
}

func (s *Server) handleVisionAlerts(w http.ResponseWriter, r *http.Request) {
	if !signedIn(r) {
		writeError(w, http.StatusUnauthorized, "sign in to see the camera alerts")
		return
	}
	list, err := s.vision.RecentAlerts(100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": publicAlerts(list, currentUser(r) != nil)})
}

func (s *Server) handleVisionCaptures(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("camera")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 || limit > 500 {
		limit = 96
	}
	list, err := s.vision.Captures(key, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !signedIn(r) {
		for i := range list {
			list[i].GreenPct = nil
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"captures": list})
}

func (s *Server) captureFromPath(w http.ResponseWriter, r *http.Request) *storage.VisionCapture {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "capture id must be a number")
		return nil
	}
	c, err := s.vision.Capture(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return nil
	}
	if c == nil {
		writeError(w, http.StatusNotFound, "no such capture")
		return nil
	}
	return c
}

func (s *Server) handleVisionCapture(w http.ResponseWriter, r *http.Request) {
	c := s.captureFromPath(w, r)
	if c == nil {
		return
	}
	obs, err := s.vision.ObservationsFor(c.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var analysis json.RawMessage = json.RawMessage(c.AnalysisJSON)
	if !json.Valid(analysis) {
		analysis = json.RawMessage(`{}`)
	}
	if !signedIn(r) {
		writeJSON(w, http.StatusOK, map[string]any{"capture": withoutInsight(c), "batches": []batchSeen{}, "analysis": json.RawMessage(`{}`)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"capture": c, "batches": s.seenWithBatch(obs), "analysis": analysis,
		"plants": s.plantsFor(c)})
}

func (s *Server) handleVisionImage(w http.ResponseWriter, r *http.Request) {
	c := s.captureFromPath(w, r)
	if c == nil {
		return
	}
	if c.ImageFile == "" {
		writeError(w, http.StatusNotFound, "this capture's picture is no longer kept")
		return
	}
	// image_file is written by this server, but never serve outside the store.
	full := filepath.Join(s.visionDir(), filepath.Clean("/"+c.ImageFile))
	f, err := os.Open(full)
	if err != nil {
		writeError(w, http.StatusNotFound, "the picture file is missing")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
	_, _ = io.Copy(w, f)
}

// handleVisionBatchSeries is a batch's camera history from one camera, oldest
// first, for the small trend line on the Cameras tab.
func (s *Server) handleVisionBatchSeries(w http.ResponseWriter, r *http.Request) {
	if !signedIn(r) {
		writeError(w, http.StatusUnauthorized, "sign in to see the camera history")
		return
	}
	q := r.URL.Query()
	list, err := s.vision.BatchHistory(q.Get("camera"), q.Get("batch"), 400)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].SeenAt < list[j].SeenAt })
	writeJSON(w, http.StatusOK, map[string]any{"series": list})
}
