package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"propagation-controller/internal/species"
	"propagation-controller/internal/storage"
)

// What the cameras make of the shelves (2026-11-28). Austin: "it should know
// what plants are on each shelf based on the piconium's data, and it should
// be able to see how the plants react to water."
//
// Naming: each shelf has up to two species recorded on it (zone config
// species / species2). The camera box reports each plant's shape; a long,
// narrow plant on a shelf with one grass is called the grass, a broad one
// the other species. Two broad-leaved species cannot be told apart by shape,
// so those plants are "unsure" until a person names them. A name a person
// gives always wins and is kept as a training label.
//
// Water: every ten minutes while the lights are on the box posts the leaf
// cover of each tray (numbers only). It is charted against the shelf's soil
// moisture and its waterings, and each watering gets a before/after.
// Signed-in only, like every insight.

// ---- naming ----------------------------------------------------------------------

type shelfSpecies struct {
	Name     string `json:"name"`
	Latin    string `json:"latin,omitempty"`
	Category string `json:"category,omitempty"` // from the species catalog: grass, shrub, ...
}

type plantName struct {
	Species string `json:"species"` // "" when unsure
	Sure    bool   `json:"sure"`
	Why     string `json:"why"`
	// From the vision model, when it has read the still.
	Health string `json:"health,omitempty"`
	Note   string `json:"note,omitempty"`
}

// candidatesFor reads the species recorded on the camera's shelf.
func (s *Server) candidatesFor(zoneKey string) []shelfSpecies {
	if zoneKey == "" || s.zones == nil {
		return []shelfSpecies{}
	}
	z, err := s.zones.GetByKey(zoneKey)
	if err != nil || z == nil {
		return []shelfSpecies{}
	}
	var cfg struct {
		Species, SpeciesLatin, Species2, Species2Latin string
	}
	var raw map[string]any
	_ = json.Unmarshal([]byte(z.ConfigJSON), &raw)
	str := func(k string) string { v, _ := raw[k].(string); return strings.TrimSpace(v) }
	cfg.Species, cfg.SpeciesLatin = str("species"), str("species_latin")
	cfg.Species2, cfg.Species2Latin = str("species2"), str("species2_latin")
	out := []shelfSpecies{}
	for _, c := range [][2]string{{cfg.Species, cfg.SpeciesLatin}, {cfg.Species2, cfg.Species2Latin}} {
		if c[0] == "" {
			continue
		}
		sp := shelfSpecies{Name: c[0], Latin: c[1]}
		for _, k := range species.Catalog {
			if strings.EqualFold(k.Common, c[0]) {
				sp.Category = k.Category
				if sp.Latin == "" {
					sp.Latin = k.Latin
				}
				break
			}
		}
		out = append(out, sp)
	}
	return out
}

// Shape thresholds, measured on Shelf 2 under the grow light (2026-11-28):
// grass blades came out 2.9-7.1 times longer than wide, broad seedlings 1.0-2.1.
const (
	grassElong = 2.8
	grassFill  = 0.45
	broadElong = 2.2
)

func namePlants(cands []shelfSpecies, plants []visionPlant) []plantName {
	out := make([]plantName, len(plants))
	var grass, broad []shelfSpecies
	for _, c := range cands {
		if c.Category == "grass" {
			grass = append(grass, c)
		} else {
			broad = append(broad, c)
		}
	}
	names := func(list []shelfSpecies) string {
		n := make([]string, len(list))
		for i, c := range list {
			n[i] = c.Name
		}
		return strings.Join(n, " or ")
	}
	for i, p := range plants {
		switch {
		case p.Species != "":
			out[i] = plantName{Species: p.Species, Sure: true, Why: "named by a person"}
		case len(cands) == 0:
			out[i] = plantName{Why: "no species is recorded for this shelf"}
		case len(cands) == 1:
			out[i] = plantName{Species: cands[0].Name, Sure: true, Why: "the only species recorded on this shelf"}
		case len(grass) == 1 && len(broad) == 1 && p.Elong != nil:
			e, f := *p.Elong, 1.0
			if p.Fill != nil {
				f = *p.Fill
			}
			switch {
			case p.Kind == "pink":
				// The grasses on these shelves are never pink; a long pink
				// leaf is a broad-leaved seedling's (seen on Shelf 2).
				out[i] = plantName{Species: broad[0].Name, Sure: true, Why: "pink leaves: not the grass"}
			case e >= grassElong && f <= grassFill:
				out[i] = plantName{Species: grass[0].Name, Sure: true, Why: fmt.Sprintf("long, narrow leaves (%.1f times longer than wide): the shelf's grass", e)}
			case e <= broadElong:
				out[i] = plantName{Species: broad[0].Name, Sure: true, Why: fmt.Sprintf("broad leaves (%.1f times longer than wide): not the grass", e)}
			default:
				out[i] = plantName{Why: fmt.Sprintf("shape in between (%.1f times longer than wide): %s", e, names(cands))}
			}
		default:
			out[i] = plantName{Why: "the camera cannot tell " + names(cands) + " apart by shape yet; name it to teach it"}
		}
	}
	return out
}

// tally counts plants per name, with "" for unsure.
func tally(names []plantName) map[string]int {
	m := map[string]int{}
	for _, n := range names {
		m[n.Species]++
	}
	return m
}

// ---- measurements between stills -----------------------------------------------

func finite(vs ...float64) bool {
	for _, v := range vs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// handleVisionPostMeasure takes one tray measurement from the camera box.
func (s *Server) handleVisionPostMeasure(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	tok := bearerToken(r)
	if d, err := s.vision.DeviceByHash(hashToken(tok), now); tok == "" || err != nil || d == nil {
		writeError(w, http.StatusUnauthorized, "a camera box token is required")
		return
	}
	var m storage.VisionMeasure
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&m); err != nil {
		writeError(w, http.StatusBadRequest, "body must be a measurement: "+err.Error())
		return
	}
	cam, err := s.vision.Camera(m.CameraKey)
	if err != nil || cam == nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("no camera %q", m.CameraKey))
		return
	}
	if m.Plants < 0 || m.Plants > maxPlants || !finite(m.LeafPct, m.GreenPct, m.PinkPct) ||
		m.LeafPct < 0 || m.LeafPct > 100 || m.GreenPct < 0 || m.GreenPct > 100 || m.PinkPct < 0 || m.PinkPct > 100 {
		writeError(w, http.StatusBadRequest, "a measurement is out of range")
		return
	}
	at, err := time.Parse(time.RFC3339, m.At)
	if err != nil || at.After(now.Add(10*time.Minute)) || at.Before(now.Add(-24*time.Hour)) {
		at = now
	}
	m.At = storage.VisionTime(at)
	if err := s.vision.InsertMeasure(m); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.vision.PruneMeasures(storage.VisionTime(now.AddDate(0, 0, -180)))
	w.WriteHeader(http.StatusNoContent)
}

type waterResponse struct {
	StartedAt      string   `json:"started_at"`
	Minutes        int      `json:"minutes"`
	MoistureBefore *float64 `json:"moisture_before,omitempty"`
	MoistureAfter  *float64 `json:"moisture_after,omitempty"`
	LeafBefore     *float64 `json:"leaf_before,omitempty"`
	LeafAfter      *float64 `json:"leaf_after,omitempty"`
	LeafChangePct  *float64 `json:"leaf_change_pct,omitempty"`
}

type moisturePoint struct {
	At  string  `json:"at"`
	Avg float64 `json:"avg"`
}

type wateringMark struct {
	StartedAt string `json:"started_at"`
	EndedAt   string `json:"ended_at,omitempty"`
	Result    string `json:"result"`
	Trigger   string `json:"trigger"`
}

// meanLeaf averages leaf cover over measurements inside [from, to).
func meanLeaf(ms []storage.VisionMeasure, from, to time.Time) *float64 {
	sum, n := 0.0, 0
	for _, m := range ms {
		t, err := time.Parse(time.RFC3339, m.At)
		if err != nil || t.Before(from) || !t.Before(to) {
			continue
		}
		sum += m.LeafPct
		n++
	}
	if n == 0 {
		return nil
	}
	v := math.Round(sum/float64(n)*100) / 100
	return &v
}

// handleVisionWater is a camera's leaf cover over time beside its shelf's
// soil moisture and waterings, and a before/after for each watering.
func (s *Server) handleVisionWater(w http.ResponseWriter, r *http.Request) {
	if !signedIn(r) {
		writeError(w, http.StatusUnauthorized, "sign in to see how the plants respond to water")
		return
	}
	key := r.URL.Query().Get("camera")
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if hours < 1 || hours > 24*14 {
		hours = 48
	}
	cam, err := s.vision.Camera(key)
	if err != nil || cam == nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("no camera %q", key))
		return
	}
	now := time.Now()
	from := now.Add(-time.Duration(hours) * time.Hour)
	ms, err := s.vision.Measures(key, storage.VisionTime(from.Add(-3*time.Hour)), 5000)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := map[string]any{"camera_key": key, "hours": hours, "measures": ms,
		"moisture": []moisturePoint{}, "waterings": []wateringMark{}, "responses": []waterResponse{}}
	zone, _ := s.zones.GetByKey(cam.ZoneKey)
	if zone == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	if zone.SoilSensorKey != nil && s.readings != nil {
		if b, err := s.readings.Bucketed(*zone.SoilSensorKey, from, now, 10*time.Minute); err == nil {
			pts := make([]moisturePoint, 0, len(b))
			for _, a := range b {
				if a.AvgValue != nil {
					pts = append(pts, moisturePoint{At: a.HourStart.UTC().Format(time.RFC3339), Avg: math.Round(*a.AvgValue*10) / 10})
				}
			}
			out["moisture"] = pts
		}
	}
	var cycles []storage.Cycle
	if s.cycles != nil {
		cycles, _ = s.cycles.List(zone.ZoneKey, 200)
	}
	sort.Slice(cycles, func(i, j int) bool { return cycles[i].StartedAt.Before(cycles[j].StartedAt) })
	marks, resps := []wateringMark{}, []waterResponse{}
	for _, c := range cycles {
		if c.StartedAt.Before(from) {
			continue
		}
		if c.TriggerSource != nil && (*c.TriggerSource == "drain" || *c.TriggerSource == "purge") {
			continue // the tray drained or purged; no water went on
		}
		m := wateringMark{StartedAt: c.StartedAt.UTC().Format(time.RFC3339), Result: c.Result, Trigger: c.TriggerType}
		end := now
		if c.EndedAt != nil {
			m.EndedAt = c.EndedAt.UTC().Format(time.RFC3339)
			end = *c.EndedAt
		}
		marks = append(marks, m)
		if c.EndedAt == nil || c.ActualDurationSeconds == nil || *c.ActualDurationSeconds < 30 {
			continue
		}
		resp := waterResponse{StartedAt: m.StartedAt, Minutes: *c.ActualDurationSeconds / 60,
			MoistureBefore: c.SoilMoistureStart, MoistureAfter: c.SoilMoistureEnd,
			// Leaf cover in the two hours before against 30 minutes to three
			// hours after: long enough for a wilted plant to lift.
			LeafBefore: meanLeaf(ms, c.StartedAt.Add(-2*time.Hour), c.StartedAt),
			LeafAfter:  meanLeaf(ms, end.Add(30*time.Minute), end.Add(3*time.Hour))}
		if resp.LeafBefore != nil && resp.LeafAfter != nil && *resp.LeafBefore > 0 {
			v := math.Round((*resp.LeafAfter / *resp.LeafBefore - 1)*1000) / 10
			resp.LeafChangePct = &v
		}
		resps = append(resps, resp)
	}
	out["waterings"], out["responses"] = marks, resps
	writeJSON(w, http.StatusOK, out)
}
