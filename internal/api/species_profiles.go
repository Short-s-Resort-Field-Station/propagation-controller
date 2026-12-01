package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"propagation-controller/internal/species"
	"propagation-controller/internal/storage"
)

// Species profiles: per-species, per-stage saved settings a grower
// dials in once and re-applies to a shelf. settings holds the moisture-control
// settings (active control) plus EC/temperature target ranges (monitoring only).

func profileView(p storage.SpeciesProfile) map[string]any {
	return map[string]any{
		"id": p.ID, "species_id": p.SpeciesID, "stage": p.Stage, "name": p.Name,
		"settings":   json.RawMessage(p.SettingsJSON),
		"created_at": p.CreatedAt, "updated_at": p.UpdatedAt,
	}
}

type profileBody struct {
	SpeciesID string          `json:"species_id"`
	Stage     string          `json:"stage"`
	Name      string          `json:"name"`
	Settings  json.RawMessage `json:"settings"`
}

func (s *Server) handleListSpeciesProfiles(w http.ResponseWriter, r *http.Request) {
	list, err := s.Profiles.List(r.URL.Query().Get("species"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]map[string]any, 0, len(list))
	for _, p := range list {
		views = append(views, profileView(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"profiles": views})
}

func (s *Server) handleCreateSpeciesProfile(w http.ResponseWriter, r *http.Request) {
	var b profileBody
	if err := readJSON(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	b.SpeciesID = strings.TrimSpace(b.SpeciesID)
	b.Name = strings.TrimSpace(b.Name)
	if b.SpeciesID == "" || b.Name == "" {
		writeError(w, http.StatusBadRequest, "species_id and name are required")
		return
	}
	if err := species.ValidateProfileSettings(b.Settings); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id, err := s.Profiles.Insert(storage.SpeciesProfile{
		SpeciesID: b.SpeciesID, Stage: strings.TrimSpace(b.Stage), Name: b.Name,
		SettingsJSON: string(b.Settings),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	p, err := s.Profiles.Get(id)
	if !readBack(w, "profile", p, err) {
		return
	}
	s.EventLog.Info("species_profile_saved",
		fmt.Sprintf("saved profile %q for %s", b.Name, b.SpeciesID), eventActor(r), nil)
	writeJSON(w, http.StatusCreated, profileView(*p))
}

func (s *Server) handleGetSpeciesProfile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "id must be an integer")
		return
	}
	p, err := s.Profiles.Get(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if p == nil {
		writeError(w, http.StatusNotFound, "unknown profile")
		return
	}
	writeJSON(w, http.StatusOK, profileView(*p))
}

func (s *Server) handlePutSpeciesProfile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "id must be an integer")
		return
	}
	existing, err := s.Profiles.Get(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		writeError(w, http.StatusNotFound, "unknown profile")
		return
	}
	// species_id is fixed once created. A field left out keeps its value; a
	// blank name is ignored, a blank stage clears it.
	var b struct {
		Name     string          `json:"name"`
		Stage    *string         `json:"stage"`
		Settings json.RawMessage `json:"settings"`
	}
	if err := readJSON(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if strings.TrimSpace(b.Name) != "" {
		existing.Name = strings.TrimSpace(b.Name)
	}
	if b.Stage != nil {
		existing.Stage = strings.TrimSpace(*b.Stage)
	}
	if len(b.Settings) > 0 {
		if err := species.ValidateProfileSettings(b.Settings); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		existing.SettingsJSON = string(b.Settings)
	}
	if err := s.Profiles.Update(*existing); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	p, err := s.Profiles.Get(id)
	if !readBack(w, "profile", p, err) {
		return
	}
	s.EventLog.Info("species_profile_updated",
		fmt.Sprintf("updated profile %q", p.Name), eventActor(r), nil)
	writeJSON(w, http.StatusOK, profileView(*p))
}

func (s *Server) handleDeleteSpeciesProfile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "id must be an integer")
		return
	}
	if p, err := s.Profiles.Get(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	} else if p == nil {
		writeError(w, http.StatusNotFound, "unknown profile")
		return
	}
	if err := s.Profiles.Delete(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListSpecies(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"species": species.Catalog})
}
