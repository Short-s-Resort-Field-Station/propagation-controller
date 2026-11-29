package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"propagation-controller/internal/assess"
	"propagation-controller/internal/storage"
)

// The vision model's reading of each still (2026-11-28). Austin chose to add
// "a real vision model" on top of the colour-and-shape finder: it names each
// numbered plant from the shelf's species, reads its health and sums up the
// shelf. Runs on each timed still (four a day per camera) when a key is
// installed and the camera setting "ai_assess" is on. Signed-in only.

// aiCost prices a call at the model's rates (USD per million tokens).
func aiCost(model string, in, out int64) float64 {
	pin, pout := 0.0, 0.0
	switch {
	case model == assess.Model:
		pin, pout = 4.0, 20.0
	default:
		if p, ok := assess.OpenAIPrices[model]; ok {
			pin, pout = p[0], p[1]
		}
	}
	return float64(in)/1e6*pin + float64(out)/1e6*pout
}

// newAssessor reads whichever API key is installed;
// PROPAGATION_AI_KEY_DIR overrides the folder (for development).
func newAssessor() assess.Reader {
	dir := os.Getenv("PROPAGATION_AI_KEY_DIR")
	if dir == "" {
		dir = assess.DefaultKeyDir
	}
	return assess.New(dir)
}

// ai returns the assessor, reading the key file again if there was none:
// installing a key takes effect without restarting the daemon.
func (s *Server) ai() assess.Reader {
	s.aiMu.Lock()
	defer s.aiMu.Unlock()
	if s.assessor == nil && s.aiKeyCheck && time.Since(s.aiKeyAt) > 30*time.Second {
		s.aiKeyAt = time.Now()
		s.assessor = newAssessor()
	}
	return s.assessor
}

// aiView is what the Cameras tab shows for one still.
type aiView struct {
	Model     string         `json:"model"`
	At        string         `json:"at"`
	Error     string         `json:"error,omitempty"`
	Result    *assess.Result `json:"result,omitempty"`
	CostUSD   float64        `json:"cost_usd"`
	Running   bool           `json:"running,omitempty"`
	Available bool           `json:"available"`
}

func (s *Server) aiFor(captureID int64) *aiView {
	v := &aiView{Available: s.ai() != nil}
	s.aiMu.Lock()
	v.Running = s.aiRunning[captureID]
	s.aiMu.Unlock()
	a, err := s.vision.Assessment(captureID)
	if err != nil || a == nil {
		return v
	}
	v.Model, v.At, v.Error = a.Model, a.CreatedAt, a.Error
	v.CostUSD = aiCost(a.Model, a.InputTokens, a.OutputTokens)
	if a.ResultJSON != "" {
		var r assess.Result
		if json.Unmarshal([]byte(a.ResultJSON), &r) == nil {
			v.Result = &r
		}
	}
	return v
}

// shelfFor gathers what the controller knows about a camera's shelf.
func (s *Server) shelfFor(cam storage.VisionCamera) assess.Shelf {
	sh := assess.Shelf{Name: cam.Name}
	for _, c := range s.candidatesFor(cam.ZoneKey) {
		if c.Latin != "" {
			sh.Species = append(sh.Species, fmt.Sprintf("%s (%s)", c.Name, strings.ToLower(c.Latin)))
		} else {
			sh.Species = append(sh.Species, c.Name)
		}
	}
	zone, _ := s.zones.GetByKey(cam.ZoneKey)
	if zone == nil {
		return sh
	}
	sh.Name = zone.Name
	if zone.SoilSensorKey != nil && s.readings != nil {
		if r, err := s.readings.Latest(*zone.SoilSensorKey); err == nil && r != nil && time.Since(r.ReadAt) < 30*time.Minute {
			v := r.Value
			sh.MoisturePct = &v
		}
	}
	if s.moisture != nil {
		if rule, err := s.moisture.GetByZoneID(zone.ID); err == nil && rule != nil {
			lo := rule.TriggerBelow
			sh.MoistureLo = &lo
			sh.MoistureHi = rule.RecoveredAbove
		}
	}
	if s.cycles != nil {
		if c, err := s.cycles.LastWateredForZone(zone.ID); err == nil && c != nil {
			sh.LastWatered = c.StartedAt.Local().Format("2006-01-02 15:04")
			if d := c.ActualDurationSeconds; d != nil {
				if *d < 120 {
					sh.LastWatered += fmt.Sprintf(", pump ran %d s", *d)
				} else {
					sh.LastWatered += fmt.Sprintf(", %d min soak", (*d+30)/60)
				}
			}
		}
	}
	return sh
}

// runAssessment asks the vision model about one still and keeps the answer.
func (s *Server) runAssessment(captureID int64) {
	assessor := s.ai()
	if assessor == nil {
		return
	}
	s.aiMu.Lock()
	if s.aiRunning[captureID] {
		s.aiMu.Unlock()
		return
	}
	s.aiRunning[captureID] = true
	s.aiMu.Unlock()
	defer func() { s.aiMu.Lock(); delete(s.aiRunning, captureID); s.aiMu.Unlock() }()

	save := func(r *assess.Result, use assess.Usage, err error) {
		a := storage.VisionAssessment{CaptureID: captureID, Model: assessor.Model(),
			InputTokens: use.InputTokens, OutputTokens: use.OutputTokens, CreatedAt: storage.VisionTime(time.Now())}
		if err != nil {
			a.Error = err.Error()
		}
		if r != nil {
			raw, _ := json.Marshal(r)
			a.ResultJSON = string(raw)
		}
		if e := s.vision.SaveAssessment(a); e != nil {
			s.log.Warn().Err(e).Msg("vision: could not save assessment")
		}
		if s.bus != nil {
			s.bus.Publish("vision_assessment", map[string]any{"capture_id": captureID})
		}
	}
	c, err := s.vision.Capture(captureID)
	if err != nil || c == nil || c.ImageFile == "" {
		save(nil, assess.Usage{}, errors.New("the picture is not kept"))
		return
	}
	cam, err := s.vision.Camera(c.CameraKey)
	if err != nil || cam == nil {
		save(nil, assess.Usage{}, errors.New("the camera is gone"))
		return
	}
	jpg, err := os.ReadFile(filepath.Join(s.visionDir(), filepath.Clean("/"+c.ImageFile)))
	if err != nil {
		save(nil, assess.Usage{}, errors.New("the picture file is missing"))
		return
	}
	found := foundPlants(c.AnalysisJSON)
	boxes := make([]assess.Box, len(found))
	for i, p := range found {
		boxes[i] = assess.Box{N: i + 1, X: p.X, Y: p.Y, W: p.W, H: p.H}
	}
	r, use, err := assessor.Assess(context.Background(), jpg, s.shelfFor(*cam), boxes)
	if err != nil {
		s.log.Warn().Err(err).Int64("capture", captureID).Msg("vision: assessment failed")
		save(nil, use, err)
		return
	}
	save(&r, use, nil)
}

// handleVisionAssess asks the vision model (again) about one still.
func (s *Server) handleVisionAssess(w http.ResponseWriter, r *http.Request) {
	c := s.captureFromPath(w, r)
	if c == nil {
		return
	}
	if s.ai() == nil {
		writeError(w, http.StatusConflict, "no vision model key is installed on the controller")
		return
	}
	if c.ImageFile == "" {
		writeError(w, http.StatusConflict, "this still's picture is no longer kept")
		return
	}
	go s.runAssessment(c.ID)
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "asked"})
}

// aiNames lays the model's reading over the names for the camera's own
// boxes: a confident species it gives wins over the shape rule, and a box it
// says is not a plant is marked. A person's names still win over both.
func aiNames(names []plantName, plants []visionPlant, r *assess.Result, cands []shelfSpecies) []plantName {
	if r == nil {
		return names
	}
	known := map[string]string{}
	for _, c := range cands {
		known[strings.ToLower(c.Name)] = c.Name
	}
	notPlant := map[int]bool{}
	for _, n := range r.NotPlantBoxes {
		notPlant[n] = true
	}
	byN := map[int]assess.PlantReading{}
	for _, p := range r.Plants {
		byN[p.N] = p
	}
	out := make([]plantName, len(names))
	copy(out, names)
	for i := range out {
		if i < len(plants) && plants[i].Species != "" {
			continue // a person named it
		}
		n := i + 1
		if notPlant[n] {
			out[i] = plantName{Species: "", Sure: false, Why: "vision model: not a plant", Health: "not a plant"}
			continue
		}
		p, ok := byN[n]
		if !ok {
			continue
		}
		out[i].Health, out[i].Note = p.Health, p.Note
		// The model may answer "Buttonbush (cephalanthus occidentalis)", the
		// way the shelf's species are listed to it: match the common name.
		said := strings.TrimSpace(p.Species)
		if i := strings.Index(said, " ("); i > 0 {
			said = said[:i]
		}
		if name, ok := known[strings.ToLower(said)]; ok && p.Confidence != "low" {
			out[i].Species, out[i].Sure = name, true
			out[i].Why = "vision model (" + p.Confidence + " confidence)"
		}
	}
	return out
}
