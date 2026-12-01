// Package auth implements local authentication (spec §20): bcrypt-hashed
// passwords, opaque session tokens (SHA-256 hashes at rest), and the three
// roles. The public internet sees the read-only view; control requires a
// signed-in operator; configuration requires an admin.
package auth

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"propagation-controller/internal/eventlog"
	"propagation-controller/internal/fault"
	"propagation-controller/internal/secret"
	"propagation-controller/internal/storage"
)

const SessionTTL = 30 * 24 * time.Hour

// Role levels: higher may do everything lower may.
const (
	RoleViewer   = "viewer"
	RoleOperator = "operator"
	RoleAdmin    = "admin"
)

func RoleLevel(role string) int {
	switch role {
	case RoleAdmin:
		return 3
	case RoleOperator:
		return 2
	case RoleViewer:
		return 1
	default:
		return 0
	}
}

// RoleName is the name people see for a stored role code: Steward,
// Grower or Viewer.
func RoleName(role string) string {
	switch role {
	case RoleAdmin:
		return "Steward"
	case RoleOperator:
		return "Grower"
	case RoleViewer:
		return "Viewer"
	}
	return role
}

func ValidRole(role string) bool { return RoleLevel(role) > 0 }

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9._ \-]{2,40}$`)

type Service struct {
	users    *storage.UserRepo
	sessions *storage.SessionRepo
	events   *eventlog.Logger
}

func NewService(users *storage.UserRepo, sessions *storage.SessionRepo, events *eventlog.Logger) *Service {
	return &Service{users: users, sessions: sessions, events: events}
}

// SetupRequired reports whether no accounts exist yet (first boot).
func (s *Service) SetupRequired() bool {
	n, err := s.users.Count()
	return err == nil && n == 0
}

// Setup creates the first admin account. It only works while no users exist.
func (s *Service) Setup(username, password string) error {
	if !s.SetupRequired() {
		return refuse(ErrConflict, "setup already completed — sign in as an admin to add operators")
	}
	if err := s.CreateUser(username, password, RoleAdmin); err != nil {
		return err
	}
	s.events.Info("auth_setup_complete", "first admin account created: "+username, "system", nil)
	return nil
}

// Kinds of user-management refusal, for errors.Is. The message of the
// returned error is the reason, written for the person at the screen.
var (
	ErrUnknownUser = fault.NewKind(fault.NotFound, "unknown user")
	ErrInvalid     = fault.NewKind(fault.Invalid, "invalid account details")
	ErrConflict    = fault.NewKind(fault.Conflict, "conflicts with existing accounts")
	ErrBadLogin    = errors.New("invalid username or password")
)

func refuse(kind *fault.Kind, format string, a ...any) error {
	return fault.Refuse(kind, format, a...)
}

func validateCredentials(username, password string) error {
	if !usernameRe.MatchString(strings.TrimSpace(username)) {
		return refuse(ErrInvalid, "username must be 2–40 characters (letters, numbers, . _ - and spaces)")
	}
	return validatePassword(password)
}

func validatePassword(password string) error {
	if len(password) < 8 {
		return refuse(ErrInvalid, "password must be at least 8 characters")
	}
	return nil
}

func validateRole(role string) error {
	if !ValidRole(role) {
		return refuse(ErrInvalid, "role must be admin, operator, or viewer")
	}
	return nil
}

func (s *Service) CreateUser(username, password, role string) error {
	username = strings.TrimSpace(username)
	if err := validateCredentials(username, password); err != nil {
		return err
	}
	if err := validateRole(role); err != nil {
		return err
	}
	if existing, err := s.users.GetByUsername(username); err != nil {
		return err
	} else if existing != nil {
		return refuse(ErrConflict, "username %q is taken", username)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := s.users.Insert(username, string(hash), role); err != nil {
		return err
	}
	s.events.Info("user_created", "operator account created: "+username+" ("+role+")", "system", nil)
	return nil
}

// Login verifies credentials and mints a session token (returned raw; only
// its hash is stored).
func (s *Service) Login(username, password string) (*storage.User, string, error) {
	user, err := s.users.GetByUsername(strings.TrimSpace(username))
	if err != nil {
		return nil, "", err
	}
	// Constant-ish behavior for unknown users: still run a bcrypt compare.
	hash := "$2a$10$7EqJtq98hPqEX7fNZaFWoOhi5B0S6XN9K1PZaZqZQbW3Jm0eXGxKe"
	if user != nil {
		hash = user.PasswordHash
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil || user == nil || !user.Enabled {
		return nil, "", ErrBadLogin
	}

	token, err := secret.New("", 32)
	if err != nil {
		return nil, "", err
	}
	if err := s.sessions.Insert(user.ID, secret.Hash(token), time.Now().Add(SessionTTL)); err != nil {
		return nil, "", err
	}
	if err := s.sessions.DeleteExpired(); err != nil {
		s.events.Warn("session_cleanup_failed", "expired sessions could not be cleared", "system",
			map[string]any{"error": err.Error()})
	}
	s.events.Info("user_signed_in", username+" signed in", username, nil)
	return user, token, nil
}

// Logout ends a session. A session that cannot be deleted is logged: the
// cookie is cleared either way, but the token would stay valid until it
// expires.
func (s *Service) Logout(token string) {
	if err := s.sessions.Delete(secret.Hash(token)); err != nil {
		s.events.Error("session_delete_failed", "sign-out could not end the session", "system",
			map[string]any{"error": err.Error()})
	}
}

// Resolve returns the user for a session token, or nil.
func (s *Service) Resolve(token string) *storage.User {
	if token == "" {
		return nil
	}
	user, err := s.sessions.ResolveUser(secret.Hash(token))
	if err != nil {
		// Treated as signed out (fail closed), but a database fault is not
		// a bad cookie, so it is logged.
		s.events.Error("session_lookup_failed", "could not read a session; treating the request as signed out", "system",
			map[string]any{"error": err.Error()})
		return nil
	}
	return user
}

func (s *Service) ListUsers() ([]storage.User, error) { return s.users.List() }

func (s *Service) UpdateUser(username string, role *string, enabled *bool, newPassword *string, actor string) error {
	user, err := s.users.GetByUsername(username)
	if err != nil {
		return err
	}
	if user == nil {
		return refuse(ErrUnknownUser, "unknown user %q", username)
	}
	// Check everything before the first write, so a refused request changes
	// nothing.
	if role != nil {
		if err := validateRole(*role); err != nil {
			return err
		}
	}
	if newPassword != nil {
		if err := validatePassword(*newPassword); err != nil {
			return err
		}
	}
	losingAdmin := user.Role == RoleAdmin &&
		((role != nil && *role != RoleAdmin) || (enabled != nil && !*enabled))
	if losingAdmin {
		if err := s.guardLastAdmin(username); err != nil {
			return err
		}
	}
	var hash []byte
	if newPassword != nil {
		if hash, err = bcrypt.GenerateFromPassword([]byte(*newPassword), bcrypt.DefaultCost); err != nil {
			return err
		}
	}

	if role != nil {
		if err := s.users.SetRole(username, *role); err != nil {
			return err
		}
	}
	if enabled != nil {
		if !*enabled {
			// Sessions of a disabled account stop resolving anyway (ResolveUser
			// requires enabled); deleting them is tidiness, so a failure is
			// only logged.
			s.endSessions(user.ID, "")
		}
		if err := s.users.SetEnabled(username, *enabled); err != nil {
			return err
		}
	}
	if hash != nil {
		if err := s.users.SetPassword(username, string(hash)); err != nil {
			return err
		}
		if err := s.endSessions(user.ID, username); err != nil {
			return fmt.Errorf("password changed, but signed-in sessions could not be ended: %w", err)
		}
	}
	s.events.Info("user_updated", "operator account updated: "+username, actor, nil)
	return nil
}

func (s *Service) DeleteUser(username, actor string) error {
	user, err := s.users.GetByUsername(username)
	if err != nil {
		return err
	}
	if user == nil {
		return refuse(ErrUnknownUser, "unknown user %q", username)
	}
	if user.Role == RoleAdmin {
		if err := s.guardLastAdmin(username); err != nil {
			return err
		}
	}
	s.endSessions(user.ID, "") // orphaned sessions resolve to nobody once the account is gone
	if err := s.users.Delete(username); err != nil {
		return err
	}
	s.events.Warn("user_deleted", "operator account deleted: "+username, actor, nil)
	return nil
}

// guardLastAdmin refuses to demote/disable/delete the only enabled admin —
// the unit must never become unadministrable.
func (s *Service) guardLastAdmin(username string) error {
	users, err := s.users.List()
	if err != nil {
		return err
	}
	admins := 0
	for _, u := range users {
		if u.Role == RoleAdmin && u.Enabled && u.Username != username {
			admins++
		}
	}
	if admins == 0 {
		return refuse(ErrConflict, "cannot remove the last admin account")
	}
	return nil
}

// endSessions signs a user out everywhere, logging a failure.
func (s *Service) endSessions(userID int64, username string) error {
	err := s.sessions.DeleteForUser(userID)
	if err != nil {
		s.events.Error("session_delete_failed", "could not end a user's sessions", "system",
			map[string]any{"user": username, "error": err.Error()})
	}
	return err
}
