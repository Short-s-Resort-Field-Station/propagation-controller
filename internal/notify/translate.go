package notify

import (
	"fmt"
	"strings"

	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/irrigation"
	"propagation-controller/internal/safety"
)

// Turning system events into phone notifications.

func (s *Service) refreshNames() {
	if s.zones == nil {
		return
	}
	zs, err := s.zones.List()
	if err != nil {
		return
	}
	names := map[string]zoneInfo{}
	for _, z := range zs {
		cfg, err := irrigation.ConfigOf(&z)
		if err != nil {
			s.log.Warn().Err(err).Msg("notify: zone config unreadable")
		}
		// The first two species, then a count: a notification has no room
		// for a list.
		var sp string
		if list := cfg.SpeciesList; len(list) > 0 {
			sp = list[0].Name
			if len(list) > 1 {
				sp += " · " + list[1].Name
			}
			if more := len(list) - 2; more > 0 {
				sp = fmt.Sprintf("%s +%d", sp, more)
			}
		}
		if sp == "" {
			sp = z.Name
		}
		names[z.ZoneKey] = zoneInfo{N: shelfNumber(z.ZoneKey), Species: sp}
	}
	s.mu.Lock()
	s.names = names
	s.mu.Unlock()
}

func shelfNumber(zoneKey string) string {
	if i := strings.LastIndex(zoneKey, "_"); i >= 0 && i+1 < len(zoneKey) {
		return zoneKey[i+1:]
	}
	return zoneKey
}

func (s *Service) shelf(zoneKey string) (number, species string) {
	s.mu.Lock()
	zi, ok := s.names[zoneKey]
	s.mu.Unlock()
	if !ok {
		return shelfNumber(zoneKey), ""
	}
	return zi.N, zi.Species
}

// Translate maps a system_event payload to a push, or reports it is not one
// we send. The dedupe key keeps a flapping condition to one push per window.
func (s *Service) Translate(e eventlog.SystemEvent) (msg Message, dedupeKey string, ok bool) {
	eventType, details, text := e.EventType, e.Details, e.Message
	zoneKey, _ := details[eventlog.DetailZone].(string)
	n, species := s.shelf(zoneKey)
	with := func(body string) string {
		if species != "" {
			return species + " · " + body
		}
		return body
	}

	switch {
	case eventType == eventlog.EventCycleStarted:
		return Message{Category: CatWatering, Title: "Shelf " + n + " watering", Body: with("soak started"), Tag: "water-" + zoneKey}, "start-" + zoneKey + "-" + text, true
	case eventType == eventlog.EventCycleComplete:
		return Message{Category: CatWatering, Title: "Shelf " + n + " watered", Body: with("cycle complete, tray draining back"), Tag: "water-" + zoneKey}, "done-" + zoneKey + "-" + text, true
	case eventType == eventlog.EventCycleSkipped:
		return Message{Category: CatWatering, Title: "Shelf " + n + " watering skipped", Body: text, Tag: "water-" + zoneKey}, "skip-" + zoneKey, true
	case eventType == eventlog.EventCycleFailed:
		return Message{Category: CatWatering, Title: "Shelf " + n + " watering failed", Body: text, Tag: "water-" + zoneKey, Urgent: true}, "fail-" + zoneKey, true
	case strings.HasPrefix(eventType, eventlog.EventCyclePrefix):
		result := strings.TrimPrefix(eventType, eventlog.EventCyclePrefix)
		return Message{Category: CatWatering, Title: "Shelf " + n + " watering " + result, Body: text, Tag: "water-" + zoneKey}, result + "-" + zoneKey, true
	case eventType == eventlog.EventMoistureTrigger:
		return Message{Category: CatWatering, Title: "Shelf " + n + " below band · watering", Body: with(text), Tag: "dry-" + zoneKey}, "trigger-" + zoneKey, true
	case eventType == eventlog.EventMoistureBlocked:
		return Message{Category: CatDry, Title: "Shelf " + n + " below band · not watering", Body: with(text), Tag: "dry-" + zoneKey}, "blocked-" + zoneKey, true
	case eventType == eventlog.EventSafetyLockout || eventType == eventlog.EventSafetyLockoutClear:
		lockout, _ := details[eventlog.DetailLockout].(string)
		cleared := eventType == eventlog.EventSafetyLockoutClear
		switch lockout {
		case safety.LockoutReservoirLow:
			if cleared {
				return Message{Category: CatReservoir, Title: "Reservoir refilled", Body: "Level is back above the cutoff; watering can resume.", Tag: "reservoir"}, "reservoir_low_cleared", true
			}
			return Message{Category: CatReservoir, Title: "Reservoir empty", Body: "Pump locked out: " + text + ". Refill the reservoir.", Tag: "reservoir", Urgent: true}, "reservoir_low", true
		case safety.LockoutPumpNoFlow:
			if cleared {
				return Message{Category: CatReservoir, Title: "Pump lockout reset", Body: "The no-flow lockout was cleared; watering can resume.", Tag: "pump"}, "pump_no_flow_cleared", true
			}
			return Message{Category: CatReservoir, Title: "Pump not moving water", Body: "Pump shut off and locked out: " + text + ". Check the pump and the line, then reset.", Tag: "pump", Urgent: true}, "pump_no_flow", true
		case safety.LockoutReservoirOffline:
			if cleared {
				return Message{Category: CatReservoir, Title: "Reservoir sensor back", Body: "The level sensor is reporting again; watering can resume.", Tag: "reservoir"}, "reservoir_offline_cleared", true
			}
			return Message{Category: CatReservoir, Title: "Reservoir sensor offline", Body: "Pump locked out: " + text + ". Check the level sensor.", Tag: "reservoir", Urgent: true}, "reservoir_offline", true
		}
	case eventType == eventlog.EventDeviceStatusChanged:
		dev, _ := details[eventlog.DetailDeviceKey].(string)
		status, _ := details[eventlog.DetailStatus].(string)
		if status == "offline" {
			return Message{Category: CatFaults, Title: "Sensor offline", Body: text, Tag: "dev-" + dev, Urgent: true}, "dev-off-" + dev, true
		}
		return Message{Category: CatFaults, Title: "Sensor back online", Body: text, Tag: "dev-" + dev}, "dev-on-" + dev, true
	}
	return Message{}, "", false
}
