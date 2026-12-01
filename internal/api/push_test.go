package api

import (
	"net/http"
	"strings"
	"testing"

	"propagation-controller/internal/auth"
	"propagation-controller/internal/notify"
)

func TestPushVAPID(t *testing.T) {
	f := newFullServer(t)
	var out struct {
		PublicKey  string   `json:"public_key"`
		Categories []string `json:"categories"`
	}
	w := f.call("GET", "/push/vapid", visitor, "", "")
	decode(t, w, &out)
	if w.Code != http.StatusOK || out.PublicKey == "" || len(out.Categories) != len(notify.Categories()) {
		t.Fatalf("vapid: %d %s", w.Code, w.Body.String())
	}
	// Without the push service the route says so rather than failing.
	w = doJSON(newRouter(Deps{}), "GET", "/push/vapid", visitor, "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("no push service: want 503, got %d", w.Code)
	}
}

const phone = "https://push.example.test/send/abc"

type pushReply struct {
	Subscription *struct {
		Endpoint string          `json:"endpoint"`
		Prefs    map[string]bool `json:"prefs"`
		Label    string          `json:"label"`
		LastOKAt *string         `json:"last_ok_at"`
		Failures int             `json:"failures"`
	} `json:"subscription"`
	Defaults map[string]bool `json:"defaults"`
}

func TestPushSubscribeValidation(t *testing.T) {
	f := newFullServer(t)
	f.signIn(t, "steward-test", auth.RoleAdmin)
	grower := f.signIn(t, "grower-test", auth.RoleOperator)
	full := `{"endpoint":"` + phone + `","keys":{"p256dh":"BPk","auth":"au"},"label":"Pixel"}`

	// Every push route needs a real person: not a visitor, and not the rack
	// console's implicit identity (the kiosk has no phone).
	for _, from := range []string{visitor, rack} {
		if w := f.call("PUT", "/push/subscriptions", from, "", full); w.Code != http.StatusUnauthorized {
			t.Errorf("subscribe from %s without a session: want 401, got %d", from, w.Code)
		}
	}

	for name, body := range map[string]string{
		"bad JSON":         `{"endpoint":`,
		"missing endpoint": `{"keys":{"p256dh":"BPk","auth":"au"}}`,
		"blank endpoint":   `{"endpoint":"   ","keys":{"p256dh":"BPk","auth":"au"}}`,
		"plain http":       `{"endpoint":"http://push.example.test/x","keys":{"p256dh":"BPk","auth":"au"}}`,
		"no keys":          `{"endpoint":"` + phone + `"}`,
		// The push body is capped at 8 KiB.
		"over 8 KiB": `{"endpoint":"` + phone + `","keys":{"p256dh":"BPk","auth":"au"},"label":"` +
			strings.Repeat("x", 8<<10) + `"}`,
	} {
		if w := f.call("PUT", "/push/subscriptions", visitor, grower, body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: want 400, got %d %s", name, w.Code, w.Body.String())
		}
	}
	if sub, _ := f.pushRepo.GetByEndpoint(phone); sub != nil {
		t.Fatalf("a refused subscribe stored a row: %+v", sub)
	}
}

func TestPushSubscribeLookupDelete(t *testing.T) {
	f := newFullServer(t)
	f.signIn(t, "steward-test", auth.RoleAdmin)
	grower := f.signIn(t, "grower-test", auth.RoleOperator)
	other := f.signIn(t, "other-test", auth.RoleOperator)
	lookup := func(token string) pushReply {
		t.Helper()
		w := f.call("POST", "/push/subscriptions/lookup", visitor, token, `{"endpoint":"`+phone+`"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("lookup: %d %s", w.Code, w.Body.String())
		}
		var v pushReply
		decode(t, w, &v)
		return v
	}

	if v := lookup(grower); v.Subscription != nil || !v.Defaults[notify.CatWatering] || v.Defaults[notify.CatFaults] {
		t.Fatalf("lookup before subscribing should give the defaults: %+v", v)
	}

	long := strings.Repeat("L", 100)
	w := f.call("PUT", "/push/subscriptions", visitor, grower,
		`{"endpoint":"`+phone+`","keys":{"p256dh":"BPk","auth":"au"},"label":"`+long+`","prefs":{"faults":true,"made_up":true}}`)
	var v pushReply
	decode(t, w, &v)
	if w.Code != http.StatusOK || v.Subscription == nil || v.Subscription.Endpoint != phone ||
		len(v.Subscription.Label) != 80 || !v.Subscription.Prefs[notify.CatFaults] || v.Subscription.LastOKAt != nil {
		t.Fatalf("subscribe: %d %s", w.Code, w.Body.String())
	}
	if _, known := v.Subscription.Prefs["made_up"]; known {
		t.Fatal("an unknown preference was stored")
	}

	// A prefs-only update keeps the keys and the device name.
	w = f.call("PUT", "/push/subscriptions", visitor, grower, `{"endpoint":"`+phone+`","prefs":{"watering":false}}`)
	decode(t, w, &v)
	if w.Code != http.StatusOK || v.Subscription.Prefs[notify.CatWatering] || !v.Subscription.Prefs[notify.CatFaults] ||
		len(v.Subscription.Label) != 80 {
		t.Fatalf("prefs-only update: %d %s", w.Code, w.Body.String())
	}
	if n := len(f.eventsOfType(t, "push_subscribed")); n != 1 {
		t.Fatalf("push_subscribed should be logged once, on the first subscribe; got %d", n)
	}

	if v := lookup(grower); v.Subscription == nil || v.Subscription.Prefs[notify.CatWatering] {
		t.Fatalf("lookup by the owner: %+v", v)
	}
	// Another operator neither sees nor changes this browser's subscription.
	if v := lookup(other); v.Subscription != nil {
		t.Fatalf("another operator saw the subscription: %+v", v)
	}
	body := `{"endpoint":"` + phone + `","keys":{"p256dh":"X","auth":"Y"}}`
	if w := f.call("PUT", "/push/subscriptions", visitor, other, body); w.Code != http.StatusForbidden {
		t.Fatalf("another operator's subscribe: want 403, got %d", w.Code)
	}
	if w := f.call("DELETE", "/push/subscriptions", visitor, other, body); w.Code != http.StatusForbidden {
		t.Fatalf("another operator's delete: want 403, got %d", w.Code)
	}
	if w := f.call("DELETE", "/push/subscriptions", visitor, "", body); w.Code != http.StatusUnauthorized {
		t.Fatalf("visitor delete: want 401, got %d", w.Code)
	}
	if w := f.call("DELETE", "/push/subscriptions", visitor, grower, `{}`); w.Code != http.StatusBadRequest {
		t.Fatalf("delete without an endpoint: want 400, got %d", w.Code)
	}

	if w := f.call("DELETE", "/push/subscriptions", visitor, grower, `{"endpoint":"`+phone+`"}`); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if v := lookup(grower); v.Subscription != nil {
		t.Fatalf("still subscribed after delete: %+v", v)
	}
	// Test sends need a subscription.
	if w := f.call("POST", "/push/subscriptions/test", visitor, grower, `{"endpoint":"`+phone+`"}`); w.Code != http.StatusNotFound {
		t.Fatalf("test push to an unsubscribed browser: want 404, got %d", w.Code)
	}
}
