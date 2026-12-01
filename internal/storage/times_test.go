package storage

import (
	"testing"
	"time"
)

func TestTimeTextIsUTCToTheSecond(t *testing.T) {
	at := time.Date(2026, 11, 28, 9, 30, 15, 999999999, time.FixedZone("CST", -6*3600))
	if got := timeText(at); got != "2026-11-28T15:30:15Z" {
		t.Errorf("timeText = %q", got)
	}
}

func TestParseTimeRoundTrip(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	got, err := parseTime(timeText(at))
	if err != nil || !got.Equal(at) {
		t.Fatalf("round trip: %v %v", got, err)
	}
	// Rows written with milliseconds by an older column default still read.
	if _, err := parseTime("2026-11-15T10:00:00.250Z"); err != nil {
		t.Errorf("fractional seconds rejected: %v", err)
	}
	// The driver's format for the original tables is not this convention.
	if _, err := parseTime("2026-07-06 10:05:00 +0000 UTC"); err == nil {
		t.Error("driver-format time parsed as RFC 3339")
	}
}

func TestParseTimeOpt(t *testing.T) {
	if got, err := parseTimeOpt(""); got != nil || err != nil {
		t.Errorf("empty = %v, %v; want nil, nil", got, err)
	}
	got, err := parseTimeOpt("2026-11-28T15:30:15Z")
	if err != nil || got == nil || got.Hour() != 15 {
		t.Errorf("set = %v, %v", got, err)
	}
	if got, err := parseTimeOpt("yesterday"); got != nil || err == nil {
		t.Errorf("garbage = %v, %v; want an error", got, err)
	}
}
