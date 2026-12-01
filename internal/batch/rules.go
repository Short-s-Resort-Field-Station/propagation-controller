package batch

import (
	"strings"
	"time"

	"propagation-controller/internal/fault"
	"propagation-controller/internal/storage"
)

// The rules a batch record and its log follow, apart from HTTP.

// Kinds of refusal, for errors.Is. The message is the reason, written for
// the person at the screen.
var (
	ErrInvalid  = fault.NewKind(fault.Invalid, "invalid batch")
	ErrConflict = fault.NewKind(fault.Conflict, "batch code in use")
)

func invalid(format string, a ...any) error { return fault.Refuse(ErrInvalid, format, a...) }

// Shelves looks a shelf up by zone key; nil, nil when there is none.
type Shelves interface {
	GetByKey(zoneKey string) (*storage.Zone, error)
}

// Codes looks a batch up by its code; nil, nil when there is none.
type Codes interface {
	GetByCode(code string) (*storage.Batch, error)
}

// Fields is an edit to a batch record. A nil field is left as it is.
type Fields struct {
	BatchCode    *string `json:"batch_code"`
	Species      *string `json:"species"`
	SpeciesCode  *string `json:"species_code"`
	Source       *string `json:"source"`
	StartedOn    *string `json:"started_on"`
	Method       *string `json:"method"`
	Container    *string `json:"container"`
	Medium       *string `json:"medium"`
	CountStarted *int    `json:"count_started"`
	CountCurrent *int    `json:"count_current"`
	Status       *string `json:"status"`
	ZoneKey      *string `json:"zone_key"`
	Notes        *string `json:"notes"`
}

// Apply copies the fields present onto b (text trimmed) and checks the
// result: required fields, the vocabularies, dates, counts and that the
// shelf exists. A refused edit is ErrInvalid; a shelf that cannot be read
// is returned as is.
func Apply(b *storage.Batch, f Fields, shelves Shelves) error {
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = strings.TrimSpace(*src)
		}
	}
	set(&b.BatchCode, f.BatchCode)
	set(&b.Species, f.Species)
	set(&b.SpeciesCode, f.SpeciesCode)
	set(&b.Source, f.Source)
	set(&b.StartedOn, f.StartedOn)
	set(&b.Method, f.Method)
	set(&b.Container, f.Container)
	set(&b.Medium, f.Medium)
	set(&b.Status, f.Status)
	set(&b.ZoneKey, f.ZoneKey)
	set(&b.Notes, f.Notes)
	if f.CountStarted != nil {
		b.CountStarted = f.CountStarted
	}
	if f.CountCurrent != nil {
		b.CountCurrent = f.CountCurrent
	}
	switch {
	case b.BatchCode == "":
		return invalid("batch_code is required")
	case b.Species == "":
		return invalid("species is required")
	case !ValidDate(b.StartedOn):
		return invalid("started_on must be a date written YYYY-MM-DD")
	case !Methods[b.Method]:
		return invalid("unknown method %q", b.Method)
	case !Statuses[b.Status]:
		return invalid("unknown status %q", b.Status)
	case b.CountStarted != nil && *b.CountStarted < 0, b.CountCurrent != nil && *b.CountCurrent < 0:
		return invalid("counts cannot be negative")
	}
	return checkShelf(shelves, b.ZoneKey)
}

func checkShelf(shelves Shelves, zoneKey string) error {
	if zoneKey == "" {
		return nil
	}
	z, err := shelves.GetByKey(zoneKey)
	if err != nil {
		return err
	}
	if z == nil {
		return invalid("no shelf %q", zoneKey)
	}
	return nil
}

// CodeFree refuses a batch code another batch already uses (ErrConflict).
func CodeFree(codes Codes, code string) error {
	dup, err := codes.GetByCode(code)
	if err != nil {
		return err
	}
	if dup != nil {
		return fault.Refuse(ErrConflict, "batch code %q is already in use", code)
	}
	return nil
}

// New is a batch started today unless the fields say otherwise, with its
// current count defaulting to the count started.
func New(f Fields, shelves Shelves, today time.Time) (storage.Batch, error) {
	b := storage.Batch{Status: "active", StartedOn: today.Format(DateLayout)}
	if err := Apply(&b, f, shelves); err != nil {
		return b, err
	}
	if b.CountCurrent == nil {
		b.CountCurrent = b.CountStarted
	}
	return b, nil
}

// Opening is a new batch's first log line: it dates the batch and records
// where it started.
func Opening(b storage.Batch, actor string) []storage.BatchLogEntry {
	return []storage.BatchLogEntry{{OccurredOn: b.StartedOn, Event: "started", Count: b.CountStarted,
		ZoneKey: b.ZoneKey, Actor: actor}}
}

// MoveLines is the history an edit adds: a change of shelf is logged as
// "moved", dated today.
func MoveLines(before, after storage.Batch, actor string, today time.Time) []storage.BatchLogEntry {
	if after.ZoneKey == before.ZoneKey {
		return nil
	}
	return []storage.BatchLogEntry{{OccurredOn: today.Format(DateLayout), Event: "moved",
		ZoneKey: after.ZoneKey, Actor: actor}}
}

// LogLine is a dated line a person adds to a batch's log. Count is the
// number alive after the event, so the newest count is the batch's count.
// ZoneKey is read for "moved" only: the shelf moved to, "" = off the rack.
type LogLine struct {
	Date    string  `json:"date"`
	Event   string  `json:"event"`
	Count   *int    `json:"count"`
	Note    string  `json:"note"`
	ZoneKey *string `json:"zone_key"`
}

// AddLine checks a log line and applies its effect to b: a count updates
// the current count, "moved" changes the shelf, "planted_out" takes the
// batch off the rack and closes it. It returns the entry to store.
func AddLine(b *storage.Batch, l LogLine, actor string, shelves Shelves, today time.Time) (storage.BatchLogEntry, error) {
	if l.Date == "" {
		l.Date = today.Format(DateLayout)
	}
	l.Note = strings.TrimSpace(l.Note)
	switch {
	case !ValidDate(l.Date):
		return storage.BatchLogEntry{}, invalid("date must be written YYYY-MM-DD")
	case !Events[l.Event]:
		return storage.BatchLogEntry{}, invalid("unknown event %q", l.Event)
	case l.Count != nil && *l.Count < 0:
		return storage.BatchLogEntry{}, invalid("count cannot be negative")
	case l.Event == "note" && l.Note == "":
		return storage.BatchLogEntry{}, invalid("a note needs some text")
	}
	entry := storage.BatchLogEntry{OccurredOn: l.Date, Event: l.Event, Count: l.Count,
		ZoneKey: b.ZoneKey, Note: l.Note, Actor: actor}
	next := *b
	if l.Count != nil {
		next.CountCurrent = l.Count
	}
	switch l.Event {
	case "moved":
		if l.ZoneKey == nil {
			return storage.BatchLogEntry{}, invalid(`a move needs zone_key: the shelf moved to, or "" for off the rack`)
		}
		dest := strings.TrimSpace(*l.ZoneKey)
		if err := checkShelf(shelves, dest); err != nil {
			return storage.BatchLogEntry{}, err
		}
		next.ZoneKey, entry.ZoneKey = dest, dest
	case "planted_out":
		next.Status, next.ZoneKey, entry.ZoneKey = "planted_out", "", ""
	}
	*b = next
	return entry, nil
}
