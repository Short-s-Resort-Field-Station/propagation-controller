package storage

import (
	"testing"
	"time"
)

// Re-subscribing from the same endpoint updates the row in place: new keys,
// prefs, label and user, failures reset, id and created_at kept.
func TestPushUpsertUpdatesInPlaceAndResetsFailures(t *testing.T) {
	r := NewPushRepo(openTestDB(t))
	ep := "https://push.example/abc"
	if err := r.Upsert(PushSubscription{Username: "austin", Endpoint: ep, P256dh: "k1", Auth: "a1", PrefsJSON: `{"dry":true}`, Label: "phone"}); err != nil {
		t.Fatal(err)
	}
	orig, _ := r.GetByEndpoint(ep)
	r.MarkFailure(ep)
	r.MarkFailure(ep)
	if s, _ := r.GetByEndpoint(ep); s.Failures != 2 {
		t.Fatalf("failures = %d, want 2", s.Failures)
	}
	if err := r.Upsert(PushSubscription{Username: "nita", Endpoint: ep, P256dh: "k2", Auth: "a2", PrefsJSON: `{"dry":false}`, Label: "tablet"}); err != nil {
		t.Fatal(err)
	}
	s, err := r.GetByEndpoint(ep)
	if err != nil || s == nil {
		t.Fatalf("get: %v %v", s, err)
	}
	if s.ID != orig.ID || !s.CreatedAt.Equal(orig.CreatedAt) {
		t.Errorf("row replaced: id %d->%d created %v->%v", orig.ID, s.ID, orig.CreatedAt, s.CreatedAt)
	}
	if s.Username != "nita" || s.P256dh != "k2" || s.Auth != "a2" || s.PrefsJSON != `{"dry":false}` || s.Label != "tablet" || s.Failures != 0 {
		t.Errorf("updated = %+v", s)
	}
	if all, _ := r.List(); len(all) != 1 {
		t.Errorf("subscriptions = %d, want 1", len(all))
	}
}

func TestPushGetByEndpointMissingReturnsNilNil(t *testing.T) {
	s, err := NewPushRepo(openTestDB(t)).GetByEndpoint("https://nope")
	if s != nil || err != nil {
		t.Fatalf("missing = %+v, %v", s, err)
	}
}

// MarkOK stamps last_ok_at (to the second, UTC) and clears failures.
func TestPushMarkOKClearsFailures(t *testing.T) {
	r := NewPushRepo(openTestDB(t))
	ep := "https://p/1"
	r.Upsert(PushSubscription{Username: "a", Endpoint: ep, P256dh: "k", Auth: "a", PrefsJSON: "{}"})
	r.MarkFailure(ep)
	before := time.Now().Add(-time.Second)
	if err := r.MarkOK(ep); err != nil {
		t.Fatal(err)
	}
	s, _ := r.GetByEndpoint(ep)
	if s.Failures != 0 {
		t.Errorf("failures = %d after MarkOK", s.Failures)
	}
	if s.LastOKAt == nil || s.LastOKAt.Before(before.Truncate(time.Second)) || s.LastOKAt.After(time.Now()) || s.LastOKAt.Nanosecond() != 0 {
		t.Errorf("last_ok_at = %v, want now to the second", s.LastOKAt)
	}
	// Unknown endpoints are silent no-ops.
	if err := r.MarkOK("https://ghost"); err != nil {
		t.Errorf("MarkOK unknown: %v", err)
	}
	if err := r.MarkFailure("https://ghost"); err != nil {
		t.Errorf("MarkFailure unknown: %v", err)
	}
}

// List is in id order; Delete removes one endpoint and DeleteByUser every
// endpoint of that operator only.
func TestPushListAndDeletes(t *testing.T) {
	r := NewPushRepo(openTestDB(t))
	for _, s := range []PushSubscription{
		{Username: "austin", Endpoint: "https://p/3"},
		{Username: "nita", Endpoint: "https://p/1"},
		{Username: "austin", Endpoint: "https://p/2"},
	} {
		s.P256dh, s.Auth, s.PrefsJSON = "k", "a", "{}"
		if err := r.Upsert(s); err != nil {
			t.Fatal(err)
		}
	}
	all, err := r.List()
	if err != nil || len(all) != 3 || all[0].Endpoint != "https://p/3" || all[1].Endpoint != "https://p/1" || all[2].Endpoint != "https://p/2" {
		t.Fatalf("List = %+v (%v), want insertion (id) order", all, err)
	}
	if err := r.Delete("https://p/1"); err != nil {
		t.Fatal(err)
	}
	if s, _ := r.GetByEndpoint("https://p/1"); s != nil {
		t.Errorf("deleted endpoint still present")
	}
	r.Upsert(PushSubscription{Username: "nita", Endpoint: "https://p/4", P256dh: "k", Auth: "a", PrefsJSON: "{}"})
	if err := r.DeleteByUser("austin"); err != nil {
		t.Fatal(err)
	}
	all, _ = r.List()
	if len(all) != 1 || all[0].Username != "nita" {
		t.Errorf("after DeleteByUser(austin) = %+v", all)
	}
}

// The column defaults fill prefs_json and label for a bare insert.
func TestPushColumnDefaults(t *testing.T) {
	db := openTestDB(t)
	if _, err := db.Exec(`INSERT INTO push_subscriptions (username, endpoint, p256dh, auth) VALUES ('a','https://p/x','k','a')`); err != nil {
		t.Fatal(err)
	}
	s, err := NewPushRepo(db).GetByEndpoint("https://p/x")
	if err != nil || s == nil || s.PrefsJSON != "{}" || s.Label != "" || s.Failures != 0 || s.CreatedAt.IsZero() {
		t.Fatalf("defaults = %+v (%v)", s, err)
	}
}
