package api

import (
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"

	"pvecenter/internal/auth"
)

// Path parts a non-manager may use when changing something. Strict on
// purpose: no escapes and no "..", so what was checked here is what reaches
// Proxmox.
const (
	guestPath = `/guests/(qemu|lxc)/[A-Za-z0-9][A-Za-z0-9.-]*/[0-9]+`
	snapName  = `[A-Za-z][A-Za-z0-9_-]*`
)

// operatorChanges lists what an operator may do, relative to
// /connections/{id}. Any other change takes a manager, so a route added
// later is closed until it is deliberately listed here.
var operatorChanges = []struct {
	method string
	path   *regexp.Regexp
}{
	{http.MethodPost, regexp.MustCompile(`^` + guestPath + `/power/[a-z]+/?$`)},
	{http.MethodPost, regexp.MustCompile(`^` + guestPath + `/(console|shell|sendkey)/?$`)},
	{http.MethodPost, regexp.MustCompile(`^` + guestPath + `/snapshots/?$`)},
	{http.MethodPost, regexp.MustCompile(`^` + guestPath + `/snapshots/` + snapName + `/rollback/?$`)},
	{http.MethodDelete, regexp.MustCompile(`^` + guestPath + `/snapshots/` + snapName + `/?$`)},
	{http.MethodPost, regexp.MustCompile(`^` + guestPath + `/agent/(ping|shutdown)/?$`)},
	{http.MethodPost, regexp.MustCompile(`^/cluster/backup-jobs/run/?$`)},
}

func isRead(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// connectionAccess guards everything under /connections/{id}. Reading takes
// viewer, changing takes operator or manager. The connection's own settings
// are PVECenter's, not Proxmox's, and stay with administrators.
func (s *Server) connectionAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, connID := userFromContext(r), chi.URLParam(r, "id")
		level := u.AccessTo(connID)
		if level < auth.AccessViewer {
			// The same answer as for one that doesn't exist: which clusters
			// there are is itself something they weren't given.
			writeErrorMsg(w, http.StatusNotFound, "connection not found")
			return
		}
		if isRead(r.Method) || u.IsAdmin {
			next.ServeHTTP(w, r)
			return
		}
		_, rest, found := strings.Cut(r.URL.EscapedPath(), "/connections/"+connID)
		if !found || strings.Trim(rest, "/") == "" {
			writeErrorMsg(w, http.StatusForbidden, "admin access required for this operation")
			return
		}
		need := auth.AccessManager
		for _, op := range operatorChanges {
			if op.method == r.Method && op.path.MatchString(rest) {
				need = auth.AccessOperator
				break
			}
		}
		if level < need {
			writeAccessError(w, need)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeAccessError(w http.ResponseWriter, need auth.AccessLevel) {
	writeErrorCode(w, http.StatusForbidden, "access_level", "this needs "+need.String()+" access to the cluster — ask an administrator")
}

// requireManager is for reads under /connections/{id} that expose more than
// a viewer should see: logs, certificates, exports, files from backups.
func (s *Server) requireManager(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if userFromContext(r).AccessTo(chi.URLParam(r, "id")) < auth.AccessManager {
			writeAccessError(w, auth.AccessManager)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireOperatorSomewhere turns away people who can't operate anything. The
// handler behind it still checks the connections the request is about.
func (s *Server) requireOperatorSomewhere(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if userFromContext(r).HighestAccess() < auth.AccessOperator {
			writeAccessError(w, auth.AccessOperator)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// visibleClause restricts a query on column (a connection id) to what the
// user may see. It is added with AND, and is "1 = 1" when nothing is hidden.
// It has to be in the query: filtering afterwards would break LIMIT.
func visibleClause(u *auth.User, column string) (string, []any) {
	if u != nil && u.IsAdmin {
		return "1 = 1", nil
	}
	var listed []any
	byDefault := u != nil && u.Access.Default >= auth.AccessViewer
	if u != nil {
		for connID, level := range u.Access.Connections {
			if (level >= auth.AccessViewer) != byDefault {
				listed = append(listed, connID)
			}
		}
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(listed)), ",")
	switch {
	case byDefault && len(listed) == 0:
		return "1 = 1", nil
	case byDefault:
		return column + " NOT IN (" + marks + ")", listed
	case len(listed) == 0:
		return "1 = 0", nil
	default:
		return column + " IN (" + marks + ")", listed
	}
}

// accessWriter is what *store.DB and *store.Tx have in common.
type accessWriter interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// saveAccess replaces an account's rights.
func saveAccess(db accessWriter, userID string, a auth.Access) error {
	if _, err := db.Exec(`UPDATE users SET default_access = ? WHERE id = ?`, a.Default.String(), userID); err != nil {
		return err
	}
	if _, err := db.Exec(`DELETE FROM user_connection_access WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for connID, level := range a.Connections {
		if _, err := db.Exec(`INSERT INTO user_connection_access (user_id, connection_id, level) VALUES (?, ?, ?)`, userID, connID, level.String()); err != nil {
			return err
		}
	}
	return nil
}

// checkAccess refuses rights on connections that don't exist.
func (s *Server) checkAccess(r *http.Request, a *auth.Access) error {
	if a == nil {
		return nil
	}
	for connID := range a.Connections {
		var n int
		if err := s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM connections WHERE id = ?`, connID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return errors.New("access was given to a connection that doesn't exist")
		}
	}
	return nil
}
