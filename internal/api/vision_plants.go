package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"propagation-controller/internal/storage"
)

// Plant boxes (2026-11-28). Austin: "I would like to see the AI overlay that
// identifies each plant. Can I have a UI where I can correct the ai?"
//
// The camera box finds each plant (camera-box/plantfind.py, colour-based) and
// sends one box per plant with every still and every live frame. Signed-in
// people see the boxes over the picture; a Grower can correct a still's
// boxes, and the corrected list wins over what the camera found. Corrected
// stills are kept for good (see ExpiredImages): they are the training set
// for a better plant finder.

const maxPlants = 300

// visionPlant is one plant as a box, in fractions of the picture.
type visionPlant struct {
	X     float64  `json:"x"`
	Y     float64  `json:"y"`
	W     float64  `json:"w"`
	H     float64  `json:"h"`
	Kind  string   `json:"kind,omitempty"`  // "green" | "pink" (leaf colour the finder saw)
	Score *float64 `json:"score,omitempty"` // the finder's confidence, 0-1; absent on boxes people drew
	// Shape the finder measured: long side over short side of the leaves'
	// tightest rotated rectangle, and the share of the box that is leaf.
	Elong *float64 `json:"elong,omitempty"`
	Fill  *float64 `json:"fill,omitempty"`
	// Species a person gave this plant on the Cameras tab (a training label).
	Species string `json:"species,omitempty"`
}

func validatePlants(list []visionPlant) error {
	if len(list) > maxPlants {
		return fmt.Errorf("at most %d plants in one picture", maxPlants)
	}
	bad := func(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) }
	for i, p := range list {
		if bad(p.X) || bad(p.Y) || bad(p.W) || bad(p.H) ||
			p.X < 0 || p.Y < 0 || p.W <= 0 || p.H <= 0 || p.X+p.W > 1.001 || p.Y+p.H > 1.001 {
			return fmt.Errorf("plant %d is not a box inside the picture", i+1)
		}
		if p.Kind != "" && p.Kind != "green" && p.Kind != "pink" {
			return fmt.Errorf("plant %d: kind must be green or pink", i+1)
		}
		if p.Score != nil && (bad(*p.Score) || *p.Score < 0 || *p.Score > 1) {
			return fmt.Errorf("plant %d: score must be between 0 and 1", i+1)
		}
		if (p.Elong != nil && (bad(*p.Elong) || *p.Elong < 1 || *p.Elong > 100)) ||
			(p.Fill != nil && (bad(*p.Fill) || *p.Fill < 0 || *p.Fill > 1)) {
			return fmt.Errorf("plant %d: shape is out of range", i+1)
		}
		if len(p.Species) > 60 {
			return fmt.Errorf("plant %d: species name is too long", i+1)
		}
	}
	return nil
}

// foundPlants reads the boxes the camera box sent with a still.
func foundPlants(analysisJSON string) []visionPlant {
	var a struct {
		Plants []visionPlant `json:"plants"`
	}
	_ = json.Unmarshal([]byte(analysisJSON), &a)
	if a.Plants == nil {
		return []visionPlant{}
	}
	return a.Plants
}

type plantsView struct {
	Found     []visionPlant  `json:"found"`
	Corrected *correctedView `json:"corrected"`
	// Names line up with the plants shown: the correction if there is one,
	// else what was found. Tally counts plants per species ("" = unsure).
	Names      []plantName    `json:"names"`
	Tally      map[string]int `json:"tally"`
	Candidates []shelfSpecies `json:"candidates"`
	// The vision model's reading of the still (signed-in reads only).
	AI *aiView `json:"ai,omitempty"`
}

type correctedView struct {
	Plants    []visionPlant `json:"plants"`
	LabeledBy string        `json:"labeled_by"`
	LabeledAt string        `json:"labeled_at"`
	// CarriedFrom is set when this still has no correction of its own and the
	// list shown is the person's last correction on an earlier still from the
	// same camera (2026-11-29: Austin corrected last night's stills and found
	// the morning's stills back to the camera's guesses). Saving makes it
	// this still's own.
	CarriedFrom   int64  `json:"carried_from,omitempty"`
	CarriedFromAt string `json:"carried_from_at,omitempty"`
}

func (s *Server) plantsFor(c *storage.VisionCapture) plantsView {
	v := plantsView{Found: foundPlants(c.AnalysisJSON)}
	if l, err := s.vision.Label(c.ID); err == nil && l != nil {
		var list []visionPlant
		if json.Unmarshal([]byte(l.PlantsJSON), &list) == nil {
			if list == nil {
				list = []visionPlant{}
			}
			v.Corrected = &correctedView{Plants: list, LabeledBy: l.LabeledBy, LabeledAt: l.LabeledAt}
		}
	} else if l, at, err := s.vision.LatestLabelBefore(c.CameraKey, c.CapturedAt); err == nil && l != nil {
		var list []visionPlant
		if json.Unmarshal([]byte(l.PlantsJSON), &list) == nil && list != nil {
			v.Corrected = &correctedView{Plants: list, LabeledBy: l.LabeledBy, LabeledAt: l.LabeledAt,
				CarriedFrom: l.CaptureID, CarriedFromAt: at}
		}
	}
	zone := ""
	if cam, err := s.vision.Camera(c.CameraKey); err == nil && cam != nil {
		zone = cam.ZoneKey
	}
	v.Candidates = s.candidatesFor(zone)
	shown := v.Found
	if v.Corrected != nil {
		shown = v.Corrected.Plants
	}
	v.Names = namePlants(v.Candidates, shown)
	v.AI = s.aiFor(c.ID)
	if v.Corrected == nil && v.AI.Result != nil {
		// The model numbered the camera's own boxes; its reading applies to
		// them, not to a person's corrected list.
		v.Names = aiNames(v.Names, shown, v.AI.Result, v.Candidates)
	}
	v.Tally = tally(v.Names)
	return v
}

// count is the number of plants in a still: the correction if there is one.
func (v plantsView) count() int {
	if v.Corrected != nil {
		return len(v.Corrected.Plants)
	}
	return len(v.Found)
}

// handleVisionPutPlants saves a person's corrected boxes for one still.
func (s *Server) handleVisionPutPlants(w http.ResponseWriter, r *http.Request) {
	c := s.captureFromPath(w, r)
	if c == nil {
		return
	}
	var body struct {
		Plants []visionPlant `json:"plants"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "body must be {\"plants\": [...]}: "+err.Error())
		return
	}
	if body.Plants == nil {
		body.Plants = []visionPlant{}
	}
	if err := validatePlants(body.Plants); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	for i := range body.Plants {
		body.Plants[i].Score = nil // a person's box is not a guess
	}
	raw, _ := json.Marshal(body.Plants)
	by := "someone"
	if u := currentUser(r); u != nil {
		by = u.Username
	}
	if err := s.vision.SaveLabel(storage.VisionLabel{CaptureID: c.ID, PlantsJSON: string(raw), LabeledBy: by,
		LabeledAt: storage.VisionTime(time.Now())}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	found := foundPlants(c.AnalysisJSON)
	s.eventLog.Info("vision_corrected", fmt.Sprintf("plants corrected on a %s picture: camera found %d, corrected to %d",
		c.CameraKey, len(found), len(body.Plants)), "api", map[string]any{"capture_id": c.ID, "camera_key": c.CameraKey})
	writeJSON(w, http.StatusOK, s.plantsFor(c))
}

// handleVisionDeletePlants drops a correction: the still goes back to what
// the camera found.
func (s *Server) handleVisionDeletePlants(w http.ResponseWriter, r *http.Request) {
	c := s.captureFromPath(w, r)
	if c == nil {
		return
	}
	if err := s.vision.DeleteLabel(c.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.plantsFor(c))
}

// handleVisionLivePlants is the boxes the camera box found in the newest live
// frame. Insights are for signed-in people only.
func (s *Server) handleVisionLivePlants(w http.ResponseWriter, r *http.Request) {
	if !signedIn(r) {
		writeError(w, http.StatusUnauthorized, "sign in to see what the camera finds")
		return
	}
	key := chi.URLParam(r, "key")
	plants, at := s.visionLive.plants(key)
	if at.IsZero() || time.Since(at) > liveStaleAfter {
		writeError(w, http.StatusNotFound, "this camera is not sending a live view right now")
		return
	}
	zone := ""
	if cam, err := s.vision.Camera(key); err == nil && cam != nil {
		zone = cam.ZoneKey
	}
	cands := s.candidatesFor(zone)
	names := namePlants(cands, plants)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"at": at.UTC().Format(time.RFC3339Nano), "plants": plants,
		"names": names, "tally": tally(names), "candidates": cands})
}

// parseLivePlants reads the optional X-Plants header on a live frame. A bad
// header is ignored, not refused: the frame itself is still good.
func parseLivePlants(r *http.Request) []visionPlant {
	h := r.Header.Get("X-Plants")
	if h == "" {
		return nil
	}
	var list []visionPlant
	if json.Unmarshal([]byte(h), &list) != nil || validatePlants(list) != nil {
		return nil
	}
	return list
}
