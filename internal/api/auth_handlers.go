package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"pvecenter/internal/auth"
)

func (s *Server) authSetupStatus(w http.ResponseWriter, r *http.Request) {
	needsSetup, err := s.auth.NeedsSetup(r.Context())
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"needsSetup": needsSetup})
}

type setupRequest struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

// clean normalizes the request in place and returns what's wrong with it.
func (req *setupRequest) clean() string {
	var err error
	if req.Username, err = cleanUsername(req.Username); err != nil {
		return err.Error()
	}
	if req.Email, err = cleanEmail(req.Email); err != nil {
		return err.Error()
	}
	if err := validatePassword(req.Password); err != nil {
		return err.Error()
	}
	return ""
}

func (s *Server) authSetup(w http.ResponseWriter, r *http.Request) {
	var req setupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, err)
		return
	}
	if msg := req.clean(); msg != "" {
		writeErrorMsg(w, http.StatusBadRequest, msg)
		return
	}

	if _, err := s.auth.Bootstrap(r.Context(), req.Username, req.Email, req.Password); err != nil {
		if errors.Is(err, auth.ErrAlreadyBootstrapped) {
			writeErrorMsg(w, http.StatusConflict, "setup has already been completed")
			return
		}
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}

	user, token, err := s.auth.Login(r.Context(), req.Username, req.Password, clientIP(r), r.UserAgent())
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	slog.Info("setup completed, first admin created", "username", user.Username)
	s.auditEntry(r.Context(), user.ID, "auth.setup", "auth", user.Username, clientIP(r))
	auth.SetSessionCookie(w, token, s.cookieSecure(r), s.auth.SessionTTL())
	writeJSON(w, http.StatusCreated, user)
}

// maxStoredUsernameBytes is generous on purpose: accounts made before
// usernames were limited, or provisioned by SSO, may be longer than what the
// create form accepts today.
const maxStoredUsernameBytes = 512

// tooManyFailures answers 429 and reports true when key is locked out.
func (s *Server) tooManyFailures(w http.ResponseWriter, l *loginLimiter, key string) bool {
	allowed, retryAfter := l.Allowed(key)
	if allowed {
		return false
	}
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retryAfter.Seconds()))))
	writeErrorMsg(w, http.StatusTooManyRequests, "too many failed attempts — try again later")
	return true
}

// confirmPassword checks the signed-in user's own password before a change
// that a borrowed, unlocked browser must not be able to make. It answers the
// request itself when the check fails. Never with a 401: the app reads that
// as "your session ended" and would sign the user out over a typo.
func (s *Server) confirmPassword(w http.ResponseWriter, r *http.Request, password string) bool {
	u := userFromContext(r)
	key := "confirm|" + u.ID
	if s.tooManyFailures(w, s.logins, key) {
		return false
	}
	if _, err := s.auth.VerifyPassword(r.Context(), u.Username, password); err != nil {
		s.logins.RecordFailure(key)
		writeErrorCode(w, http.StatusBadRequest, "wrong_password", "incorrect password")
		return false
	}
	s.logins.RecordSuccess(key)
	return true
}

type changePasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
	// RevokeAPIKeys also ends every API key of the account, for when the
	// change is because somebody else may have had access.
	RevokeAPIKeys bool `json:"revokeApiKeys"`
}

// changeMyPassword lets anyone replace their own password. Every other
// session of the account ends; the one making the change stays.
func (s *Server) changeMyPassword(w http.ResponseWriter, r *http.Request) {
	var req changePasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := validatePassword(req.NewPassword); err != nil {
		writeErrorMsg(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.confirmPassword(w, r, req.CurrentPassword) {
		return
	}
	u := userFromContext(r)
	if err := s.auth.SetPassword(r.Context(), u.ID, req.NewPassword); err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	if _, err := s.auth.RevokeOtherSessions(r.Context(), u.ID, currentSessionToken(r)); err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	if req.RevokeAPIKeys {
		if _, err := s.auth.RevokeAllAPIKeys(r.Context(), u.ID); err != nil {
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	s.audit(r, "auth.password.change", "auth", u.Username)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) authLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, err)
		return
	}

	// No account can have such a name, so there is nothing to check — and
	// nothing worth storing. Recorded in full, these let anyone fill the disk.
	if len(req.Username) > maxStoredUsernameBytes {
		writeErrorMsg(w, http.StatusUnauthorized, "invalid username or password")
		return
	}

	ip := clientIP(r)
	limiterKey := ip + "|" + strings.ToLower(req.Username)
	if s.tooManyFailures(w, s.logins, limiterKey) || s.tooManyFailures(w, s.loginsByIP, ip) {
		slog.Warn("login rate-limited", "remote", ip)
		return
	}

	user, err := s.auth.VerifyPassword(r.Context(), req.Username, req.Password)
	if err != nil {
		s.logins.RecordFailure(limiterKey)
		s.loginsByIP.RecordFailure(ip)
		slog.Warn("login failed", "remote", clientIP(r))
		s.auditEntry(r.Context(), "", "auth.login.failed", "auth", req.Username, clientIP(r))
		writeErrorMsg(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	s.logins.RecordSuccess(limiterKey)

	if user.TOTPEnabled {
		pendingToken := newPendingLogin(user.ID)
		writeJSON(w, http.StatusOK, map[string]string{"requiresTotp": "true", "pendingToken": pendingToken})
		return
	}

	token, err := s.auth.CreateSession(r.Context(), user.ID, clientIP(r), r.UserAgent())
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	slog.Info("login succeeded", "username", user.Username)
	s.auditEntry(r.Context(), user.ID, "auth.login", "auth", user.Username, clientIP(r))
	auth.SetSessionCookie(w, token, s.cookieSecure(r), s.auth.SessionTTL())
	writeJSON(w, http.StatusOK, user)
}

type loginTOTPRequest struct {
	PendingToken string `json:"pendingToken"`
	Code         string `json:"code"`
}

// authLoginTOTP completes the two-step login started by authLogin once the
// caller has proven possession of the user's TOTP device (or a recovery code).
func (s *Server) authLoginTOTP(w http.ResponseWriter, r *http.Request) {
	var req loginTOTPRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, err)
		return
	}
	userID, ok := consumePendingLogin(req.PendingToken)
	if !ok {
		writeErrorMsg(w, http.StatusUnauthorized, "login session expired — sign in again")
		return
	}

	// The pending token is single-use, so each attempt already costs a full
	// password login; this limiter is defense in depth for the same key.
	totpKey := "totp|" + userID
	if s.tooManyFailures(w, s.logins, totpKey) {
		return
	}
	if err := s.auth.VerifyTOTPStep(r.Context(), userID, req.Code); err != nil {
		s.logins.RecordFailure(totpKey)
		slog.Warn("totp verification failed", "userId", userID, "remote", clientIP(r))
		s.auditEntry(r.Context(), userID, "auth.login.totp_failed", "auth", userID, clientIP(r))
		writeErrorMsg(w, http.StatusUnauthorized, "invalid authentication code")
		return
	}
	s.logins.RecordSuccess(totpKey)

	token, err := s.auth.CreateSession(r.Context(), userID, clientIP(r), r.UserAgent())
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	user, err := s.auth.Authenticate(r.Context(), token)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	slog.Info("login succeeded (totp)", "username", user.Username)
	s.auditEntry(r.Context(), user.ID, "auth.login", "auth", user.Username+" (totp)", clientIP(r))
	auth.SetSessionCookie(w, token, s.cookieSecure(r), s.auth.SessionTTL())
	writeJSON(w, http.StatusOK, user)
}

// authLogout revokes the PVECenter session and, only when the admin has opted
// in (Settings → SSO → "Also sign out at the identity provider") and the
// provider supports RP-Initiated Logout, tells the frontend where to send
// the browser next to also end the session at the identity provider (SLO).
// Opt-in, not automatic: the provider must have PVECenter's post-logout
// redirect URL registered first (e.g. Keycloak's "Valid post logout
// redirect URIs") or it rejects the redirect with invalid_redirect_uri —
// enabling this unconditionally for every existing SSO deployment would
// have broken sign-out for anyone who hadn't done that yet.
func (s *Server) authLogout(w http.ResponseWriter, r *http.Request) {
	var idToken string
	if cookie, err := r.Cookie(auth.SessionCookieName); err == nil {
		idToken, _ = s.auth.Logout(r.Context(), cookie.Value)
	}
	if u := userFromContext(r); u != nil {
		slog.Info("logout", "username", u.Username)
		s.audit(r, "auth.logout", "auth", u.Username)
	}
	auth.ClearSessionCookie(w, s.cookieSecure(r))

	if idToken != "" {
		if oidc := s.getOIDC(); oidc != nil && oidc.SingleLogoutEnabled() {
			if endSessionURL, ok := oidc.EndSessionURL(idToken); ok {
				writeJSON(w, http.StatusOK, map[string]string{"logoutUrl": endSessionURL})
				return
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) authMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, userFromContext(r))
}
