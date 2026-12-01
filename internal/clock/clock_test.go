package clock

import (
	"testing"
	"time"
)

func TestParseHHMM(t *testing.T) {
	if m, err := ParseHHMM("07:45"); err != nil || m != 7*60+45 {
		t.Fatalf("07:45 = %d, %v", m, err)
	}
	for _, bad := range []string{"", "24:00", "07:60", "seven"} {
		if _, err := ParseHHMM(bad); err == nil {
			t.Errorf("%q should not parse", bad)
		}
	}
}

func TestInWindow(t *testing.T) {
	day := func(h, m int) int { return h*60 + m }
	cases := []struct {
		m, start, end int
		want          bool
	}{
		{day(8, 0), day(7, 30), day(17, 5), true},
		{day(7, 30), day(7, 30), day(17, 5), true},
		{day(17, 5), day(7, 30), day(17, 5), false},
		{day(23, 0), day(22, 0), day(6, 0), true}, // wraps midnight
		{day(5, 59), day(22, 0), day(6, 0), true},
		{day(6, 0), day(22, 0), day(6, 0), false},
		{day(12, 0), day(9, 0), day(9, 0), false}, // empty window
	}
	for _, c := range cases {
		if got := InWindow(c.m, c.start, c.end); got != c.want {
			t.Errorf("InWindow(%d, %d, %d) = %v, want %v", c.m, c.start, c.end, got, c.want)
		}
	}
	if MinuteOfDay(time.Date(2026, 11, 30, 13, 30, 0, 0, time.UTC)) != 13*60+30 {
		t.Error("MinuteOfDay")
	}
}

func TestValidateDays(t *testing.T) {
	for _, ok := range [][]string{nil, {}, {"mon"}, {"Tue", "WED", "thu", "fri", "sat", "sun"}} {
		if err := ValidateDays(ok); err != nil {
			t.Errorf("%v rejected: %v", ok, err)
		}
	}
	for _, bad := range [][]string{{"funday"}, {"mon", ""}, {"monday"}} {
		if err := ValidateDays(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestOnDay(t *testing.T) {
	chicago, _ := time.LoadLocation("America/Chicago")
	wed := time.Date(2026, 7, 8, 12, 0, 0, 0, chicago) // a Wednesday
	cases := []struct {
		days []string
		at   time.Time
		want bool
	}{
		{nil, wed, true}, // empty = daily
		{[]string{"wed"}, wed, true},
		{[]string{"WED"}, wed, true},
		{[]string{"mon", "fri"}, wed, false},
		// 23:30 Wednesday in Chicago is Thursday in UTC: the day is t's own.
		{[]string{"wed"}, time.Date(2026, 7, 8, 23, 30, 0, 0, chicago), true},
		{[]string{"wed"}, time.Date(2026, 7, 8, 23, 30, 0, 0, chicago).UTC(), false},
	}
	for _, c := range cases {
		if got := OnDay(c.days, c.at); got != c.want {
			t.Errorf("OnDay(%v, %s) = %v, want %v", c.days, c.at, got, c.want)
		}
	}
}
