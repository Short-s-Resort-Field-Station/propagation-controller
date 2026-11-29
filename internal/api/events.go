package api

import (
	"net/http"
	"strconv"
	"time"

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
	if filter.From, ok = parseTimeParam(w, q.Get("from"), "from"); !ok {
		return
	}
	if filter.To, ok = parseTimeParam(w, q.Get("to"), "to"); !ok {
		return
	}
	events, err := s.events.List(filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if events == nil {
		events = []storage.Event{}
	}
	if currentUser(r) == nil {
		redactAccountEvents(events)
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

// Account events name operators. The public page is read-only for anyone
// not signed in, and "who runs this unit" is not part of what it shows
// (Austin, 2026-11-13: no names on the public-facing site) — so an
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

// What the shelf cameras find (counts, losses, green cover) is for signed-in
// people only (Austin, 2026-11-28: "Only someone logged in should be able to
// see the AI insights"). Visitors see that a camera flagged something, not
// what. The actor ("camera") is not a person, so it stays.
var publicInsightEvents = map[string]string{
	"vision_alert":         "a shelf camera flagged something; sign in to see it",
	"vision_alert_cleared": "a shelf camera alert cleared",
}

func redactAccountEvents(events []storage.Event) {
	for i := range events {
		if msg, ok := publicInsightEvents[events[i].EventType]; ok {
			events[i].Message = msg
			events[i].DetailsJSON = nil
			continue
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
	from, ok := parseTimeParam(w, q.Get("from"), "from")
	if !ok {
		return
	}
	to, ok := parseTimeParam(w, q.Get("to"), "to")
	if !ok {
		return
	}
	actions, err := s.actions.List(from, to, parseIntOr(q.Get("limit"), 100))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if actions == nil {
		actions = []storage.RelayAction{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"relay_actions": actions})
}

func parseTimeParam(w http.ResponseWriter, value, name string) (*time.Time, bool) {
	if value == "" {
		return nil, true
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		writeError(w, http.StatusBadRequest, name+" must be RFC3339 (e.g. 2026-07-05T12:00:00Z)")
		return nil, false
	}
	return &t, true
}

func parseIntOr(value string, fallback int) int {
	if value == "" {
		return fallback
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return n
}
