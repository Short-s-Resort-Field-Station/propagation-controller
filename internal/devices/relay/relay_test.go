package relay

import "testing"

// Channels are 1-based, 1..NumChannels.
func TestValidChannel(t *testing.T) {
	for ch, want := range map[int]bool{-1: false, 0: false, 1: true, 4: true, NumChannels: true, NumChannels + 1: false, 100: false} {
		if got := validChannel(ch); got != want {
			t.Errorf("validChannel(%d) = %v, want %v", ch, got, want)
		}
	}
}
