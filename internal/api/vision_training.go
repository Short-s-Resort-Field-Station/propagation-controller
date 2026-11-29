package api

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Training set (2026-11-28). Austin: "can we use this to train a small model
// on our own plants so it can all run on the nano?" This exports every still
// whose plants have been checked, by a person's correction or by the vision
// model, as a detection training set in the YOLO layout:
//
//	images/<capture>.jpg
//	labels/<capture>.txt   one line per plant: class cx cy w h (fractions)
//	classes.txt            class index → name; "plant" is a plant of unknown species
//	manifest.json          where each still's labels came from
//
// A still nobody checked (colour finder only) is left out: its boxes are too
// noisy to teach from. Steward only; the pictures are already public, the
// labels are the work.

type trainingItem struct {
	Capture    int64  `json:"capture_id"`
	Camera     string `json:"camera_key"`
	CapturedAt string `json:"captured_at"`
	Source     string `json:"source"` // "person" | "vision model"
	Boxes      int    `json:"boxes"`
}

func (s *Server) handleVisionTrainingSet(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	cams, err := s.vision.Cameras()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	type box struct {
		class      string
		x, y, w, h float64
	}
	type still struct {
		item  trainingItem
		path  string
		boxes []box
	}
	var stills []still
	classSet := map[string]bool{"plant": true}
	for _, cam := range cams {
		caps, err := s.vision.Captures(cam.CameraKey, 5000)
		if err != nil {
			continue
		}
		for i := range caps {
			c := &caps[i]
			if c.ImageFile == "" {
				continue
			}
			v := s.plantsFor(c)
			var list []visionPlant
			source := ""
			switch {
			case v.Corrected != nil && v.Corrected.CarriedFrom == 0:
				list, source = v.Corrected.Plants, "person"
			case v.Corrected != nil:
				continue // carried from an earlier still, not checked against this one
			case v.AI != nil && v.AI.Result != nil:
				list, source = v.Found, "vision model"
			default:
				continue
			}
			st := still{item: trainingItem{Capture: c.ID, Camera: c.CameraKey, CapturedAt: c.CapturedAt, Source: source},
				path: filepath.Join(s.visionDir(), filepath.Clean("/"+c.ImageFile))}
			for j, p := range list {
				name := ""
				if j < len(v.Names) {
					n := v.Names[j]
					if n.Why == "vision model: not a plant" {
						continue
					}
					// Only names a person gave or the model gave with
					// confidence teach a species; anything else is "plant".
					if n.Species != "" && (n.Why == "named by a person" || strings.HasPrefix(n.Why, "vision model")) {
						name = n.Species
					}
				}
				if name == "" {
					name = "plant"
				}
				classSet[name] = true
				st.boxes = append(st.boxes, box{name, p.X, p.Y, p.W, p.H})
			}
			st.item.Boxes = len(st.boxes)
			stills = append(stills, st)
		}
	}
	classes := make([]string, 0, len(classSet))
	for c := range classSet {
		if c != "plant" {
			classes = append(classes, c)
		}
	}
	sort.Strings(classes)
	classes = append([]string{"plant"}, classes...)
	index := map[string]int{}
	for i, c := range classes {
		index[c] = i
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="shelf-plants-%s.zip"`, time.Now().Format("2006-01-02")))
	zw := zip.NewWriter(w)
	defer zw.Close()
	manifest := []trainingItem{}
	for _, st := range stills {
		f, err := os.Open(st.path)
		if err != nil {
			continue
		}
		iw, err := zw.Create(fmt.Sprintf("images/%d.jpg", st.item.Capture))
		if err == nil {
			_, err = io.Copy(iw, f)
		}
		f.Close()
		if err != nil {
			return
		}
		lw, err := zw.Create(fmt.Sprintf("labels/%d.txt", st.item.Capture))
		if err != nil {
			return
		}
		for _, b := range st.boxes {
			fmt.Fprintf(lw, "%d %.5f %.5f %.5f %.5f\n", index[b.class], b.x+b.w/2, b.y+b.h/2, b.w, b.h)
		}
		manifest = append(manifest, st.item)
	}
	if cw, err := zw.Create("classes.txt"); err == nil {
		io.WriteString(cw, strings.Join(classes, "\n")+"\n")
	}
	if mw, err := zw.Create("manifest.json"); err == nil {
		enc := json.NewEncoder(mw)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"exported_at": time.Now().UTC().Format(time.RFC3339), "classes": classes, "stills": manifest})
	}
}
