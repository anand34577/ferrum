package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"ferrum/internal/services"
	"github.com/go-chi/chi/v5"
)

func (s *Server) ConfigureServices(specs []services.Spec) {
	s.services = services.New(specs, func(ctx context.Context, title, message string) {
		for _, err := range s.Notifier().Notify(ctx, title, message) {
			slog.Warn("service notification failed", "error", err)
		}
	})
}
func (s *Server) RunServices(ctx context.Context) {
	if s.services != nil {
		s.services.Run(ctx)
	}
}

func (s *Server) listServices(w http.ResponseWriter, r *http.Request) {
	rows := []services.Status{}
	if s.services == nil {
		writeJSON(w, http.StatusOK, rows)
		return
	}
	u := userFromContext(r)
	connections, err := s.connections.List(r.Context())
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	visible := map[string]bool{}
	for _, c := range connections {
		visible[c.ID] = u.CanSee(c.ID)
	}
	for _, row := range s.services.List() {
		if !u.IsAdmin && (row.ConnectionID == "" || !visible[row.ConnectionID]) {
			continue
		}
		// Only authenticated admin sessions may invoke local fixed actions.
		if !u.IsAdmin {
			row.Actions = []string{}
		}
		rows = append(rows, row)
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *Server) serviceAction(w http.ResponseWriter, r *http.Request) {
	if s.services == nil {
		writeErrorMsg(w, http.StatusNotFound, "service not found")
		return
	}
	id, action := chi.URLParam(r, "id"), chi.URLParam(r, "action")
	userID, ip := userFromContext(r).ID, clientIP(r)
	err := s.services.Start(id, action, func(outcome string) {
		s.auditEntry(context.Background(), userID, "service."+action+"."+outcome, "service", id, ip)
	})
	if errors.Is(err, services.ErrAction) {
		writeErrorMsg(w, http.StatusNotFound, "service action not configured")
		return
	}
	if errors.Is(err, services.ErrBusy) {
		writeErrorMsg(w, http.StatusConflict, "another service operation is running")
		return
	}
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.audit(r, "service."+action+".requested", "service", id)
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "accepted"})
}
