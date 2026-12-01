package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/storage"
)

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := storage.EventFilter{
		Level:     q.Get("level"),
		EventType: q.Get("type"),
		Limit:     parseIntOr(q.Get("limit"), 100),
	}
	var ok bool
	if filter.From, filter.To, ok = timeRange(w, q); !ok {
		return
	}
	events, err := s.EventHistory.List(filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if events == nil {
		events = []storage.Event{}
	}
	if !signedIn(r) {
		redactAccountEvents(events)
		s.redactAddonEvents(events)
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

// Account events name operators. The public page is read-only for anyone
// not signed in, and "who runs this unit" is not part of what it shows
// (no names on the public-facing site) — so an
// anonymous caller gets these events with the operator anonymised. Signed-in
// operators and the rack console see the full record.
var publicAccountEvents = map[string]string{
	"push_subscribed":     "an operator enabled phone notifications",
	"auth_setup_complete": "the steward account was created",
	"user_created":        "an operator account was created",
	"user_signed_in":      "an operator signed in",
	"user_updated":        "an operator account was updated",
	"user_deleted":        "an operator account was deleted",
}

// systemActors are the actors that are not people: the controller's own
// services and the screens' channel labels. The public feed shows any other
// actor (a person's username, including one since deleted) as "operator".
// Listing the non-people rather than looking up the people means a failed
// lookup can never leak a name.
var systemActors = map[string]bool{
	"system": true, "startup": true, "api": true, "camera": true, "schedule": true, "scheduler": true,
	"safety": true, "safety_supervisor": true, "manual_web": true, "manual_touch": true,
}

// publicActor is how an actor is shown to someone not signed in.
func publicActor(actor string) string {
	if actor == "" || systemActors[actor] {
		return actor
	}
	return "operator"
}

func redactAccountEvents(events []storage.Event) {
	for i := range events {
		events[i].DetailsJSON = dropUserDetail(events[i].DetailsJSON)
		if events[i].Actor != nil {
			actor := publicActor(*events[i].Actor)
			events[i].Actor = &actor
		}
		msg, ok := publicAccountEvents[events[i].EventType]
		if !ok {
			continue
		}
		events[i].Message = msg
		events[i].DetailsJSON = nil
		if events[i].Actor != nil {
			actor := "operator"
			events[i].Actor = &actor
		}
	}
}

func (s *Server) handleListRelayActions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to, ok := timeRange(w, q)
	if !ok {
		return
	}
	actions, err := s.Actions.List(from, to, parseIntOr(q.Get("limit"), 100))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if actions == nil {
		actions = []storage.RelayAction{}
	}
	if !signedIn(r) {
		for i := range actions {
			actions[i].RequestedBy = nil
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"relay_actions": actions})
}

// The person who asked for a control action (requested_by on relay actions
// and cycles, the "user" detail on events) is shown to signed-in callers
// only. A visitor gets the record without it: no "operator" stand-in, the
// field is simply absent. The screen label (actor, trigger_type) stays.

// redactCycle drops a cycle's requested_by for a caller not signed in, and
// returns the cycle.
func redactCycle(r *http.Request, c *storage.Cycle) *storage.Cycle {
	if c != nil && !signedIn(r) {
		c.RequestedBy = nil
	}
	return c
}

// dropUserDetail removes the user detail from an event's stored details.
// Details that do not parse as an object are dropped whole rather than
// passed on unchecked.
func dropUserDetail(detailsJSON *string) *string {
	if detailsJSON == nil || !strings.Contains(*detailsJSON, `"`+eventlog.DetailUser+`"`) {
		return detailsJSON
	}
	var details map[string]any
	if err := json.Unmarshal([]byte(*detailsJSON), &details); err != nil {
		return nil
	}
	delete(details, eventlog.DetailUser)
	if len(details) == 0 {
		return nil
	}
	b, err := json.Marshal(details)
	if err != nil {
		return nil
	}
	out := string(b)
	return &out
}

// withoutUser is a copy of an event's live details without the user
// detail; the hub's map is shared between subscribers, so it is not edited.
func withoutUser(details map[string]any) map[string]any {
	if _, ok := details[eventlog.DetailUser]; !ok {
		return details
	}
	out := make(map[string]any, len(details))
	for k, v := range details {
		if k != eventlog.DetailUser {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
