// Package eventlog is the unit's durable event log: the system_events rows
// the dashboard and phone notifications read. The process logger is in
// internal/logging.
package eventlog

import (
	"encoding/json"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/bus"
	"propagation-controller/internal/storage"
)

// Logger writes durable system_events rows and mirrors them to the process
// log, so every operational event is visible in both places. With a hub,
// events also stream live over SSE (nil in tests and tools).
type Logger struct {
	zl   zerolog.Logger
	repo *storage.EventRepo
	hub  *bus.Hub
}

func New(zl zerolog.Logger, repo *storage.EventRepo, hub *bus.Hub) *Logger {
	return &Logger{zl: zl, repo: repo, hub: hub}
}

func (l *Logger) Info(eventType, message, actor string, details map[string]any) {
	l.log(zerolog.InfoLevel, "info", eventType, message, actor, details)
}

func (l *Logger) Warn(eventType, message, actor string, details map[string]any) {
	l.log(zerolog.WarnLevel, "warning", eventType, message, actor, details)
}

func (l *Logger) Error(eventType, message, actor string, details map[string]any) {
	l.log(zerolog.ErrorLevel, "error", eventType, message, actor, details)
}

func (l *Logger) log(zlvl zerolog.Level, level, eventType, message, actor string, details map[string]any) {
	_, _ = l.write(zlvl, level, eventType, message, actor, details)
}

// Record writes one event like Info, Warn and Error do (row, live stream,
// process log) and returns the stored row's id. level is "info", "warning"
// or "error". The error is the row's: the event is still published and
// mirrored when it could not be stored.
func (l *Logger) Record(level, eventType, message, actor string, details map[string]any) (int64, error) {
	zlvl := zerolog.InfoLevel
	switch level {
	case "warning":
		zlvl = zerolog.WarnLevel
	case "error":
		zlvl = zerolog.ErrorLevel
	}
	return l.write(zlvl, level, eventType, message, actor, details)
}

func (l *Logger) write(zlvl zerolog.Level, level, eventType, message, actor string, details map[string]any) (int64, error) {
	var detailsJSON *string
	if len(details) > 0 {
		if b, err := json.Marshal(details); err == nil {
			s := string(b)
			detailsJSON = &s
		}
	}
	var actorPtr *string
	if actor != "" {
		actorPtr = &actor
	}
	id, err := l.repo.InsertID(level, eventType, message, detailsJSON, actorPtr)
	if err != nil {
		l.zl.Error().Err(err).Str("event_type", eventType).Msg("failed to persist system event")
	}
	l.hub.Publish(BusSystemEvent, SystemEvent{
		Level: level, EventType: eventType, Message: message,
		Actor: actor, Details: details, OccurredAt: time.Now().UTC(),
	})
	ev := l.zl.WithLevel(zlvl).Str("event_type", eventType)
	if actor != "" {
		ev = ev.Str("actor", actor)
	}
	if detailsJSON != nil {
		ev = ev.RawJSON("details", []byte(*detailsJSON))
	}
	ev.Msg(message)
	return id, err
}
