package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"pvecenter/internal/auth"
)

type userDTO struct {
	ID        string   `json:"id"`
	Username  string   `json:"username"`
	Email     string   `json:"email"`
	IsAdmin   bool     `json:"isAdmin"`
	TOTP      bool     `json:"totpEnabled"`
	CreatedAt string   `json:"createdAt"`
	Roles     []string `json:"roles"`

	Access auth.Access `json:"access"` // irrelevant for administrators
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.QueryContext(r.Context(), `SELECT id, username, email, is_admin, totp_enabled, created_at, default_access FROM users ORDER BY username`)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}

	byID := map[string]*userDTO{}
	out := []userDTO{}
	for rows.Next() {
		var u userDTO
		var isAdmin, totp int
		var access string
		if err := rows.Scan(&u.ID, &u.Username, &u.Email, &isAdmin, &totp, &u.CreatedAt, &access); err != nil {
			rows.Close()
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
		u.IsAdmin, u.TOTP = isAdmin == 1, totp == 1
		_ = u.Access.Default.UnmarshalText([]byte(access)) // unknown reads as none
		u.Access.Connections = map[string]auth.AccessLevel{}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	rows.Close() // must release the single sqlite connection before issuing the role-assignment query below

	for i := range out {
		byID[out[i].ID] = &out[i]
	}

	roleRows, err := s.db.QueryContext(r.Context(), `
		SELECT ur.user_id, rr.name FROM rbac_user_roles ur JOIN rbac_roles rr ON rr.id = ur.role_id`)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	defer roleRows.Close()
	for roleRows.Next() {
		var userID, roleName string
		if err := roleRows.Scan(&userID, &roleName); err != nil {
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
		if u, ok := byID[userID]; ok {
			u.Roles = append(u.Roles, roleName)
		}
	}
	if err := roleRows.Err(); err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}

	roleRows.Close()

	accessRows, err := s.db.QueryContext(r.Context(), `SELECT user_id, connection_id, level FROM user_connection_access`)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	defer accessRows.Close()
	for accessRows.Next() {
		var userID, connID, name string
		if err := accessRows.Scan(&userID, &connID, &name); err != nil {
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
		var level auth.AccessLevel
		_ = level.UnmarshalText([]byte(name))
		if u, ok := byID[userID]; ok {
			u.Access.Connections[connID] = level
		}
	}
	if err := accessRows.Err(); err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}

	writeJSON(w, http.StatusOK, out)
}

type createUserRequest struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Password string `json:"password"`
	IsAdmin  bool   `json:"isAdmin"`
	RoleID   string `json:"roleId,omitempty"`

	Access *auth.Access `json:"access,omitempty"` // omitted: view everything
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var req createUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, err)
		return
	}
	cleaned := setupRequest{Username: req.Username, Email: req.Email, Password: req.Password}
	if msg := cleaned.clean(); msg != "" {
		writeErrorMsg(w, http.StatusBadRequest, msg)
		return
	}
	req.Username, req.Email = cleaned.Username, cleaned.Email
	if err := s.checkAccess(r, req.Access); err != nil {
		writeErrorMsg(w, http.StatusBadRequest, err.Error())
		return
	}

	var exists int
	if err := s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM users WHERE username = ? OR email = ?`, req.Username, req.Email).Scan(&exists); err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	if exists > 0 {
		writeErrorMsg(w, http.StatusConflict, "a user with that username or email already exists")
		return
	}

	// Validate the role before creating anything, so a bad id can't leave a
	// half-set-up account behind.
	if req.RoleID != "" {
		var roleExists int
		if err := s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM rbac_roles WHERE id = ?`, req.RoleID).Scan(&roleExists); err != nil {
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
		if roleExists == 0 {
			writeErrorMsg(w, http.StatusBadRequest, "unknown role")
			return
		}
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	id := uuid.NewString()
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.db.ExecContext(r.Context(),
		`INSERT INTO users (id, username, email, password_hash, is_admin, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, req.Username, req.Email, string(hash), boolToInt(req.IsAdmin), now, now,
	); err != nil {
		// The pre-check above is inherently racy: a concurrent create can
		// land between it and the INSERT and fail it here. Re-check and
		// report the friendly conflict instead of a 500; anything else is
		// a genuine server fault.
		var nowExists int
		if cerr := s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM users WHERE username = ? OR email = ?`, req.Username, req.Email).Scan(&nowExists); cerr == nil && nowExists > 0 {
			writeErrorMsg(w, http.StatusConflict, "a user with that username or email already exists")
			return
		}
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}

	if req.RoleID != "" {
		if _, err := s.db.ExecContext(r.Context(),
			`INSERT INTO rbac_user_roles (id, user_id, role_id, scope_type, created_at) VALUES (?, ?, ?, 'global', ?)`,
			uuid.NewString(), id, req.RoleID, now,
		); err != nil {
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
	}

	if req.Access != nil {
		if err := saveAccess(s.db, id, *req.Access); err != nil {
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
	}

	s.audit(r, "users.create", "admin", req.Username)
	slog.Info("user created", "id", id, "username", req.Username, "isAdmin", req.IsAdmin)
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

type updateUserRequest struct {
	Email    *string `json:"email,omitempty"`
	Password *string `json:"password,omitempty"`
	IsAdmin  *bool   `json:"isAdmin,omitempty"`
	RoleID   *string `json:"roleId,omitempty"`

	Access *auth.Access `json:"access,omitempty"` // replaces all of it
}

// updateUser edits an existing account: email, password reset, admin flag,
// and role assignment. Only fields the caller sends are changed. Demoting
// the last remaining admin is refused so the instance can never lock
// itself out of administration.
func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req updateUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, err)
		return
	}

	var username string
	var currentAdmin int
	if err := s.db.QueryRowContext(r.Context(), `SELECT username, is_admin FROM users WHERE id = ?`, id).Scan(&username, &currentAdmin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErrorMsg(w, http.StatusNotFound, "user not found")
			return
		}
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}

	if req.IsAdmin != nil && !*req.IsAdmin && currentAdmin == 1 {
		var admins int
		if err := s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM users WHERE is_admin = 1`).Scan(&admins); err != nil {
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
		if admins <= 1 {
			writeErrorMsg(w, http.StatusConflict, "cannot demote the last admin")
			return
		}
	}

	sets := []string{}
	args := []any{}
	set := func(col string, val any) {
		sets = append(sets, col+" = ?")
		args = append(args, val)
	}

	if req.Email != nil {
		email, err := cleanEmail(*req.Email)
		if err != nil {
			writeErrorMsg(w, http.StatusBadRequest, err.Error())
			return
		}
		req.Email = &email
		var exists int
		if err := s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM users WHERE email = ? AND id != ?`, *req.Email, id).Scan(&exists); err != nil {
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
		if exists > 0 {
			writeErrorMsg(w, http.StatusConflict, "another user already uses that email")
			return
		}
		set("email", *req.Email)
	}
	if req.Password != nil {
		if err := validatePassword(*req.Password); err != nil {
			writeErrorMsg(w, http.StatusBadRequest, err.Error())
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(*req.Password), bcrypt.DefaultCost)
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
		set("password_hash", string(hash))
	}
	if req.IsAdmin != nil {
		set("is_admin", boolToInt(*req.IsAdmin))
	}
	// Validate the role before touching anything, so a bad id can't clear
	// the user's existing assignment (the DELETE below runs unconditionally
	// once we get that far).
	if req.RoleID != nil && *req.RoleID != "" {
		var roleExists int
		if err := s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM rbac_roles WHERE id = ?`, *req.RoleID).Scan(&roleExists); err != nil {
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
		if roleExists == 0 {
			writeErrorMsg(w, http.StatusBadRequest, "unknown role")
			return
		}
	}
	if len(sets) == 0 && req.RoleID == nil && req.Access == nil {
		writeErrorMsg(w, http.StatusBadRequest, "no fields to update")
		return
	}
	if err := s.checkAccess(r, req.Access); err != nil {
		writeErrorMsg(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.applyUserUpdate(id, sets, args, req); err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}

	s.audit(r, "users.update", "admin", username)
	if req.Access != nil {
		s.audit(r, "users.access", "admin", username)
	}
	if req.Password != nil {
		s.audit(r, "users.password.reset", "admin", username)
	}
	slog.Info("user updated", "id", id, "username", username)
	w.WriteHeader(http.StatusNoContent)
}

// applyUserUpdate writes a validated update as one unit, so a failure halfway
// can't leave, say, the sessions gone but the old password in place.
func (s *Server) applyUserUpdate(id string, sets []string, args []any, req updateUserRequest) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339)

	if len(sets) > 0 {
		query := "UPDATE users SET " + strings.Join(append(sets, "updated_at = ?"), ", ") + " WHERE id = ?"
		if _, err := tx.Exec(query, append(args, now, id)...); err != nil {
			return err
		}
	}
	if req.Password != nil {
		// A reset is what an admin does about a compromised account, so it
		// has to end every way in: sessions and API keys alike.
		if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE api_keys SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`, now, id); err != nil {
			return err
		}
	}
	if req.Access != nil {
		if err := saveAccess(tx, id, *req.Access); err != nil {
			return err
		}
	}
	if req.RoleID != nil {
		if _, err := tx.Exec(`DELETE FROM rbac_user_roles WHERE user_id = ?`, id); err != nil {
			return err
		}
		if *req.RoleID != "" {
			if _, err := tx.Exec(`INSERT INTO rbac_user_roles (id, user_id, role_id, scope_type, created_at) VALUES (?, ?, ?, 'global', ?)`,
				uuid.NewString(), id, *req.RoleID, now); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// lookupUsername resolves a user id, answering 404 itself when there is none.
func (s *Server) lookupUsername(w http.ResponseWriter, r *http.Request, id string) (string, bool) {
	var username string
	err := s.db.QueryRowContext(r.Context(), `SELECT username FROM users WHERE id = ?`, id).Scan(&username)
	if errors.Is(err, sql.ErrNoRows) {
		writeErrorMsg(w, http.StatusNotFound, "user not found")
		return "", false
	}
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return "", false
	}
	return username, true
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if u := userFromContext(r); u != nil && u.ID == id {
		writeErrorMsg(w, http.StatusBadRequest, "cannot delete your own account")
		return
	}

	var username string
	var isAdmin int
	if err := s.db.QueryRowContext(r.Context(), `SELECT username, is_admin FROM users WHERE id = ?`, id).Scan(&username, &isAdmin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErrorMsg(w, http.StatusNotFound, "user not found")
			return
		}
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	if isAdmin == 1 {
		var admins int
		if err := s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM users WHERE is_admin = 1`).Scan(&admins); err != nil {
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
		if admins <= 1 {
			writeErrorMsg(w, http.StatusConflict, "cannot delete the last admin")
			return
		}
	}

	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM users WHERE id = ?`, id); err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.audit(r, "users.delete", "admin", username)
	slog.Warn("user deleted", "id", id)
	w.WriteHeader(http.StatusNoContent)
}

type roleDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Color       string `json:"color,omitempty"`
	IsSystem    bool   `json:"isSystem"`
}

func (s *Server) listRoles(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.QueryContext(r.Context(), `SELECT id, name, COALESCE(description,''), COALESCE(color,''), is_system FROM rbac_roles ORDER BY name`)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	defer rows.Close()

	out := []roleDTO{}
	for rows.Next() {
		var role roleDTO
		var isSystem int
		if err := rows.Scan(&role.ID, &role.Name, &role.Description, &role.Color, &isSystem); err != nil {
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
		role.IsSystem = isSystem == 1
		out = append(out, role)
	}
	if err := rows.Err(); err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

const (
	auditLogDefaultLimit = 200
	auditLogMaxLimit     = 5000
)

// auditLog returns audit entries, newest first. Optional query parameters:
//
//	from, to — RFC 3339 bounds on when the entry was recorded (from is
//	           inclusive, to is exclusive)
//	limit    — how many entries to return; default 200, capped at 5000
//
// Without these the endpoint could only ever show the latest 200 entries —
// on a busy instance that is less than a day, so anything older was
// unreachable from the UI even though it was still in the database.
func (s *Server) auditLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	limit := auditLogDefaultLimit
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeErrorMsg(w, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		limit = min(n, auditLogMaxLimit)
	}

	// created_at is stored as RFC 3339 in UTC, so normalising the bounds to
	// the same form makes a plain string comparison a correct time comparison.
	query := `
		SELECT a.id, COALESCE(u.username, 'system'), a.action, a.category, COALESCE(a.target,''), COALESCE(a.ip,''), a.created_at
		FROM audit_log a LEFT JOIN users u ON u.id = a.user_id`
	var conds []string
	var args []any
	for _, bound := range []struct{ param, op string }{{"from", ">="}, {"to", "<"}} {
		raw := q.Get(bound.param)
		if raw == "" {
			continue
		}
		ts, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeErrorMsg(w, http.StatusBadRequest, bound.param+" must be an RFC 3339 timestamp")
			return
		}
		conds = append(conds, "a.created_at "+bound.op+" ?")
		args = append(args, ts.UTC().Format(time.RFC3339))
	}
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY a.created_at DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(r.Context(), query, args...)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	defer rows.Close()

	type entry struct {
		ID        string `json:"id"`
		Username  string `json:"username"`
		Action    string `json:"action"`
		Category  string `json:"category"`
		Target    string `json:"target,omitempty"`
		IP        string `json:"ip,omitempty"`
		CreatedAt string `json:"createdAt"`
	}
	out := []entry{}
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.ID, &e.Username, &e.Action, &e.Category, &e.Target, &e.IP, &e.CreatedAt); err != nil {
			s.writeError(w, http.StatusInternalServerError, err)
			return
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// auditStatus reports whether the log itself can be trusted: how long it
// reaches back by policy, and how many entries failed to save since start.
func (s *Server) auditStatus(w http.ResponseWriter, r *http.Request) {
	row, err := s.loadSystemRow(r.Context())
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{
		"writeFailures": s.auditFailures.Load(),
		"retentionDays": int64(row.auditRetentionDays),
	})
}
