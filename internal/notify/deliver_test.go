package notify

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"propagation-controller/internal/storage"
)

// TestPrefsGateDelivery, TestGoneSubscriptionIsRemoved and
// TestFlappingIsDeduped (notify_test.go) cover fan-out through the hub.
// These cover SendTo and the failure bookkeeping.

func directService(t *testing.T, fs *fakeSender) (*Service, *storage.PushRepo) {
	t.Helper()
	repo := openRepo(t)
	s := New(Deps{Subs: repo, Log: zerolog.Nop()})
	s.sendFn = fs.fn
	return s, repo
}

func TestSendToIgnoresPrefsAndDefaultsURL(t *testing.T) {
	fs := &fakeSender{}
	s, repo := directService(t, fs)
	sub := storage.PushSubscription{Username: "a", Endpoint: "https://p/1", P256dh: "k", Auth: "a",
		PrefsJSON: `{"watering":false,"dry":false,"reservoir":false,"faults":false,"cameras":false,"summary":false}`}
	if err := repo.Upsert(sub); err != nil {
		t.Fatal(err)
	}
	if err := s.SendTo(context.Background(), sub, Message{Title: "Test", Category: CatWatering}); err != nil {
		t.Fatalf("send test: %v", err)
	}
	if fs.count() != 1 {
		t.Fatal("the test push did not go out to a device with every switch off")
	}
	fs.mu.Lock()
	url := fs.sent[0].URL
	fs.mu.Unlock()
	if url != "/propagate/" {
		t.Errorf("url = %q, want the dashboard", url)
	}
}

func TestSendToReportsRejectionAndCountsFailure(t *testing.T) {
	fs := &fakeSender{codes: map[string]int{"https://p/bad": 500}}
	s, repo := directService(t, fs)
	sub := storage.PushSubscription{Username: "a", Endpoint: "https://p/bad", P256dh: "k", Auth: "a", PrefsJSON: `{}`}
	if err := repo.Upsert(sub); err != nil {
		t.Fatal(err)
	}
	if err := s.SendTo(context.Background(), sub, Message{Title: "Test"}); err == nil {
		t.Fatal("a 500 from the push service reported success")
	}
	got, err := repo.GetByEndpoint(sub.Endpoint)
	if err != nil || got == nil {
		t.Fatalf("subscription gone after a 500: %v", err)
	}
	if got.Failures != 1 {
		t.Errorf("failures = %d, want 1", got.Failures)
	}
}

func TestDeliverWithoutSubscriptionRepoStillDedupes(t *testing.T) {
	s := New(Deps{Log: zerolog.Nop()})
	s.Deliver(context.Background(), "k", Message{Title: "x"})
	s.mu.Lock()
	_, recorded := s.lastSent["k"]
	s.mu.Unlock()
	if !recorded {
		t.Error("dedupe key not recorded")
	}
}

func TestDeliverAgainAfterWindow(t *testing.T) {
	fs := &fakeSender{}
	s, repo := directService(t, fs)
	s.window = time.Millisecond
	if err := repo.Upsert(storage.PushSubscription{Username: "a", Endpoint: "https://p/1", P256dh: "k", Auth: "a", PrefsJSON: `{}`}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s.Deliver(ctx, "k", Message{Title: "one", Category: CatWatering})
	fs.wait(t, 1)
	time.Sleep(5 * time.Millisecond)
	s.Deliver(ctx, "k", Message{Title: "two", Category: CatWatering})
	fs.wait(t, 2)
}
