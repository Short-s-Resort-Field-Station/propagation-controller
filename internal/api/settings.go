package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"

	"propagation-controller/internal/automation"
)

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	all, err := s.Settings.All()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := map[string]json.RawMessage{}
	for k, v := range all {
		out[k] = json.RawMessage(v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": out})
}

// handlePutSettings accepts a partial map of settings keys. Each key in the
// body replaces that key, except:
//
//   - "safety" is validated and hot-applied to the running supervisor, which
//     stores it.
//   - "maintenance" and "automation" are validated, stored and logged by
//     the automation package (automation merges into the stored value:
//     fields left out keep their current value).
//
// A key that fails validation stops the request with 400; keys before it in
// sorted order are already stored.
func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var body map[string]json.RawMessage
	if err := readJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if len(body) == 0 {
		writeError(w, http.StatusBadRequest, "no settings provided")
		return
	}
	// Keys apply in a fixed (sorted) order, so which ones are already stored
	// when a later one is refused does not depend on map order.
	keys := make([]string, 0, len(body))
	for key := range body {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		raw := body[key]
		var status int
		var err error
		switch key {
		case "safety":
			status, err = s.putSafetySetting(raw)
		case "maintenance":
			if err = automation.SaveMaintenance(s.Settings, s.EventLog, raw, eventActor(r)); err != nil {
				status = refusalStatus(err)
			}
		case "automation":
			if err = automation.SaveSetting(s.Settings, s.EventLog, raw, eventActor(r)); err != nil {
				status = refusalStatus(err)
			}
		default:
			if err = s.Settings.Set(key, string(raw)); err != nil {
				status = http.StatusInternalServerError
			}
		}
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
	}
	s.EventLog.Info("settings_updated", "settings updated", eventActor(r), nil)
	s.handleGetSettings(w, r) // every setting as stored, like GET
}

func badSetting(key string, err error) (int, error) {
	return http.StatusBadRequest, fmt.Errorf("invalid %s config: %w", key, err)
}

func (s *Server) putSafetySetting(raw json.RawMessage) (int, error) {
	// Start from the limits in force, so a field left out keeps its value. A
	// bare struct would read a missing min_reservoir_level as 0 and a missing
	// reservoir_offline_lockout as false, quietly switching protection off.
	cfg := s.Safety.Config()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return badSetting("safety", err)
	}
	if err := s.Safety.UpdateConfig(cfg); err != nil {
		return badSetting("safety", err)
	}
	return 0, nil
}
