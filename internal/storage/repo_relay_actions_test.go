package storage

import (
	"testing"
	"time"
)

func strp(s string) *string { return &s }

func TestRelayActionRoundTrip(t *testing.T) {
	r := NewRelayActionRepo(openTestDB(t))
	before := time.Now().Add(-time.Second)
	full := RelayAction{RelayChannel: 2, DeviceKey: strp("valve_zone_1"), PreviousState: strp("off"), RequestedState: "on",
		ActualState: strp("on"), Actor: "scheduler", Reason: strp("moisture"), Success: true}
	failed := RelayAction{RelayChannel: 9, RequestedState: "on", Actor: "api", Success: false, ErrorMessage: strp("out of range")}
	if err := r.Insert(full); err != nil {
		t.Fatal(err)
	}
	if err := r.Insert(failed); err != nil {
		t.Fatal(err)
	}
	got, err := r.List(nil, nil, 0)
	if err != nil || len(got) != 2 {
		t.Fatalf("list = %+v (%v)", got, err)
	}
	f, ok := got[0], got[1] // newest first
	if f.RelayChannel != 9 || f.Success || f.ErrorMessage == nil || *f.ErrorMessage != "out of range" ||
		f.DeviceKey != nil || f.PreviousState != nil || f.ActualState != nil || f.Reason != nil {
		t.Errorf("failed action = %+v", f)
	}
	if ok.RelayChannel != 2 || !ok.Success || *ok.DeviceKey != "valve_zone_1" || *ok.PreviousState != "off" ||
		ok.RequestedState != "on" || *ok.ActualState != "on" || ok.Actor != "scheduler" || *ok.Reason != "moisture" || ok.ErrorMessage != nil {
		t.Errorf("ok action = %+v", ok)
	}
	if ok.OccurredAt.Before(before) || ok.OccurredAt.After(time.Now().Add(time.Second)) {
		t.Errorf("occurred_at = %v, want about now", ok.OccurredAt)
	}
}

func TestRelayActionListWindowOrderAndLimit(t *testing.T) {
	db := openTestDB(t)
	r := NewRelayActionRepo(db)
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for i := 1; i <= 4; i++ {
		if err := r.Insert(RelayAction{RelayChannel: i, RequestedState: "on", Actor: "t", Success: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE relay_actions SET occurred_at = ? WHERE id = ?`, base.Add(time.Duration(i)*time.Hour), i); err != nil {
			t.Fatal(err)
		}
	}
	chans := func(from, to *time.Time, limit int) []int {
		got, err := r.List(from, to, limit)
		if err != nil {
			t.Fatal(err)
		}
		var out []int
		for _, a := range got {
			out = append(out, a.RelayChannel)
		}
		return out
	}
	eq := func(a, b []int) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}
	if got := chans(nil, nil, 0); !eq(got, []int{4, 3, 2, 1}) {
		t.Errorf("all = %v, want newest first", got)
	}
	from, to := base.Add(2*time.Hour), base.Add(3*time.Hour)
	if got := chans(&from, &to, 0); !eq(got, []int{3, 2}) {
		t.Errorf("window (inclusive) = %v", got)
	}
	if got := chans(nil, nil, 1); !eq(got, []int{4}) {
		t.Errorf("limit 1 = %v", got)
	}
	if got := chans(nil, nil, 501); len(got) != 4 {
		t.Errorf("limit over max = %v", got)
	}
}
