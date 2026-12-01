package batch

import (
	"errors"
	"testing"
	"time"

	"propagation-controller/internal/storage"
)

type shelves map[string]bool

func (s shelves) GetByKey(k string) (*storage.Zone, error) {
	if k == "broken" {
		return nil, errors.New("disk I/O error")
	}
	if s[k] {
		return &storage.Zone{ZoneKey: k}, nil
	}
	return nil, nil
}

func str(v string) *string { return &v }
func num(n int) *int       { return &n }

func TestNewAndApply(t *testing.T) {
	today := time.Date(2026, 12, 1, 9, 0, 0, 0, time.Local)
	sh := shelves{"zone_1": true}
	b, err := New(Fields{BatchCode: str(" M-07 "), Species: str("Agarita"), CountStarted: num(24), ZoneKey: str("zone_1")}, sh, today)
	if err != nil || b.BatchCode != "M-07" || b.StartedOn != "2026-12-01" || *b.CountCurrent != 24 || b.Status != "active" {
		t.Fatalf("new batch: %+v %v", b, err)
	}
	if o := Opening(b, "grower"); len(o) != 1 || o[0].Event != "started" || o[0].ZoneKey != "zone_1" || *o[0].Count != 24 {
		t.Fatalf("opening line: %+v", o)
	}
	for name, f := range map[string]Fields{
		"no code":       {Species: str("x")},
		"bad date":      {BatchCode: str("A"), Species: str("x"), StartedOn: str("12/01/2026")},
		"bad method":    {BatchCode: str("A"), Species: str("x"), Method: str("magic")},
		"negative":      {BatchCode: str("A"), Species: str("x"), CountStarted: num(-1)},
		"unknown shelf": {BatchCode: str("A"), Species: str("x"), ZoneKey: str("zone_9")},
	} {
		if _, err := New(f, sh, today); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	if _, err := New(Fields{BatchCode: str("A"), Species: str("x"), ZoneKey: str("broken")}, sh, today); err == nil || errors.Is(err, ErrInvalid) {
		t.Errorf("a shelf that cannot be read is an error, not a bad request: %v", err)
	}
	after := b
	after.ZoneKey = "zone_2"
	if m := MoveLines(b, after, "grower", today); len(m) != 1 || m[0].Event != "moved" || m[0].ZoneKey != "zone_2" {
		t.Errorf("move lines: %+v", m)
	}
	if m := MoveLines(b, b, "grower", today); m != nil {
		t.Errorf("no move, no line: %+v", m)
	}
}

func TestAddLine(t *testing.T) {
	today := time.Date(2026, 12, 1, 9, 0, 0, 0, time.Local)
	sh := shelves{"zone_1": true, "zone_2": true}
	b := storage.Batch{BatchCode: "M-07", ZoneKey: "zone_1", Status: "active", CountCurrent: num(24)}

	e, err := AddLine(&b, LogLine{Event: "counted", Count: num(20)}, "grower", sh, today)
	if err != nil || e.OccurredOn != "2026-12-01" || *b.CountCurrent != 20 || e.ZoneKey != "zone_1" {
		t.Fatalf("counted: %+v %+v %v", e, b, err)
	}
	if _, err := AddLine(&b, LogLine{Event: "moved", ZoneKey: str("zone_9")}, "grower", sh, today); !errors.Is(err, ErrInvalid) {
		t.Fatalf("move to an unknown shelf: %v", err)
	}
	if b.ZoneKey != "zone_1" {
		t.Fatal("a refused line must not change the batch")
	}
	if e, err := AddLine(&b, LogLine{Event: "moved", ZoneKey: str("zone_2")}, "grower", sh, today); err != nil || b.ZoneKey != "zone_2" || e.ZoneKey != "zone_2" {
		t.Fatalf("moved: %+v %v", e, err)
	}
	if _, err := AddLine(&b, LogLine{Event: "note"}, "grower", sh, today); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty note: %v", err)
	}
	if e, err := AddLine(&b, LogLine{Event: "planted_out", Date: "2026-11-30"}, "grower", sh, today); err != nil || b.Status != "planted_out" || b.ZoneKey != "" || e.OccurredOn != "2026-11-30" {
		t.Fatalf("planted out: %+v %+v %v", e, b, err)
	}
}

type codes map[string]bool

func (c codes) GetByCode(code string) (*storage.Batch, error) {
	if c[code] {
		return &storage.Batch{BatchCode: code}, nil
	}
	return nil, nil
}

func TestCodeFree(t *testing.T) {
	if err := CodeFree(codes{"M-07": true}, "M-07"); !errors.Is(err, ErrConflict) {
		t.Errorf("taken code: %v", err)
	}
	if err := CodeFree(codes{}, "M-08"); err != nil {
		t.Errorf("free code: %v", err)
	}
}
