package relay

import (
	"context"
	"testing"
)

// A request that was cancelled before it reached the driver must not switch
// a relay on: nothing is written, so nothing can be on without a timer. The
// same cancelled request still switches a relay off.
func TestCancelledRequestSendsNoOnButStillSendsOff(t *testing.T) {
	n, port := newTestDriver("relay off 6\n\r>")
	gone, cancel := context.WithCancel(context.Background())
	cancel()

	if err := n.SetChannel(gone, 7, On); err == nil {
		t.Fatal("pump-on with a cancelled request reported success")
	}
	if len(port.writes) != 0 {
		t.Fatalf("a cancelled pump-on reached the board: %q", port.writes)
	}
	if _, err := n.GetAll(gone); err == nil || len(port.writes) != 0 {
		t.Fatalf("a cancelled read reached the board: %q (err %v)", port.writes, err)
	}
	if err := n.SetChannel(gone, 7, Off); err != nil {
		t.Fatalf("pump-off with a cancelled request failed: %v", err)
	}
	if len(port.writes) != 1 || port.writes[0] != "relay off 6\r" {
		t.Fatalf("writes = %q, want the off command", port.writes)
	}
}
