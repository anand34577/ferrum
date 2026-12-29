package poller

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"pvecenter/internal/connections"
	"pvecenter/internal/pve"
	"pvecenter/internal/store"
)

// lifecycleFanoutLimit bounds how many connections the sweep touches at
// once — same reasoning as the alert evaluator's own limit.
const lifecycleFanoutLimit = 8

// orphanDiskRuleID is a fixed, well-known alert_rules row the orphan-disk
// check upserts its findings against, the same way a metric threshold rule
// does for the regular alert evaluator — except this rule is system-managed
// (created by the sweep itself, not the admin) so its id is a constant
// rather than a generated uuid.
const orphanDiskRuleID = "system.orphan-disk"

// retainTagPattern matches a guest tag of the form "retain:<N>d" (e.g.
// "retain:7d") — the one tag convention this sweep understands. PVE tags on
// a guest are semicolon-separated in current versions, comma-separated in
// older ones; both are accepted here.
var retainTagPattern = regexp.MustCompile(`^retain:(\d+)d$`)

// LifecycleEvaluator periodically (a) sweeps guest snapshots past their
// retention window (per-guest "retain:<N>d" tag, or a fleet-wide default —
// dry-run until the admin explicitly enables enforcement) and (b) flags
// storage volumes that no guest's config references any more as low-severity
// alerts. Both passes are read-heavy and only the retention sweep ever
// deletes anything, and only once enforcement is turned on.
type LifecycleEvaluator struct {
	db     *store.DB
	conns  *connections.Resolver
	alerts *AlertEvaluator // raises and resolves the orphan-disk alerts
}

func NewLifecycleEvaluator(db *store.DB, conns *connections.Resolver) *LifecycleEvaluator {
	return &LifecycleEvaluator{db: db, conns: conns, alerts: NewAlertEvaluator(db, conns)}
}

// SetAlerts makes the sweep raise its alerts through the running alert
// evaluator, so they reach the same event stream and webhooks as the rest.
func (e *LifecycleEvaluator) SetAlerts(a *AlertEvaluator) {
	e.alerts = a
}

// Run blocks, evaluating both policies every interval until ctx is canceled.
func (e *LifecycleEvaluator) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	e.evaluateOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.evaluateOnce(ctx)
		}
	}
}

type lifecycleSettings struct {
	retentionDays int
	enforce       bool
}

func (e *LifecycleEvaluator) loadSettings(ctx context.Context) lifecycleSettings {
	var s lifecycleSettings
	var enforce int
	err := e.db.QueryRowContext(ctx, `SELECT retention_days, enforce FROM lifecycle_settings WHERE id = 1`).
		Scan(&s.retentionDays, &enforce)
	if err != nil && err != sql.ErrNoRows {
		slog.Error("lifecycle evaluator: loading settings failed", "error", err)
	}
	s.enforce = enforce == 1
	return s
}

func (e *LifecycleEvaluator) evaluateOnce(ctx context.Context) {
	settings := e.loadSettings(ctx)

	conns, err := e.conns.List(ctx)
	if err != nil {
		slog.Error("lifecycle evaluator: listing connections failed", "error", err)
		return
	}

	e.ensureOrphanDiskRule(ctx)

	var wg sync.WaitGroup
	sem := make(chan struct{}, lifecycleFanoutLimit)
	for _, conn := range conns {
		if conn.Type == "pbs" {
			// The retention sweep drives PVE APIs (snapshots, vzdump
			// listings); PBS remotes have no part in it, so skip them up
			// front rather than logging an unreachable warning every tick.
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(conn connections.Info) {
			defer wg.Done()
			defer func() { <-sem }()

			// fetchClusterResources retries once on a 401 (fresh login), so
			// a ticket that expired mid-sweep can't skip a connection's
			// retention pass.
			resources, err := fetchClusterResources(ctx, e.conns, conn.ID)
			if err != nil {
				slog.Warn("lifecycle evaluator: fetching cluster resources failed, skipping", "connectionId", conn.ID, "name", conn.Name, "error", err)
				return
			}
			client, err := e.conns.ClientFor(ctx, conn.ID)
			if err != nil {
				slog.Warn("lifecycle evaluator: connection unreachable, skipping", "connectionId", conn.ID, "name", conn.Name, "error", err)
				return
			}

			e.sweepRetention(ctx, client, conn, resources, settings)

			e.checkOrphanDisks(ctx, client, conn, resources)
		}(conn)
	}
	wg.Wait()

	e.pruneActivityLogs(ctx)
}

const (
	// retainedActivityRows caps the append-only tables whose rows only have
	// short-term interest.
	retainedActivityRows = 10000
	// Failed sign-ins are the one kind of audit entry anybody can create
	// without an account, so they get their own small allowance. Counted
	// together with the rest, an outsider could push an administrator's
	// actions out of the log just by guessing passwords.
	retainedFailedLogins = 5000
	// maxAuditRows is a disk-space backstop far above what administrators
	// produce, not a policy; the policy is the configured number of days.
	maxAuditRows = 500000

	defaultAuditRetentionDays = 365
)

const failedLoginActions = `('auth.login.failed', 'auth.login.totp_failed')`

// pruneActivityLogs bounds the append-only activity tables. Best-effort: a
// failure is logged, never fails the sweep.
func (e *LifecycleEvaluator) pruneActivityLogs(ctx context.Context) {
	exec := func(what, query string, args ...any) {
		if _, err := e.db.ExecContext(ctx, query, args...); err != nil {
			slog.Error("lifecycle evaluator: pruning activity log failed", "table", what, "error", err)
		}
	}
	for _, table := range []string{"ai_tool_calls", "lifecycle_actions"} {
		// Table names come from the fixed list above, never user input.
		exec(table, fmt.Sprintf(
			`DELETE FROM %s WHERE id NOT IN (SELECT id FROM %s ORDER BY created_at DESC LIMIT ?)`, table, table,
		), retainedActivityRows)
	}

	days := defaultAuditRetentionDays
	if err := e.db.QueryRowContext(ctx, `SELECT audit_retention_days FROM system_settings WHERE id = 1`).Scan(&days); err != nil && !errors.Is(err, sql.ErrNoRows) {
		slog.Error("lifecycle evaluator: loading audit retention failed, keeping everything", "error", err)
		return
	}
	cutoff := time.Now().AddDate(0, 0, -days).UTC().Format(time.RFC3339)
	exec("audit_log", `DELETE FROM audit_log WHERE created_at < ?`, cutoff)
	exec("audit_log", `DELETE FROM audit_log WHERE action IN `+failedLoginActions+` AND id NOT IN (
		SELECT id FROM audit_log WHERE action IN `+failedLoginActions+` ORDER BY created_at DESC LIMIT ?)`, retainedFailedLogins)
	exec("audit_log", `DELETE FROM audit_log WHERE id IN (
		SELECT id FROM audit_log ORDER BY created_at DESC LIMIT 1000000 OFFSET ?)`, maxAuditRows)
}

// --- Snapshot retention sweep ---

func tagRetentionDays(tags string) (int, bool) {
	for _, tag := range strings.FieldsFunc(tags, func(r rune) bool { return r == ';' || r == ',' }) {
		tag = strings.TrimSpace(tag)
		m := retainTagPattern.FindStringSubmatch(tag)
		if m == nil {
			continue
		}
		if days, err := strconv.Atoi(m[1]); err == nil && days > 0 {
			return days, true
		}
	}
	return 0, false
}

func (e *LifecycleEvaluator) sweepRetention(ctx context.Context, client *pve.Client, conn connections.Info, resources []pve.ClusterResource, settings lifecycleSettings) {
	started := nowRFC3339()
	previewed := map[string]bool{} // dry-run rows confirmed by this sweep
	complete := true
	for _, res := range resources {
		if res.Type != "qemu" && res.Type != "lxc" {
			continue
		}
		if res.Template == 1 {
			continue // templates aren't running guests with a snapshot lifecycle to manage
		}

		days, tagged := tagRetentionDays(res.Tags)
		if !tagged {
			days = settings.retentionDays
		}
		if days <= 0 {
			continue // no policy applies to this guest
		}

		snaps, err := client.ListSnapshots(ctx, res.Type, res.Node, res.VMID)
		if err != nil {
			slog.Warn("lifecycle evaluator: listing snapshots failed", "connectionId", conn.ID, "node", res.Node, "vmid", res.VMID, "error", err)
			complete = false
			continue
		}

		for _, snap := range snapshotsToRetire(snaps, days, time.Now()) {
			if ctx.Err() != nil {
				return
			}
			if id := e.retireSnapshot(ctx, client, conn, res, snap, days, settings.enforce); id != "" {
				previewed[id] = true
			}
		}
	}
	if complete {
		e.dropStalePreviews(ctx, conn.ID, started, previewed)
	}
}

// dropStalePreviews removes dry-run entries this sweep did not repeat: the
// snapshot is gone, was given a longer retention, or was really deleted.
// What remains is what enforcement would do now. Entries for deletions that
// were carried out are history and are never touched here.
func (e *LifecycleEvaluator) dropStalePreviews(ctx context.Context, connID, started string, keep map[string]bool) {
	rows, err := e.db.QueryContext(ctx, `SELECT id FROM lifecycle_actions WHERE connection_id = ? AND dry_run = 1 AND created_at <= ?`, connID, started)
	if err != nil {
		slog.Error("lifecycle evaluator: listing previous previews failed", "error", err)
		return
	}
	var stale []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil && !keep[id] {
			stale = append(stale, id)
		}
	}
	rows.Close() // sqlite has a single connection: release it before deleting
	for _, id := range stale {
		if _, err := e.db.ExecContext(ctx, `DELETE FROM lifecycle_actions WHERE id = ?`, id); err != nil {
			slog.Error("lifecycle evaluator: removing a previous preview failed", "error", err)
			return
		}
	}
}

// snapshotsToRetire is the pure comparison behind the retention sweep: given
// a guest's snapshots and its effective retention window, which ones are
// past it. "current" is a pseudo-entry PVE includes representing the
// guest's live state, not an actual snapshot — SnapTime is 0 for it, which
// also naturally excludes it from the age check, but it's skipped
// explicitly for clarity.
func snapshotsToRetire(snaps []pve.Snapshot, retentionDays int, now time.Time) []pve.Snapshot {
	if retentionDays <= 0 {
		return nil
	}
	cutoff := now.Add(-time.Duration(retentionDays) * 24 * time.Hour)
	var out []pve.Snapshot
	for _, snap := range snaps {
		if snap.Name == "current" || snap.SnapTime == 0 {
			continue
		}
		if time.Unix(snap.SnapTime, 0).Before(cutoff) {
			out = append(out, snap)
		}
	}
	return out
}

// snapshotDeleteTimeout bounds the wait for one deletion. Merging a large
// snapshot back can take many minutes; past this the outcome is recorded as
// unknown and the next sweep looks again.
const snapshotDeleteTimeout = 15 * time.Minute

// taskPollInterval is how often a running deletion is checked. A variable
// so tests don't have to wait for it.
var taskPollInterval = 2 * time.Second

// retireSnapshot deletes one snapshot past its retention, or in dry-run mode
// notes that it would. It returns the id of the dry-run entry, if any.
func (e *LifecycleEvaluator) retireSnapshot(ctx context.Context, client *pve.Client, conn connections.Info, res pve.ClusterResource, snap pve.Snapshot, retentionDays int, enforce bool) string {
	name := res.Name
	if name == "" {
		name = fmt.Sprintf("%s/%d", res.Type, res.VMID)
	}
	age := time.Since(time.Unix(snap.SnapTime, 0)).Round(time.Hour)
	act := lifecycleAction{
		conn: conn, res: res, guestName: name, action: "snapshot.delete", subject: snap.Name, status: "ok",
		detail: fmt.Sprintf("snapshot %q is %d day(s) old, past the %d-day retention window", snap.Name, int(age.Hours()/24), retentionDays),
	}
	if !enforce {
		return e.logPreview(ctx, act)
	}

	log := slog.With("connectionId", conn.ID, "node", res.Node, "vmid", res.VMID, "snapshot", snap.Name)
	upid, err := client.DeleteSnapshot(ctx, res.Type, res.Node, res.VMID, snap.Name)
	if err == nil {
		// PVE only queued the work so far. Waiting for the verdict also
		// keeps deletions on one guest from colliding on its lock.
		err = waitForTask(ctx, client, res.Node, upid, snapshotDeleteTimeout)
	}
	switch {
	case errors.Is(err, errTaskUnfinished):
		act.status, act.err = "pending", err.Error()
		log.Warn("lifecycle evaluator: snapshot deletion still running", "upid", upid)
	case err != nil:
		act.status, act.err = "error", err.Error()
		log.Error("lifecycle evaluator: deleting snapshot failed", "error", err)
	default:
		log.Info("lifecycle evaluator: snapshot deleted (retention)", "age", age)
	}
	e.logAction(ctx, act)
	return ""
}

var errTaskUnfinished = errors.New("Proxmox was still working on this when PVECenter stopped waiting; the next sweep will check again")

// waitForTask blocks until a PVE task finishes and returns its failure, if
// any. One failed status read doesn't mean the task failed, so those are
// retried until the deadline.
func waitForTask(ctx context.Context, client *pve.Client, node, upid string, limit time.Duration) error {
	if upid == "" {
		return nil // answered synchronously
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	ticker := time.NewTicker(taskPollInterval)
	defer ticker.Stop()
	for {
		if task, err := client.TaskStatus(ctx, node, upid); err == nil && task.Status != "running" {
			if backupOK(task.Status) {
				return nil
			}
			return fmt.Errorf("the Proxmox task failed: %s", task.Status)
		}
		select {
		case <-ctx.Done():
			return errTaskUnfinished
		case <-ticker.C:
		}
	}
}

// lifecycleAction is one row of lifecycle_actions.
type lifecycleAction struct {
	conn                    connections.Info
	res                     pve.ClusterResource
	guestName               string
	action, subject, detail string
	dryRun                  bool
	status, err             string
}

// logPreview records what enforcement would do, once per snapshot: a sweep
// that finds the same one again refreshes its entry.
func (e *LifecycleEvaluator) logPreview(ctx context.Context, a lifecycleAction) string {
	a.dryRun = true
	var id string
	err := e.db.QueryRowContext(ctx, `
		SELECT id FROM lifecycle_actions
		WHERE dry_run = 1 AND connection_id = ? AND guest_type = ? AND vmid = ? AND action = ? AND subject = ?`,
		a.conn.ID, a.res.Type, a.res.VMID, a.action, a.subject).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return e.logAction(ctx, a)
	}
	if err == nil {
		_, err = e.db.ExecContext(ctx, `UPDATE lifecycle_actions SET detail = ?, node = ?, guest_name = ?, connection_name = ? WHERE id = ?`,
			a.detail, a.res.Node, a.guestName, a.conn.Name, id)
	}
	if err != nil {
		slog.Error("lifecycle evaluator: refreshing a preview failed", "error", err)
	}
	return id
}

func (e *LifecycleEvaluator) logAction(ctx context.Context, a lifecycleAction) string {
	id := uuid.NewString()
	// A sweep cut short by shutdown must still record what it already did.
	if _, err := e.db.ExecContext(context.WithoutCancel(ctx), `
		INSERT INTO lifecycle_actions (id, connection_id, connection_name, guest_type, node, vmid, guest_name, action, subject, detail, dry_run, status, error, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, a.conn.ID, a.conn.Name, a.res.Type, a.res.Node, a.res.VMID, a.guestName, a.action, a.subject, a.detail, boolToInt(a.dryRun), a.status, nullableString(a.err), nowRFC3339(),
	); err != nil {
		slog.Error("lifecycle evaluator: recording action failed", "error", err)
	}
	return id
}

// --- Orphaned disk detection ---

// checkOrphanDisks compares every storage's content listing against every
// guest's volumes on this connection and raises an alert for each volume no
// guest refers to.
//
// People delete disks because of this alert, so a false one is worse than
// none: if any guest's config can't be read, nothing on this connection is
// judged at all this time round, in either direction.
func (e *LifecycleEvaluator) checkOrphanDisks(ctx context.Context, client *pve.Client, conn connections.Info, resources []pve.ClusterResource) {
	referenced := map[string]bool{}
	guests := map[int]pve.ClusterResource{}
	type storageRef struct{ node, storage string }
	var storages []storageRef
	seenStorage := map[string]bool{}

	for _, res := range resources {
		switch res.Type {
		case "qemu", "lxc":
			guests[res.VMID] = res
			cfg, err := client.GuestConfig(ctx, res.Type, res.Node, res.VMID)
			if err != nil {
				slog.Warn("lifecycle evaluator: a guest's config can't be read, skipping the orphan-disk check for this connection", "connectionId", conn.ID, "node", res.Node, "vmid", res.VMID, "error", err)
				return
			}
			for _, volID := range cfg.Volumes() {
				referenced[volID] = true
			}
		case "storage":
			key := res.Node + "|" + res.Storage
			if res.Storage != "" && !seenStorage[key] {
				seenStorage[key] = true
				storages = append(storages, storageRef{node: res.Node, storage: res.Storage})
			}
		}
	}

	candidates := map[string]pve.StorageContentItem{}
	unread := map[string]bool{} // storages at least one node couldn't list
	for _, st := range storages {
		items, err := client.StorageContent(ctx, st.node, st.storage)
		if err != nil {
			unread[st.storage] = true
			slog.Warn("lifecycle evaluator: listing storage content failed", "connectionId", conn.ID, "node", st.node, "storage", st.storage, "error", err)
			continue
		}
		for _, item := range orphanedVolumes(referenced, items) {
			candidates[item.VolID] = item
		}
	}

	// What's left may still be held by a snapshot of the guest it is named
	// after. Checked only for those guests: it costs a call per snapshot.
	checked := map[int]bool{}
	for _, item := range candidates {
		guest, exists := guests[item.VMID]
		if !exists || checked[item.VMID] {
			continue
		}
		checked[item.VMID] = true
		held, err := snapshotVolumes(ctx, client, guest)
		if err != nil {
			slog.Warn("lifecycle evaluator: a guest's snapshots can't be read, skipping the orphan-disk check for this connection", "connectionId", conn.ID, "node", guest.Node, "vmid", guest.VMID, "error", err)
			return
		}
		for _, volID := range held {
			referenced[volID] = true
		}
	}

	prefix := conn.ID + "|"
	seen := map[string]bool{}
	for volID, item := range candidates {
		if referenced[volID] {
			continue
		}
		seen[prefix+volID] = true
		e.alerts.raiseAlert(ctx, alertInput{
			RuleID: orphanDiskRuleID, Metric: "storage_orphan_disk", Conn: conn,
			ResourceID: prefix + volID, ResourceName: volID, Value: float64(item.Size), Severity: "warning",
			Message: fmt.Sprintf("Volume %s on %s isn't used by any guest there. Check before deleting it: another cluster may share this storage.", volID, conn.Name),
			NoEmail: true,
		})
	}
	// Reattached or deleted since. A storage that couldn't be listed proves
	// neither.
	e.alerts.resolveOthers(ctx, orphanDiskRuleID, prefix, func(resourceID string) bool {
		storage, _, _ := strings.Cut(strings.TrimPrefix(resourceID, prefix), ":")
		return seen[resourceID] || unread[storage]
	})
}

// snapshotVolumes lists the volumes a guest's snapshots refer to.
func snapshotVolumes(ctx context.Context, client *pve.Client, guest pve.ClusterResource) ([]string, error) {
	snaps, err := client.ListSnapshots(ctx, guest.Type, guest.Node, guest.VMID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, snap := range snaps {
		if snap.Name == "current" {
			continue
		}
		cfg, err := client.SnapshotConfig(ctx, guest.Type, guest.Node, guest.VMID, snap.Name)
		if err != nil {
			return nil, err
		}
		out = append(out, cfg.Volumes()...)
	}
	return out, nil
}

// orphanedVolumes is the pure comparison behind the orphan-disk check: which
// guest-disk-content volumes on a storage aren't referenced by any guest's
// config. Only "images" (VM disks) and "rootdir" (container rootfs/mount
// points) entries are guest-owned storage — everything else (iso, vztmpl,
// backup, snippets) is deliberately not guest-attached and out of scope here.
func orphanedVolumes(referenced map[string]bool, items []pve.StorageContentItem) []pve.StorageContentItem {
	var out []pve.StorageContentItem
	for _, item := range items {
		if item.Content != "images" && item.Content != "rootdir" {
			continue
		}
		if referenced[item.VolID] {
			continue
		}
		out = append(out, item)
	}
	return out
}

func (e *LifecycleEvaluator) ensureOrphanDiskRule(ctx context.Context) {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := e.db.ExecContext(ctx, `
		INSERT INTO alert_rules (id, name, metric, connection_id, threshold, severity, enabled, created_at)
		VALUES (?, 'Orphaned storage volume', 'storage_orphan_disk', NULL, 0, 'warning', 1, ?)
		ON CONFLICT (id) DO NOTHING`, orphanDiskRuleID, now)
	if err != nil {
		slog.Error("lifecycle evaluator: ensuring orphan-disk alert rule failed", "error", err)
	}
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
