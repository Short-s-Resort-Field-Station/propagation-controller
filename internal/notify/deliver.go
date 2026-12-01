package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/SherClockHolmes/webpush-go"

	"propagation-controller/internal/storage"
)

// Sending: per-device preferences, dedupe, and Web Push.

// Deliver fans one message out to every subscription whose switches allow
// it. Dedupes on key within the window; sends run off the hub goroutine.
func (s *Service) Deliver(ctx context.Context, key string, msg Message) {
	s.mu.Lock()
	if t, ok := s.lastSent[key]; ok && time.Since(t) < s.window {
		s.mu.Unlock()
		return
	}
	s.lastSent[key] = time.Now()
	s.mu.Unlock()
	if s.subs == nil {
		return
	}
	subs, err := s.subs.List()
	if err != nil {
		// Nothing went out, so the next occurrence may try again.
		s.mu.Lock()
		delete(s.lastSent, key)
		s.mu.Unlock()
		s.log.Warn().Err(err).Msg("list push subscriptions")
		return
	}
	if msg.URL == "" {
		msg.URL = "/propagate/"
	}
	payload, _ := json.Marshal(msg)
	go func() {
		sent := 0
		for _, sub := range subs {
			if !PrefsFromJSON(sub.PrefsJSON)[msg.Category] {
				continue
			}
			if s.send(ctx, sub, payload, msg.Urgent) {
				sent++
			}
		}
		s.log.Info().Str("title", msg.Title).Str("category", msg.Category).Int("devices", sent).Msg("push sent")
	}()
}

// SendTo pushes one message to one subscription, ignoring its switches —
// the dashboard's "Send test" button.
func (s *Service) SendTo(ctx context.Context, sub storage.PushSubscription, msg Message) error {
	if msg.URL == "" {
		msg.URL = "/propagate/"
	}
	payload, _ := json.Marshal(msg)
	if !s.send(ctx, sub, payload, msg.Urgent) {
		return errors.New("push rejected by the browser's push service")
	}
	return nil
}

func (s *Service) send(ctx context.Context, sub storage.PushSubscription, payload []byte, urgent bool) bool {
	// One slow push service must not hold the rest of the devices hostage.
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	code, err := s.sendFn(ctx, sub, payload, urgent)
	switch {
	case err == nil && code >= 200 && code < 300:
		if err := s.subs.MarkOK(sub.Endpoint); err != nil {
			s.log.Warn().Err(err).Msg("push: record a delivery")
		}
		return true
	case code == 404 || code == 410:
		// The browser unsubscribed (or the user revoked permission): forget it.
		s.log.Info().Str("user", sub.Username).Msg("push subscription gone, removing")
		if err := s.subs.Delete(sub.Endpoint); err != nil {
			s.log.Warn().Err(err).Msg("push: forget a dead subscription")
		}
		return false
	default:
		s.log.Warn().Err(err).Int("status", code).Str("user", sub.Username).Msg("push failed")
		if err := s.subs.MarkFailure(sub.Endpoint); err != nil {
			s.log.Warn().Err(err).Msg("push: record a failure")
		}
		return false
	}
}

func (s *Service) sendWebPush(ctx context.Context, sub storage.PushSubscription, payload []byte, urgent bool) (int, error) {
	urg := webpush.UrgencyNormal
	if urgent {
		urg = webpush.UrgencyHigh
	}
	resp, err := webpush.SendNotificationWithContext(ctx, payload, &webpush.Subscription{
		Endpoint: sub.Endpoint,
		Keys:     webpush.Keys{P256dh: sub.P256dh, Auth: sub.Auth},
	}, &webpush.Options{
		Subscriber:      s.keys.Subject,
		VAPIDPublicKey:  s.keys.PublicKey,
		VAPIDPrivateKey: s.keys.PrivateKey,
		TTL:             3600,
		Urgency:         urg,
	})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return resp.StatusCode, fmt.Errorf("push service: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return resp.StatusCode, nil
}
