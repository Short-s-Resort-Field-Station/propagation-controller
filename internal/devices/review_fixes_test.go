package devices

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"propagation-controller/internal/devices/relay"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/storage"

	"github.com/rs/zerolog"
)

// lostReply is a board that carries out an "on" and then loses the reply:
// the relay is on, and the command reports failure.
type lostReply struct {
	*relay.Mock
	mu   sync.Mutex
	lose bool
}

func (l *lostReply) SetChannel(ctx context.Context, channel int, state relay.State) error {
	err := l.Mock.SetChannel(ctx, channel, state)
	l.mu.Lock()
	defer l.mu.Unlock()
	if err == nil && state == relay.On && l.lose {
		l.lose = false
		return errors.New("timeout waiting for response")
	}
	return err
}

// An "on" that fails after the board acted leaves a relay on with no timer.
// The manager follows it with an "off".
func TestFailedOnIsFollowedByOff(t *testing.T) {
	old := failedOnRetryEvery
	failedOnRetryEvery = 30 * time.Millisecond
	t.Cleanup(func() { failedOnRetryEvery = old })

	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := storage.Migrate(db); err != nil {
		t.Fatal(err)
	}
	board := &lostReply{Mock: relay.NewMock()}
	actions := storage.NewRelayActionRepo(db)
	mgr := NewManager(Deps{Controller: board, Driver: "mock", Actions: actions, Devices: storage.NewDeviceRepo(db),
		Events: eventlog.New(zerolog.Nop(), storage.NewEventRepo(db), nil), Simulation: true})
	if err := mgr.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	board.mu.Lock()
	board.lose = true
	board.mu.Unlock()
	if _, err := mgr.SetRelay(ctx, 2, relay.On, "manual_web", "valve for 60s", 60); err == nil {
		t.Fatal("the lost reply was not reported as a failure")
	}
	if info, _ := mgr.GetRelay(ctx, 2); info.State != relay.On {
		t.Fatalf("fixture: the board should have switched on, got %v", info.State)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if info, _ := mgr.GetRelay(ctx, 2); info.State == relay.Off {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("a relay left on by a failed on-command was never switched off")
}

// A timeout that has been replaced by a newer command does nothing when it fires.
func TestStaleTimeoutDoesNotSwitchOffANewerCommand(t *testing.T) {
	mgr, _ := newTestManager(t)
	ctx := context.Background()
	if _, err := mgr.SetRelay(ctx, 2, relay.On, "manual_web", "first", 60); err != nil {
		t.Fatal(err)
	}
	mgr.mu.Lock()
	stale := mgr.timers[2]
	mgr.mu.Unlock()
	if _, err := mgr.SetRelay(ctx, 2, relay.On, "manual_web", "second", 60); err != nil {
		t.Fatal(err)
	}
	mgr.expireTimeout(2, 60, stale) // the old timer firing late
	if info, _ := mgr.GetRelay(ctx, 2); info.State != relay.On {
		t.Fatal("an old timeout switched off a relay that had just been turned on again")
	}
}
