package eventlog

import "time"

// Event types and detail keys that other packages act on: the push
// notifications read them (notify.Translate), and the public event feed
// redacts some of them. Emitters and readers both use these names, so a
// renamed event cannot silently stop a phone notification.
const (
	EventCycleStarted        = "irrigation_cycle_started"
	EventCycleComplete       = "irrigation_cycle_complete"
	EventCycleSkipped        = "irrigation_cycle_skipped"
	EventCycleFailed         = "irrigation_cycle_failed"
	EventCyclePrefix         = "irrigation_cycle_" // + any other cycle result
	EventMoistureTrigger     = "moisture_trigger"
	EventMoistureBlocked     = "moisture_trigger_blocked"
	EventSafetyLockout       = "safety_lockout"
	EventSafetyLockoutClear  = "safety_lockout_cleared"
	EventDeviceStatusChanged = "device_status_change"
)

// BusSystemEvent is the hub event type every logged event is published as;
// its payload is a SystemEvent.
const BusSystemEvent = "system_event"

// SystemEvent is a logged event as published on the hub and streamed to the
// screens.
type SystemEvent struct {
	Level      string         `json:"level"`
	EventType  string         `json:"event_type"`
	Message    string         `json:"message"`
	Actor      string         `json:"actor"`
	Details    map[string]any `json:"details"`
	OccurredAt time.Time      `json:"occurred_at"`
}

// Detail keys those events carry.
const (
	DetailZone      = "zone"       // zone_key of the shelf
	DetailLockout   = "lockout"    // safety lockout key
	DetailDeviceKey = "device_key" // sensor device
	DetailStatus    = "status"     // device status: online | offline | ...
	// DetailUser is the signed-in person who asked for a control action (a
	// username, or "Rack Console"); the event's actor stays the screen
	// label. The public feed drops it.
	DetailUser = "user"
)

// WithUser adds the person who asked to an event's details and returns
// them. With no person, details come back untouched (nil stays nil).
func WithUser(details map[string]any, person string) map[string]any {
	if person == "" {
		return details
	}
	if details == nil {
		details = map[string]any{}
	}
	details[DetailUser] = person
	return details
}
