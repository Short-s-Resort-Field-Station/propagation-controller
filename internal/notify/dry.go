package notify

import (
	"context"
	"fmt"
	"time"

	"propagation-controller/internal/storage"
)

// The dry watcher: a push when a shelf falls below its watering band.

// DryTransitions is the pure core of the dry watcher: given which shelves
// were below band last tick, say which just crossed down (push) and update
// the set. A reading older than five minutes is ignored, like the dashboard.
func DryTransitions(flagged map[string]bool, rules []storage.MoistureRule, latest func(string) *storage.StoredReading, now time.Time) []storage.MoistureRule {
	var crossed []storage.MoistureRule
	for _, r := range rules {
		rd := latest(r.SensorKey)
		if rd == nil || now.Sub(rd.ReadAt) > 5*time.Minute || rd.Quality == storage.QualityOutOfMedia {
			continue
		}
		recoverAt := r.TriggerBelow
		if r.RecoveredAbove != nil {
			recoverAt = *r.RecoveredAbove
		}
		switch {
		case rd.Value < r.TriggerBelow && !flagged[r.ZoneKey]:
			flagged[r.ZoneKey] = true
			crossed = append(crossed, r)
		case rd.Value >= recoverAt && flagged[r.ZoneKey]:
			flagged[r.ZoneKey] = false
		}
	}
	return crossed
}

func (s *Service) dryTick(ctx context.Context) {
	s.refreshNames()
	rules, err := s.rules.ListEnabled()
	if err != nil {
		return
	}
	latest := func(key string) *storage.StoredReading {
		rd, err := s.readings.Latest(key)
		if err != nil {
			return nil
		}
		return rd
	}
	s.mu.Lock()
	first := !s.dryInit
	s.dryInit = true
	if !first && s.maintenance != nil && s.maintenance() {
		s.mu.Unlock()
		return // probes may be out of their pots; flags stay as they were
	}
	crossed := DryTransitions(s.dryFlag, rules, latest, time.Now())
	s.mu.Unlock()
	if first {
		return // the first tick only records where each shelf stands
	}
	for _, r := range crossed {
		n, species := s.shelf(r.ZoneKey)
		rd := latest(r.SensorKey)
		if rd == nil {
			continue // the reading vanished between ticks (DB busy); next tick
		}
		body := fmt.Sprintf("%.0f %%VWC, band starts at %.0f %%", rd.Value, r.TriggerBelow)
		if species != "" {
			body = species + " · " + body
		}
		s.Deliver(ctx, "dry-"+r.ZoneKey, Message{Category: CatDry, Title: "Shelf " + n + " dry", Body: body, Tag: "dry-" + r.ZoneKey})
	}
}
