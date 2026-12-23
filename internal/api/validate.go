package api

import (
	"errors"
	"net/mail"
	"strings"
	"unicode"
)

const (
	minPasswordLen = 8
	// maxPasswordBytes is bcrypt's own limit. It counts bytes, so fewer
	// characters fit when some of them are accented or non-Latin.
	maxPasswordBytes = 72
	maxUsernameLen   = 64
	maxEmailLen      = 254
	maxNameLen       = 100
)

// validatePassword checks a password somebody is choosing. Sign-in never
// applies it: accounts created under other rules must keep working.
func validatePassword(p string) error {
	if len([]rune(p)) < minPasswordLen {
		return errors.New("password must be at least 8 characters")
	}
	if len(p) > maxPasswordBytes {
		return errors.New("password is too long: use at most 72 characters (fewer if it has accented or non-Latin letters)")
	}
	return nil
}

// cleanUsername trims and validates a username being created.
func cleanUsername(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	switch {
	case name == "":
		return "", errors.New("username is required")
	case len([]rune(name)) > maxUsernameLen:
		return "", errors.New("username must be at most 64 characters")
	case strings.ContainsFunc(name, unicode.IsControl):
		return "", errors.New("username contains characters that can't be used")
	}
	return name, nil
}

// cleanEmail trims and validates an email address. A bare address only:
// "Name <user@example.com>" parses, but isn't what belongs in the column.
func cleanEmail(raw string) (string, error) {
	email := strings.TrimSpace(raw)
	if email == "" {
		return "", errors.New("email is required")
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || len(email) > maxEmailLen {
		return "", errors.New("enter a valid email address, such as name@example.com")
	}
	return email, nil
}

// truncate shortens s to at most n characters.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
