package notify

import (
	"context"
	"fmt"
	"strings"
	"time"

	"propagation-controller/internal/storage"
)

// Weekly summary: one short message on Monday morning saying how
// last week went, so a normal week does not need the dashboard opened.

// CatSummary is the switch for it on each phone; on by default.
const CatSummary = "summary"

// WeeklyShelf is one shelf's week as measured by the rack.
type WeeklyShelf struct {
	Name      string // "Shelf 2"
	Batch     string // batch code on the shelf now, "" if none recorded
	Waterings int
	Low, High *float64 // moisture range in percent; nil = no readings
}

const weekLayout = "2006-01-02"

// WeekDue reports whether the summary for the week before `now` should go
// out: it is Monday 08:00 or later in the current week and that week has not
// been sent. A box that was off on Monday morning sends when it comes back.
// from/to bound the week being summarised, Monday to Monday.
func WeekDue(now time.Time, lastSent string) (key string, from, to time.Time, due bool) {
	back := (int(now.Weekday()) + 6) % 7 // days since Monday
	monday := time.Date(now.Year(), now.Month(), now.Day()-back, 0, 0, 0, 0, now.Location())
	key = monday.Format(weekLayout)
	from, to = monday.AddDate(0, 0, -7), monday
	due = key != lastSent && !now.Before(monday.Add(8*time.Hour))
	return
}

// WeeklyText writes the message body. ok is false when the rack measured
// nothing all week (a new unit), in which case nothing is sent.
func WeeklyText(shelves []WeeklyShelf) (body string, ok bool) {
	var parts []string
	for _, s := range shelves {
		if s.Waterings == 0 && s.Low == nil && s.High == nil {
			continue
		}
		p := s.Name
		if s.Batch != "" {
			p += " (" + s.Batch + ")"
		}
		w := "waterings"
		if s.Waterings == 1 {
			w = "watering"
		}
		p += fmt.Sprintf(": %d %s", s.Waterings, w)
		if s.Low != nil && s.High != nil {
			p += fmt.Sprintf(", moisture %.0f–%.0f%%", *s.Low, *s.High)
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, ". ") + ".", true
}

// WeeklySource is what the weekly summary reads: the batches on each shelf
// and what the rack measured there.
type WeeklySource interface {
	List() ([]storage.Batch, error)
	Conditions(zoneKey string, from, to time.Time) (storage.ShelfConditions, error)
}

// SentWeekStore keeps the week last summarised, across restarts.
type SentWeekStore interface {
	GetString(key string) (string, error)
	SetString(key, value string) error
}

const weeklySentKey = "weekly_summary_sent"

// weeklyShelves reads one week for every shelf: its newest batch and the
// waterings and moisture range measured there.
func (s *Service) weeklyShelves(batches WeeklySource, from, to time.Time) ([]WeeklyShelf, error) {
	zones, err := s.zones.List()
	if err != nil {
		return nil, err
	}
	onShelf := map[string]string{}
	if list, err := batches.List(); err == nil {
		for _, b := range list {
			if b.ZoneKey != "" && onShelf[b.ZoneKey] == "" {
				onShelf[b.ZoneKey] = b.BatchCode
			}
		}
	}
	var out []WeeklyShelf
	for _, z := range zones {
		c, err := batches.Conditions(z.ZoneKey, from, to)
		if err != nil {
			return nil, err
		}
		out = append(out, WeeklyShelf{Name: z.Name, Batch: onShelf[z.ZoneKey],
			Waterings: c.Waterings, Low: c.MoistureLow, High: c.MoistureHigh})
	}
	return out, nil
}

// StartWeekly checks every ten minutes whether the weekly summary is due and
// sends it once; the sent week is kept in settings across restarts.
func (s *Service) StartWeekly(ctx context.Context, batches WeeklySource, sent SentWeekStore) {
	check := func() {
		last, err := sent.GetString(weeklySentKey)
		if err != nil {
			s.log.Warn().Err(err).Msg("weekly summary: could not read the last sent week")
			return
		}
		key, from, to, due := WeekDue(time.Now(), last)
		if !due {
			return
		}
		shelves, err := s.weeklyShelves(batches, from, to)
		if err != nil {
			s.log.Warn().Err(err).Msg("weekly summary: could not read the week")
			return // try again next tick
		}
		if err := sent.SetString(weeklySentKey, key); err != nil {
			s.log.Warn().Err(err).Msg("weekly summary: could not record the sent week")
		}
		body, ok := WeeklyText(shelves)
		if !ok {
			return
		}
		s.Deliver(ctx, "weekly:"+key, Message{Category: CatSummary,
			Title: "Last week on the rack", Body: body})
	}
	go func() {
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		check()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				check()
			}
		}
	}()
}
