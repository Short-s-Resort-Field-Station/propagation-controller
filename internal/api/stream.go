package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"propagation-controller/internal/eventlog"
)

// handleEventStream implements GET /api/v1/events/stream (spec §16, SSE).
// Public read, like every other GET: followers see the unit breathe live.
func (s *Server) handleEventStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	ch, cancel := s.Bus.Subscribe()
	defer cancel()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, ": connected %s\n\n", time.Now().UTC().Format(time.RFC3339))
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	anonymous := !signedIn(r)

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			body := ev.Payload
			if anonymous && ev.Type == eventlog.BusSystemEvent {
				body = s.redactAddonEvent(redactSystemEvent(body))
			}
			payload, err := json.Marshal(body)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, payload)
			flusher.Flush()
		case <-heartbeat.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

// redactSystemEvent is the stream's twin of redactAccountEvents: the public
// feed never names an operator. It returns a copy; the hub's event is shared.
func redactSystemEvent(payload any) any {
	e, ok := payload.(eventlog.SystemEvent)
	if !ok {
		return payload
	}
	e.Actor = publicActor(e.Actor)
	e.Details = withoutUser(e.Details)
	if msg, ok := publicAccountEvents[e.EventType]; ok {
		e.Message, e.Details = msg, nil
		if e.Actor != "" {
			e.Actor = "operator"
		}
	}
	return e
}
