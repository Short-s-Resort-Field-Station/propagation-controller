package irrigation

import (
	"fmt"
	"time"

	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/storage"
)

// Post-drain purge: after a flood drains, the same valve re-opens (pump off)
// to clear what trickles down from the pots.

// PendingPurge is a post-drain valve re-open the engine has armed but not yet
// queued (status view).
type PendingPurge struct {
	ZoneKey string    `json:"zone_key"`
	DueAt   time.Time `json:"due_at"`
	Seconds int       `json:"seconds"`
}

type pendingPurge struct {
	timer *time.Timer
	due   time.Time
	secs  int
}

// schedulePurge arms the post-drain purge for a shelf (see ZoneConfig): after
// the delay the same valve re-opens, pump off, through the normal queue. A
// flood on the shelf before then replaces the pending purge with its own.
func (e *Engine) schedulePurge(zone *storage.Zone, zcfg ZoneConfig) {
	if zcfg.PurgeSeconds <= 0 {
		return
	}
	secs := min(zcfg.PurgeSeconds, MaxPurgeSeconds)
	delay := time.Duration(min(max(zcfg.PurgeDelaySeconds, 0), MaxPurgeDelaySeconds)) * time.Second
	zk := zone.ZoneKey
	e.mu.Lock()
	if e.purges == nil {
		e.purges = map[string]*pendingPurge{}
	}
	if old := e.purges[zk]; old != nil {
		old.timer.Stop()
	}
	ctx := e.rootCtx
	p := &pendingPurge{due: time.Now().UTC().Add(delay), secs: secs}
	p.timer = time.AfterFunc(delay, func() {
		e.mu.Lock()
		// A purge scheduled after this one replaced it; that one owns the
		// map entry, and this timer was stopped too late to not fire.
		if e.purges[zk] != p {
			e.mu.Unlock()
			return
		}
		delete(e.purges, zk)
		e.mu.Unlock()
		if ctx != nil && ctx.Err() != nil {
			return
		}
		if _, err := e.Enqueue(Request{ZoneKey: zk, DurationSeconds: secs, DrainOnly: true,
			TriggerType: storage.TriggerSystem, TriggerSource: storage.SourcePurge, Reason: "post-drain purge"}); err != nil {
			e.events.Warn("irrigation_purge_skipped",
				fmt.Sprintf("zone %s post-drain purge skipped: %v", zk, err), "system", map[string]any{eventlog.DetailZone: zk})
		}
	})
	e.purges[zk] = p
	e.mu.Unlock()
	e.events.Info("irrigation_purge_scheduled",
		fmt.Sprintf("zone %s valve re-opens for %ds in %s to clear trickle-down", zk, secs, delay.Round(time.Second)),
		"system", map[string]any{eventlog.DetailZone: zk, "delay_seconds": int(delay.Seconds()), "purge_seconds": secs})
}

// cancelPurge drops a pending purge (a new flood supersedes it).
func (e *Engine) cancelPurge(zoneKey string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p := e.purges[zoneKey]; p != nil {
		p.timer.Stop()
		delete(e.purges, zoneKey)
	}
}
