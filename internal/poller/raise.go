package poller

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"pvecenter/internal/connections"
	"pvecenter/internal/events"
)

// IsSystemRule reports whether a rule id belongs to one of the built-in
// checks. They share the alert tables with admin-defined threshold rules but
// are evaluated, reconciled and resolved by their own code, and are not
// editable. Both spellings exist: the orphan-disk rule predates the hyphen.
func IsSystemRule(id string) bool {
	return strings.HasPrefix(id, "system-") || strings.HasPrefix(id, "system.")
}

// alertInput is one breach of one rule by one resource.
type alertInput struct {
	RuleID, Metric           string
	Conn                     connections.Info
	ResourceID, ResourceName string
	Value, Threshold         float64
	Severity                 string
	Message                  string

	// Escalates re-announces an alert already open as a warning when it
	// turns critical (a certificate going from 30 days left to 7).
	Escalates bool
	// NoEmail records the alert and publishes the event without sending
	// Gotify/SMTP — for checks that can raise hundreds at once.
	NoEmail bool
}

// raiseAlert opens the alert for (rule, resource), or refreshes the one
// already open, and announces it only when it is news: a new incident, one
// that fires again after resolving, or an escalation. Every alert goes
// through here, so all of them reach the UI, webhooks and email alike.
func (e *AlertEvaluator) raiseAlert(ctx context.Context, in alertInput) {
	now := time.Now().UTC().Format(time.RFC3339)
	var prevStatus, prevSeverity string
	// isNew must be answered by ErrNoRows specifically: any other lookup
	// error is unknown state, so the whole upsert is skipped rather than
	// risking a spurious "alert triggered" notification for an existing row.
	err := e.db.QueryRowContext(ctx, `SELECT status, severity FROM alert_instances WHERE rule_id = ? AND resource_id = ?`, in.RuleID, in.ResourceID).Scan(&prevStatus, &prevSeverity)
	isNew := errors.Is(err, sql.ErrNoRows)
	if err != nil && !isNew {
		slog.Error("alert evaluator: checking for an existing instance failed", "rule", in.RuleID, "resource", in.ResourceID, "error", err)
		return
	}
	// The instance row is reused for the life of a (rule, resource) pair, so
	// "the row exists" is not "this incident was already announced": a
	// resolved alert that breaches again is a new incident.
	announce := isNew || prevStatus == "resolved" ||
		(in.Escalates && prevStatus == "active" && prevSeverity != "critical" && in.Severity == "critical")

	// Atomic upsert: the unique (rule_id, resource_id) constraint decides
	// insert vs update in one statement, so a racing evaluator can't create
	// duplicates. Silence is preserved across updates.
	if _, err := e.db.ExecContext(ctx, `
		INSERT INTO alert_instances (id, rule_id, connection_id, connection_name, resource_id, resource_name, metric, value, threshold, severity, status, triggered_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?, ?)
		ON CONFLICT (rule_id, resource_id) DO UPDATE SET
			value = excluded.value,
			threshold = excluded.threshold,
			severity = excluded.severity,
			updated_at = excluded.updated_at,
			connection_name = excluded.connection_name,
			resource_name = excluded.resource_name,
			triggered_at = CASE WHEN alert_instances.status = 'resolved' THEN excluded.triggered_at ELSE alert_instances.triggered_at END,
			resolved_at = NULL,
			status = CASE WHEN alert_instances.status = 'silenced' THEN 'silenced' ELSE 'active' END`,
		uuid.NewString(), in.RuleID, in.Conn.ID, in.Conn.Name, in.ResourceID, in.ResourceName, in.Metric, in.Value, in.Threshold, in.Severity, now, now,
	); err != nil {
		slog.Error("alert evaluator: persisting instance failed", "rule", in.RuleID, "error", err)
		return
	}
	if !announce {
		return
	}
	slog.Warn("alert triggered", "rule", in.Metric, "connection", in.Conn.Name, "resource", in.ResourceName, "value", in.Value, "threshold", in.Threshold, "severity", in.Severity)
	e.publish(events.Event{
		Type:         events.TypeAlertTriggered,
		ConnectionID: in.Conn.ID,
		ResourceID:   in.ResourceID,
		Payload: map[string]any{
			"ruleId":         in.RuleID,
			"metric":         in.Metric,
			"connectionName": in.Conn.Name,
			"resourceName":   in.ResourceName,
			"value":          in.Value,
			"threshold":      in.Threshold,
			"severity":       in.Severity,
			"message":        in.Message,
		},
	})
	if !in.NoEmail {
		e.send(in.Conn.ID, "["+strings.ToUpper(in.Severity)+"] "+in.ResourceName, in.Message)
	}
}

// publish puts evt on the bus, if one is attached.
func (e *AlertEvaluator) publish(evt events.Event) {
	if e.bus != nil {
		e.bus.Publish(evt)
	}
}

// send hands a notification to Gotify/SMTP without blocking the poll. It
// runs on a background context, not the tick's: that one may already be near
// its deadline by the time an SMTP round trip would need it.
func (e *AlertEvaluator) send(connID, title, message string) {
	if e.notifier == nil {
		return
	}
	emails := e.optedInEmails(context.Background(), connID)
	go func() {
		e.notifySem <- struct{}{}
		defer func() { <-e.notifySem }()
		for _, err := range e.notifier.Notify(context.Background(), title, message, emails...) {
			slog.Error("alert notification failed", "error", err)
		}
	}()
}
