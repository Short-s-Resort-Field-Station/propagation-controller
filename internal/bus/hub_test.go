package bus

import (
	"testing"
	"time"
)

func TestPubSub(t *testing.T) {
	h := New()
	ch, cancel := h.Subscribe()
	defer cancel()

	h.Publish("sensor_reading", map[string]int{"v": 1})
	ev := <-ch
	if ev.Type != "sensor_reading" {
		t.Errorf("type = %q", ev.Type)
	}
	if p, ok := ev.Payload.(map[string]int); !ok || p["v"] != 1 {
		t.Errorf("payload = %#v", ev.Payload)
	}
}

func TestEverySubscriberGetsEachEventInOrder(t *testing.T) {
	h := New()
	a, cancelA := h.Subscribe()
	defer cancelA()
	b, cancelB := h.Subscribe()
	defer cancelB()
	for i := 0; i < 3; i++ {
		h.Publish("tick", i)
	}
	for _, ch := range []<-chan Event{a, b} {
		for i := 0; i < 3; i++ {
			if ev := <-ch; ev.Payload != i {
				t.Fatalf("event %d payload = %v", i, ev.Payload)
			}
		}
	}
}

func TestSlowSubscriberDoesNotBlock(t *testing.T) {
	h := New()
	slow, cancelSlow := h.Subscribe() // never drained
	defer cancelSlow()
	fast, cancelFast := h.Subscribe()
	defer cancelFast()
	// The fast subscriber acknowledges each event before the next is
	// published. Publish never blocks, so without the pacing a busy
	// machine can fill the fast buffer too, drop events, and hang the test
	// waiting for a 1000th event that was never kept.
	ack := make(chan int)
	go func() {
		for ev := range fast {
			ack <- ev.Payload.(int)
		}
	}()
	for i := 0; i < 1000; i++ { // far beyond the 64 buffer
		h.Publish("x", i)
		select {
		case got := <-ack:
			if got != i {
				t.Fatalf("fast subscriber got %d, want %d", got, i)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("fast subscriber never received event %d: the slow one blocked Publish", i)
		}
	}
	if n := len(slow); n != 64 {
		t.Errorf("slow subscriber holds %d events, want its full buffer of 64 (the rest dropped)", n)
	}
}

func TestNilHubIsSafe(t *testing.T) {
	var h *Hub
	h.Publish("x", nil) // must not panic
}

func TestCancelStopsDelivery(t *testing.T) {
	h := New()
	ch, cancel := h.Subscribe()
	other, cancelOther := h.Subscribe()
	defer cancelOther()
	cancel()
	cancel() // double-cancel must be safe
	h.Publish("x", nil)
	if _, open := <-ch; open {
		t.Error("channel should be closed after cancel")
	}
	if ev := <-other; ev.Type != "x" {
		t.Errorf("a remaining subscriber should still get events, got %+v", ev)
	}
}
