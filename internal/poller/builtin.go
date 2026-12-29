package poller

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"pvecenter/internal/connections"
	"pvecenter/internal/events"
	"pvecenter/internal/pve"
)

const (
	nodeOfflineRuleID  = "system-node-offline"
	backupFailedRuleID = "system-backup-failed"

	// failedPollsBeforeDown is how many polls in a row must fail before a
	// connection or a node is declared down. One lost poll is a blip — a
	// restarting pveproxy, a dropped packet — and alerting on it trains
	// people to ignore the alert that matters.
	failedPollsBeforeDown = 2

	// backupAlertWindow bounds how old a failed backup may be and still
	// alert, and how long an alert outlives PVE's (short) task history.
	backupAlertWindow = 7 * 24 * time.Hour
)

// guestTrack is what the evaluator remembers about a guest between polls.
type guestTrack struct {
	status  string
	haState string
	// wentDown is set once the guest is seen going from running to stopped,
	// and cleared when it runs again. A guest that was already stopped when
	// PVECenter first saw it is presumed to be meant that way.
	wentDown bool
}

// checkNodesOffline raises a critical alert for every cluster member PVE
// reports offline. The cluster itself still answers in that case, so neither
// connection health nor any threshold rule notices: an offline node simply
// reads as 0% busy.
func (e *AlertEvaluator) checkNodesOffline(ctx context.Context, conn connections.Info, resources []pve.ClusterResource) {
	present := map[string]bool{}
	for _, res := range resources {
		if res.Type != "node" {
			continue
		}
		resourceID := conn.ID + "|" + res.ID
		present[resourceID] = true
		if res.Status != "offline" {
			delete(e.offlinePolls, resourceID)
			// "unknown" is PVE saying it can't tell, which is no evidence
			// that an offline node came back.
			if res.Status == "online" {
				e.resolveIfActive(ctx, nodeOfflineRuleID, resourceID)
			}
			continue
		}
		e.offlinePolls[resourceID]++
		if e.offlinePolls[resourceID] < failedPollsBeforeDown {
			continue
		}
		e.raiseAlert(ctx, alertInput{
			RuleID: nodeOfflineRuleID, Metric: "node_offline", Conn: conn,
			ResourceID: resourceID, ResourceName: res.Node, Value: 1, Threshold: 1, Severity: "critical",
			Message: fmt.Sprintf("Node %s in %s is offline. Guests on it are down unless HA moved them.", res.Node, conn.Name),
		})
	}
	// A node removed from the cluster is gone for good, not down.
	e.resolveOthers(ctx, nodeOfflineRuleID, conn.ID+"|", func(resourceID string) bool { return present[resourceID] })
}

// checkBackups alerts when the most recent vzdump run for a guest (or, for a
// job covering several guests, on a node) failed, and resolves once a later
// run succeeds.
func (e *AlertEvaluator) checkBackups(ctx context.Context, conn connections.Info, tasks []pve.Task) {
	latest := map[string]pve.Task{}
	for _, t := range tasks {
		t.Normalize()
		if t.Type != "vzdump" || t.EndTime == 0 {
			continue
		}
		key := "node " + t.Node
		if t.ID != "" {
			key = "guest " + t.ID
		}
		if prev, ok := latest[key]; !ok || t.EndTime > prev.EndTime {
			latest[key] = t
		}
	}
	cutoff := time.Now().Add(-backupAlertWindow)
	for key, t := range latest {
		resourceID := conn.ID + "|backup|" + key
		if backupOK(t.Status) {
			e.resolveIfActive(ctx, backupFailedRuleID, resourceID)
			continue
		}
		if time.Unix(t.EndTime, 0).Before(cutoff) {
			continue
		}
		e.raiseAlert(ctx, alertInput{
			RuleID: backupFailedRuleID, Metric: "backup_failed", Conn: conn,
			ResourceID: resourceID, ResourceName: "Backup of " + key, Value: 1, Threshold: 1, Severity: "critical",
			Message: fmt.Sprintf("The last backup of %s on %s failed: %s", key, conn.Name, t.Status),
		})
	}
	// PVE's cluster task list only reaches back so far. An alert that is no
	// longer confirmed by it is kept for the window, then let go.
	if _, err := e.db.ExecContext(ctx, `
		UPDATE alert_instances SET status = 'resolved', resolved_at = ?, updated_at = ?, silenced_until = NULL
		WHERE rule_id = ? AND connection_id = ? AND status IN ('active', 'silenced') AND updated_at < ?`,
		nowRFC3339(), nowRFC3339(), backupFailedRuleID, conn.ID, cutoff.UTC().Format(time.RFC3339)); err != nil {
		slog.Error("alert evaluator: expiring old backup alerts failed", "error", err)
	}
}

// backupOK treats "WARNINGS: n" as success: the archive was written.
func backupOK(status string) bool {
	return status == "OK" || strings.HasPrefix(status, "WARNINGS")
}

// trackGuests compares each guest with the previous poll and publishes
// power and HA state changes. It covers changes made anywhere — in PVECenter,
// in Proxmox's own UI, or by a crash — because it looks at the outcome.
func (e *AlertEvaluator) trackGuests(conn connections.Info, resources []pve.ClusterResource) {
	prev, known := e.guests[conn.ID]
	next := make(map[string]guestTrack, len(resources))
	for _, res := range resources {
		if (res.Type != "qemu" && res.Type != "lxc") || res.Template == 1 {
			continue
		}
		was, seenBefore := prev[res.ID]
		if res.Status != "running" && res.Status != "stopped" {
			// Unknown (its node is offline): keep what was last certain.
			if seenBefore {
				next[res.ID] = was
			}
			continue
		}
		cur := guestTrack{status: res.Status, haState: res.HAState}
		cur.wentDown = res.Status == "stopped" && (was.wentDown || was.status == "running")
		next[res.ID] = cur
		if !known || !seenBefore {
			continue // nothing to compare with
		}
		payload := func(from, to string) map[string]any {
			return map[string]any{
				"connectionName": conn.Name, "guestName": res.Name, "guestType": res.Type,
				"vmid": res.VMID, "node": res.Node, "from": from, "to": to,
			}
		}
		if was.status != cur.status {
			e.publish(events.Event{Type: events.TypeGuestPowerChanged, ConnectionID: conn.ID, ResourceID: res.ID, Payload: payload(was.status, cur.status)})
		}
		if was.haState != cur.haState {
			e.publish(events.Event{Type: events.TypeHAStatusChanged, ConnectionID: conn.ID, ResourceID: res.ID, Payload: payload(was.haState, cur.haState)})
		}
	}
	e.guests[conn.ID] = next
}

// trackTasks publishes task.completed for every task that finished since the
// previous poll. The first poll only takes note of what already finished.
func (e *AlertEvaluator) trackTasks(conn connections.Info, tasks []pve.Task) {
	prev, known := e.finishedTasks[conn.ID]
	next := make(map[string]bool, len(tasks))
	for _, t := range tasks {
		if t.EndTime == 0 {
			continue
		}
		next[t.UPID] = true
		if !known || prev[t.UPID] {
			continue
		}
		t.Normalize()
		e.publish(events.Event{
			Type: events.TypeTaskCompleted, ConnectionID: conn.ID, ResourceID: t.UPID,
			Payload: map[string]any{
				"connectionName": conn.Name, "upid": t.UPID, "node": t.Node, "taskType": t.Type,
				"targetId": t.ID, "user": t.User, "status": t.Status, "success": backupOK(t.Status),
				"startTime": t.StartTime, "endTime": t.EndTime,
			},
		})
	}
	e.finishedTasks[conn.ID] = next
}

// resolveOthers resolves the open alerts of one built-in rule under a
// resource-id prefix that keep does not vouch for.
func (e *AlertEvaluator) resolveOthers(ctx context.Context, ruleID, prefix string, keep func(resourceID string) bool) {
	for _, resourceID := range e.openResources(ctx, ruleID) {
		if strings.HasPrefix(resourceID, prefix) && !keep(resourceID) {
			e.resolveIfActive(ctx, ruleID, resourceID)
		}
	}
}

// openResources lists the resource ids a rule currently has open alerts for.
func (e *AlertEvaluator) openResources(ctx context.Context, ruleID string) []string {
	rows, err := e.db.QueryContext(ctx,
		`SELECT resource_id FROM alert_instances WHERE rule_id = ? AND status IN ('active', 'silenced')`, ruleID)
	if err != nil {
		slog.Error("alert evaluator: listing active instances failed", "rule", ruleID, "error", err)
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			slog.Error("alert evaluator: scanning instances failed", "rule", ruleID, "error", err)
			return nil
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		slog.Error("alert evaluator: iterating instances failed", "rule", ruleID, "error", err)
		return nil
	}
	return out
}

// resolveDeletedConnections closes alerts of connections that no longer
// exist. Nothing polls those any more, so nothing else ever would.
func (e *AlertEvaluator) resolveDeletedConnections(ctx context.Context) {
	if _, err := e.db.ExecContext(ctx, `
		UPDATE alert_instances SET status = 'resolved', resolved_at = ?, updated_at = ?, silenced_until = NULL
		WHERE status IN ('active', 'silenced') AND connection_id NOT IN (SELECT id FROM connections)`,
		nowRFC3339(), nowRFC3339()); err != nil {
		slog.Error("alert evaluator: resolving alerts of deleted connections failed", "error", err)
	}
}

func nowRFC3339() string { return time.Now().UTC().Format(time.RFC3339) }
