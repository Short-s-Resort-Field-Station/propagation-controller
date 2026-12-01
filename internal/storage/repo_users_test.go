package storage

import (
	"testing"
	"time"
)

func TestUserInsertGetAndCount(t *testing.T) {
	r := NewUserRepo(openTestDB(t))
	if n, err := r.Count(); err != nil || n != 0 {
		t.Fatalf("empty count = %d (%v)", n, err)
	}
	if err := r.Insert("austin", "hash1", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := r.Insert("austin", "hash2", "viewer"); err == nil {
		t.Error("duplicate username accepted")
	}
	if n, _ := r.Count(); n != 1 {
		t.Errorf("count = %d, want 1", n)
	}
	u, err := r.GetByUsername("austin")
	if err != nil || u == nil {
		t.Fatalf("get: %v %v", u, err)
	}
	if u.Username != "austin" || u.PasswordHash != "hash1" || u.Role != "admin" || !u.Enabled || u.ID == 0 || u.CreatedAt.IsZero() {
		t.Errorf("user = %+v", u)
	}
	if u, err := r.GetByUsername("ghost"); u != nil || err != nil {
		t.Errorf("missing = %+v, %v", u, err)
	}
}

func TestUserMutatorsAndListOrder(t *testing.T) {
	r := NewUserRepo(openTestDB(t))
	r.Insert("nita", "h", "operator")
	r.Insert("austin", "h", "admin")
	r.Insert("guest", "h", "viewer")

	if err := r.SetRole("nita", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled("guest", false); err != nil {
		t.Fatal(err)
	}
	if err := r.SetPassword("austin", "newhash"); err != nil {
		t.Fatal(err)
	}
	list, err := r.List()
	if err != nil || len(list) != 3 {
		t.Fatalf("list = %+v (%v)", list, err)
	}
	if list[0].Username != "austin" || list[1].Username != "guest" || list[2].Username != "nita" {
		t.Errorf("order = %s %s %s, want by username", list[0].Username, list[1].Username, list[2].Username)
	}
	if list[0].PasswordHash != "newhash" || list[1].Enabled || list[2].Role != "admin" {
		t.Errorf("mutations not applied: %+v", list)
	}
	if err := r.Delete("guest"); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.Count(); n != 2 {
		t.Errorf("count after delete = %d", n)
	}
}

func sessionFixture(t *testing.T) (*UserRepo, *SessionRepo, *User) {
	t.Helper()
	db := openTestDB(t)
	users, sessions := NewUserRepo(db), NewSessionRepo(db)
	if err := users.Insert("austin", "h", "admin"); err != nil {
		t.Fatal(err)
	}
	u, _ := users.GetByUsername("austin")
	return users, sessions, u
}

// ResolveUser returns the user only for a known, unexpired token of an
// enabled account.
func TestSessionResolveUser(t *testing.T) {
	users, s, u := sessionFixture(t)
	now := time.Now()
	s.Insert(u.ID, "live", now.Add(time.Hour))
	s.Insert(u.ID, "expired", now.Add(-time.Minute))

	got, err := s.ResolveUser("live")
	if err != nil || got == nil || got.ID != u.ID || got.Username != "austin" || got.Role != "admin" {
		t.Fatalf("live = %+v (%v)", got, err)
	}
	if got, err := s.ResolveUser("expired"); got != nil || err != nil {
		t.Errorf("expired = %+v (%v), want nil, nil", got, err)
	}
	if got, err := s.ResolveUser("unknown"); got != nil || err != nil {
		t.Errorf("unknown = %+v (%v), want nil, nil", got, err)
	}
	users.SetEnabled("austin", false)
	if got, err := s.ResolveUser("live"); got != nil || err != nil {
		t.Errorf("disabled user = %+v (%v), want nil, nil", got, err)
	}
}

// An expiry given in another zone means the same instant.
func TestSessionExpiryIsZoneIndependent(t *testing.T) {
	_, s, u := sessionFixture(t)
	cst := time.FixedZone("CST", -6*3600)
	s.Insert(u.ID, "tok", time.Now().Add(30*time.Minute).In(cst))
	if got, _ := s.ResolveUser("tok"); got == nil {
		t.Fatal("session expiring in 30 min (given in CST) did not resolve")
	}
}

func TestSessionDeletes(t *testing.T) {
	users, s, u := sessionFixture(t)
	users.Insert("nita", "h", "operator")
	n, _ := users.GetByUsername("nita")
	now := time.Now()
	s.Insert(u.ID, "a1", now.Add(time.Hour))
	s.Insert(u.ID, "a2", now.Add(-time.Hour))
	s.Insert(n.ID, "n1", now.Add(time.Hour))
	s.Insert(n.ID, "n2", now.Add(-time.Hour))

	if err := s.Insert(u.ID, "a1", now.Add(time.Hour)); err == nil {
		t.Error("duplicate token hash accepted")
	}

	count := func() int {
		var c int
		s.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&c)
		return c
	}
	if err := s.DeleteExpired(); err != nil {
		t.Fatal(err)
	}
	if c := count(); c != 2 {
		t.Errorf("after DeleteExpired %d sessions, want 2", c)
	}
	if err := s.Delete("a1"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ResolveUser("a1"); got != nil {
		t.Error("deleted token still resolves")
	}
	if got, _ := s.ResolveUser("n1"); got == nil {
		t.Error("Delete(a1) removed another token")
	}
	if err := s.DeleteForUser(n.ID); err != nil {
		t.Fatal(err)
	}
	if c := count(); c != 0 {
		t.Errorf("after DeleteForUser %d sessions, want 0", c)
	}
}

// sessions.user_id is a foreign key with no cascade, so a user with live
// sessions cannot be deleted until DeleteForUser has run.
func TestUserDeleteNeedsSessionsGoneFirst(t *testing.T) {
	users, s, u := sessionFixture(t)
	s.Insert(u.ID, "tok", time.Now().Add(time.Hour))
	if err := users.Delete("austin"); err == nil {
		t.Fatal("deleting a user with sessions succeeded; expected a foreign key error")
	}
	if err := s.DeleteForUser(u.ID); err != nil {
		t.Fatal(err)
	}
	if err := users.Delete("austin"); err != nil {
		t.Fatalf("delete after sessions removed: %v", err)
	}
}
