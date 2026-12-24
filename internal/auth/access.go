package auth

import (
	"context"
	"fmt"
)

// AccessLevel is what an account may do with one connection. Each level
// includes the ones below it. The zero value is no access at all, so a User
// that was put together without loading its access can do nothing.
type AccessLevel int

const (
	AccessNone     AccessLevel = iota
	AccessViewer               // look, change nothing
	AccessOperator             // run guests: power, console, snapshots, backups
	AccessManager              // change anything on the connection
)

var accessNames = [...]string{"none", "viewer", "operator", "manager"}

func (l AccessLevel) String() string {
	if l < AccessNone || l > AccessManager {
		return accessNames[AccessNone]
	}
	return accessNames[l]
}

func (l AccessLevel) MarshalText() ([]byte, error) { return []byte(l.String()), nil }

func (l *AccessLevel) UnmarshalText(b []byte) error {
	for i, name := range accessNames {
		if name == string(b) {
			*l = AccessLevel(i)
			return nil
		}
	}
	return fmt.Errorf("unknown access level %q (use none, viewer, operator or manager)", b)
}

// Access is an account's rights: a default, and the connections that differ
// from it. An entry replaces the default in either direction.
type Access struct {
	Default     AccessLevel            `json:"default"`
	Connections map[string]AccessLevel `json:"connections"`
}

// AccessTo is the user's level on one connection. Administrators manage all
// of them; what only administrators may do is asked with IsAdmin.
func (u *User) AccessTo(connID string) AccessLevel {
	if u == nil {
		return AccessNone
	}
	if u.IsAdmin {
		return AccessManager
	}
	if level, ok := u.Access.Connections[connID]; ok {
		return level
	}
	return u.Access.Default
}

// CanSee reports whether a connection exists as far as this user is told.
func (u *User) CanSee(connID string) bool { return u.AccessTo(connID) >= AccessViewer }

// HighestAccess is the most the user may do on any connection.
func (u *User) HighestAccess() AccessLevel {
	if u == nil {
		return AccessNone
	}
	if u.IsAdmin {
		return AccessManager
	}
	highest := u.Access.Default
	for _, level := range u.Access.Connections {
		highest = max(highest, level)
	}
	return highest
}

// loadAccess fills in u.Access. An unreadable level counts as none.
func (s *Service) loadAccess(ctx context.Context, u *User) error {
	var name string
	if err := s.db.QueryRowContext(ctx, `SELECT default_access FROM users WHERE id = ?`, u.ID).Scan(&name); err != nil {
		return err
	}
	access := Access{Connections: map[string]AccessLevel{}}
	_ = access.Default.UnmarshalText([]byte(name))

	rows, err := s.db.QueryContext(ctx, `SELECT connection_id, level FROM user_connection_access WHERE user_id = ?`, u.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var connID string
		if err := rows.Scan(&connID, &name); err != nil {
			return err
		}
		level := AccessNone
		_ = level.UnmarshalText([]byte(name))
		access.Connections[connID] = level
	}
	if err := rows.Err(); err != nil {
		return err
	}
	u.Access = access
	return nil
}

// withAccess finishes a sign-in: without its rights an account is not usable.
func (s *Service) withAccess(ctx context.Context, u *User) (*User, error) {
	if err := s.loadAccess(ctx, u); err != nil {
		return nil, err
	}
	return u, nil
}

// Reload re-reads an account's rights, for connections that outlive the
// request that authenticated them.
func (s *Service) Reload(ctx context.Context, userID string) (*User, error) {
	u := &User{ID: userID}
	var isAdmin, totp int
	if err := s.db.QueryRowContext(ctx, `SELECT username, email, is_admin, totp_enabled FROM users WHERE id = ?`, userID).
		Scan(&u.Username, &u.Email, &isAdmin, &totp); err != nil {
		return nil, err
	}
	u.IsAdmin, u.TOTPEnabled = isAdmin == 1, totp == 1
	return s.withAccess(ctx, u)
}
