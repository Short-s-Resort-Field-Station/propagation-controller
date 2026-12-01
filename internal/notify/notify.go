// Package notify pushes rack conditions to operators' phones over Web Push.
//
// Notifications for watering and for shelves below their watering band, each
// switchable per device, with no third-party push service. The dashboard is an installed PWA; its service worker shows what the
// daemon sends here. No third-party app, no account: a VAPID key pair lives
// in the data dir, each browser that opted in is a row in push_subscriptions
// with its own category switches, and the daemon encrypts and posts straight
// to the browser's push service (outbound HTTPS only).
//
// Categories: watering (cycles start / finish / fail), dry (a shelf below its
// band, whether or not automation is allowed to act), reservoir (the pump
// lockouts), faults (probes and devices going offline; off by default).
package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/rs/zerolog"

	"propagation-controller/internal/bus"
	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/storage"
)

// Keys is the unit's VAPID identity. Generated once, kept at
// <data-dir>/vapid.json (0600), never served except the public half.
type Keys struct {
	PublicKey  string `json:"public_key"`
	PrivateKey string `json:"private_key"`
	Subject    string `json:"subject"`
}

const DefaultSubject = "https://shortsfieldstation.org/propagate/"

func LoadOrCreateKeys(dataDir string) (Keys, error) {
	path := filepath.Join(dataDir, "vapid.json")
	var k Keys
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &k); err == nil && k.PublicKey != "" && k.PrivateKey != "" {
			if k.Subject == "" {
				k.Subject = DefaultSubject
			}
			return k, nil
		}
	}
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return Keys{}, fmt.Errorf("generate vapid keys: %w", err)
	}
	k = Keys{PublicKey: pub, PrivateKey: priv, Subject: DefaultSubject}
	b, _ := json.MarshalIndent(k, "", "  ")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return Keys{}, fmt.Errorf("write %s: %w", path, err)
	}
	return k, nil
}

// Categories, in the order the dashboard lists them.
const (
	CatWatering  = "watering"
	CatDry       = "dry"
	CatReservoir = "reservoir"
	CatFaults    = "faults"
	// CatCameras: alerts the shelf-camera add-on sends through the event
	// door (docs/ADDONS.md §4); on by default. The controller keeps the
	// category so existing per-device switches keep their meaning.
	CatCameras = "cameras"
)

func Categories() []string {
	return []string{CatWatering, CatDry, CatReservoir, CatFaults, CatCameras, CatSummary}
}

// DefaultPrefs: watering, dry shelves, reservoir, cameras and the weekly
// summary on; faults opt-in.
func DefaultPrefs() map[string]bool {
	return map[string]bool{CatWatering: true, CatDry: true, CatReservoir: true, CatFaults: false, CatCameras: true, CatSummary: true}
}

func PrefsFromJSON(raw string) map[string]bool {
	p := DefaultPrefs()
	var in map[string]bool
	if json.Unmarshal([]byte(raw), &in) == nil {
		for k, v := range in {
			if _, known := p[k]; known {
				p[k] = v
			}
		}
	}
	return p
}

// Message is what the service worker receives.
type Message struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	Tag      string `json:"tag,omitempty"`
	URL      string `json:"url,omitempty"`
	Category string `json:"category"`
	Urgent   bool   `json:"-"`
}

type zonesLister interface {
	List() ([]storage.Zone, error)
}
type rulesLister interface {
	ListEnabled() ([]storage.MoistureRule, error)
}
type readingsLatest interface {
	Latest(sensorKey string) (*storage.StoredReading, error)
}

type Service struct {
	keys     Keys
	subs     *storage.PushRepo
	hub      *bus.Hub
	zones    zonesLister
	rules    rulesLister
	readings readingsLatest
	log      zerolog.Logger

	mu       sync.Mutex
	lastSent map[string]time.Time
	window   time.Duration
	dryFlag  map[string]bool // zone_key → currently below band
	dryInit  bool
	names    map[string]zoneInfo

	// sendFn is swapped by the tests; production posts through webpush-go.
	sendFn func(ctx context.Context, sub storage.PushSubscription, payload []byte, urgent bool) (int, error)
	tick   time.Duration
	// maintenance reports the rack's maintenance switch. While it is on the
	// dry watcher stays quiet: pulling probes for calibration must not page
	// anyone, same as the dashboard alarms. nil means never in maintenance.
	maintenance func() bool
}

type zoneInfo struct {
	N       string
	Species string
}

// Deps is what the notification service is built from. Subs, Hub, Zones,
// Rules, Readings and Maintenance may be nil in tests; Maintenance nil means
// never in maintenance.
type Deps struct {
	Keys        Keys
	Subs        *storage.PushRepo
	Hub         *bus.Hub
	Zones       zonesLister
	Rules       rulesLister
	Readings    readingsLatest
	Maintenance func() bool
	Log         zerolog.Logger
}

func New(d Deps) *Service {
	s := &Service{
		keys: d.Keys, subs: d.Subs, hub: d.Hub, zones: d.Zones, rules: d.Rules, readings: d.Readings, maintenance: d.Maintenance,
		log:      d.Log.With().Str("component", "notify").Logger(),
		lastSent: map[string]time.Time{},
		window:   10 * time.Minute,
		dryFlag:  map[string]bool{},
		names:    map[string]zoneInfo{},
		tick:     60 * time.Second,
	}
	s.sendFn = s.sendWebPush
	return s
}

func (s *Service) PublicKey() string { return s.keys.PublicKey }

// Start subscribes to the hub and runs the dry watcher. Returns at once.
func (s *Service) Start(ctx context.Context) {
	if s.hub == nil {
		return
	}
	s.refreshNames()
	ch, cancel := s.hub.Subscribe()
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, open := <-ch:
				if !open {
					return
				}
				e, isEvent := ev.Payload.(eventlog.SystemEvent)
				if ev.Type != eventlog.BusSystemEvent || !isEvent {
					continue
				}
				if msg, key, ok := s.Translate(e); ok {
					s.Deliver(ctx, key, msg)
				}
			}
		}
	}()
	if s.rules != nil && s.readings != nil {
		go func() {
			t := time.NewTicker(s.tick)
			defer t.Stop()
			s.dryTick(ctx)
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					s.dryTick(ctx)
				}
			}
		}()
	}
}
