// Package poller runs background jobs that need periodic access to every
// configured Proxmox connection — currently just threshold alert evaluation.
package poller

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"pvecenter/internal/connections"
	"pvecenter/internal/events"
	"pvecenter/internal/notify"
	"pvecenter/internal/pve"
	"pvecenter/internal/store"
)

type rule struct {
	ID           string
	Metric       string
	ConnectionID *string
	Threshold    float64
	Severity     string
	Duration     time.Duration // how long the condition must hold before alerting
}

// AlertEvaluator periodically polls every connection's cluster/resources and
// evaluates enabled alert rules against the live values, opening, updating,
// or resolving alert_instances rows as thresholds are crossed.
type AlertEvaluator struct {
	db       *store.DB
	conns    *connections.Resolver
	notifier *notify.Notifier // nil until SetNotifier is called — every send site is nil-checked
	bus      *events.Bus      // nil until SetBus is called — every publish site is nil-checked

	tickerMu sync.Mutex
	ticker   *time.Ticker // nil until Run starts it; guarded so SetInterval (an HTTP handler goroutine) can reset it safely

	// State carried from one poll to the next, touched only by the
	// evaluating goroutine. All of it is keyed by connection id or by
	// "<connection id>|<resource>", and is rebuilt after a restart.
	certChecked   map[string]time.Time             // when each connection's certificates were last read
	failedPolls   map[string]int                   // consecutive failed polls per connection
	offlinePolls  map[string]int                   // consecutive polls a node was reported offline
	breachSince   map[string]time.Time             // rule+resource -> when its value first crossed the limit
	guests        map[string]map[string]guestTrack // connection -> guest -> last seen state
	finishedTasks map[string]map[string]bool       // connection -> UPIDs already seen finished

	// notifySem bounds concurrent notification deliveries (SMTP/Gotify)
	// spawned from alert/connection-health events — without it, a large
	// fleet outage tripping many rules in the same tick fires unbounded
	// goroutines, unlike the capped fetch semaphore in Run below.
	notifySem chan struct{}
}

func NewAlertEvaluator(db *store.DB, conns *connections.Resolver) *AlertEvaluator {
	return &AlertEvaluator{
		db: db, conns: conns, notifySem: make(chan struct{}, 8),
		certChecked:   map[string]time.Time{},
		failedPolls:   map[string]int{},
		offlinePolls:  map[string]int{},
		breachSince:   map[string]time.Time{},
		guests:        map[string]map[string]guestTrack{},
		finishedTasks: map[string]map[string]bool{},
	}
}

// SetNotifier attaches the Gotify/SMTP dispatcher — mirrors Server.SetOIDC:
// call it (or don't) once at startup, and again whenever the admin settings
// UI saves new notification config, since Notifier itself is mutated in
// place rather than swapped.
func (e *AlertEvaluator) SetNotifier(n *notify.Notifier) {
	e.notifier = n
}

// SetBus attaches the in-process event bus (see internal/events) that the
// SSE endpoint and outgoing webhook dispatcher subscribe to. Mirrors
// SetNotifier: call it once at startup; every publish site below is
// nil-checked so it's optional.
func (e *AlertEvaluator) SetBus(b *events.Bus) {
	e.bus = b
}

// SetInterval changes how often Run re-evaluates rules, effective on the
// next tick — no restart needed. A no-op before Run has started; Run then
// applies whatever interval was saved by that point.
func (e *AlertEvaluator) SetInterval(d time.Duration) {
	e.tickerMu.Lock()
	defer e.tickerMu.Unlock()
	if e.ticker != nil && d > 0 {
		e.ticker.Reset(d)
	}
}

// Run blocks, evaluating rules every interval until ctx is cancelled.
func (e *AlertEvaluator) Run(ctx context.Context, interval time.Duration) {
	e.tickerMu.Lock()
	ticker := time.NewTicker(interval)
	e.ticker = ticker
	e.tickerMu.Unlock()
	defer ticker.Stop()

	e.ensureSystemAlertRules(ctx)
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

func (e *AlertEvaluator) evaluateOnce(ctx context.Context) {
	// First, so an alert whose timed silence just ended is already active
	// (and announced) by the time this tick re-evaluates its condition.
	e.expireSilences(ctx)

	rules, err := e.loadRules(ctx)
	if err != nil {
		slog.Error("alert evaluator: loading rules failed", "error", err)
		return
	}

	conns, err := e.conns.List(ctx)
	if err != nil {
		slog.Error("alert evaluator: listing connections failed", "error", err)
		return
	}

	// seen tracks which (rule, resource) pairs were observed this tick so
	// resources that vanish (deleted VM, offline node, removed storage) can
	// have their alerts resolved instead of lingering active forever.
	seen := map[string]map[string]bool{} // ruleID -> resourceID set
	polled := map[string]bool{}          // connectionID -> successfully fetched this tick

	// The network fetch (one HTTP round trip per Proxmox host) is the slow
	// part and is safe to parallelize; the DB-writing evaluation step touches
	// the shared `seen` map and sqlite, so that part stays sequential below.
	type fetched struct {
		conn      connections.Info
		resources []pve.ClusterResource
		tasks     []pve.Task
		tasksOK   bool
		ok        bool
		err       error
	}
	results := make([]fetched, len(conns))
	var wg sync.WaitGroup
	// Bound concurrency so a fleet of unreachable hosts can't fan out into
	// hundreds of simultaneous dials (each already capped by the client's
	// 15s timeout).
	sem := make(chan struct{}, 8)
	for i, conn := range conns {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, conn connections.Info) {
			defer wg.Done()
			defer func() { <-sem }()
			if conn.Type == "pbs" {
				// PBS remotes don't serve /cluster/resources — without this
				// branch they'd be driven through the PVE client below and
				// persisted as permanently "down" on every tick. Probe with
				// the cheapest authenticated call instead so they get real
				// up/down health like every other connection.
				if err := probePBS(ctx, e.conns, conn.ID); err != nil {
					slog.Warn("alert evaluator: connection unreachable, skipping", "connectionId", conn.ID, "name", conn.Name, "error", err)
					results[i] = fetched{conn: conn, err: err}
					return
				}
				results[i] = fetched{conn: conn, ok: true}
				return
			}
			resources, err := fetchClusterResources(ctx, e.conns, conn.ID)
			if err != nil {
				// The inventory UI surfaces unreachable connections; here we
				// still want a trail for "why did alerts stop updating".
				slog.Warn("alert evaluator: connection unreachable, skipping", "connectionId", conn.ID, "name", conn.Name, "error", err)
				results[i] = fetched{conn: conn, err: err}
				return
			}
			results[i] = fetched{conn: conn, resources: resources, ok: true}
			// Backup alerts and task events are extras: failing to read the
			// task list must not cost the connection its other checks.
			tasks, err := fetchClusterTasks(ctx, e.conns, conn.ID)
			if err != nil {
				slog.Warn("alert evaluator: reading recent tasks failed", "connectionId", conn.ID, "name", conn.Name, "error", err)
				return
			}
			results[i].tasks, results[i].tasksOK = tasks, true
		}(i, conn)
	}
	wg.Wait()

	// Connectivity is tracked and notified unconditionally — whether a host
	// answers at all matters regardless of whether the admin has configured
	// any threshold rule, since a fully offline cluster is the one case
	// metric-threshold rules can never catch (there's no metric to evaluate).
	pveResources := map[string][]pve.ClusterResource{}
	for _, f := range results {
		e.recordConnectionHealth(ctx, f.conn, f.ok, f.err)
		if !f.ok {
			continue
		}
		polled[f.conn.ID] = true
		// Smallest viable "this credential still works" signal: a successful
		// authenticated call (cluster/resources for PVE, datastore list for
		// PBS) already IS a successful authenticated request, so there is no
		// separate probe to add.
		if _, err := e.db.ExecContext(ctx, `UPDATE connections SET last_verified_at = ? WHERE id = ?`,
			time.Now().UTC().Format(time.RFC3339), f.conn.ID,
		); err != nil {
			slog.Error("alert evaluator: recording last_verified_at failed", "connectionId", f.conn.ID, "error", err)
		}
		if f.conn.Type == "pve" {
			pveResources[f.conn.ID] = f.resources
			e.trackGuests(f.conn, f.resources)
			e.checkNodesOffline(ctx, f.conn, f.resources)
			e.evaluateConnection(ctx, f.conn, f.resources, rules, seen)
			if f.tasksOK {
				e.trackTasks(f.conn, f.tasks)
				e.checkBackups(ctx, f.conn, f.tasks)
			}
		}
	}

	e.reconcileMissing(ctx, rules, polled, seen)
	e.resolveDeletedConnections(ctx)

	// Certificate expiry and connection-staleness are surfaced through the
	// same alert_rules/alert_instances tables as metric-threshold rules
	// above (see certificates.go) — no parallel alerting mechanism.
	e.checkConnectionStaleness(ctx, conns)
	e.checkCertificateExpiry(ctx, conns, pveResources)
}

// fetchClusterResources resolves a PVE client for connID and fetches
// /cluster/resources, re-running both once when upstream rejects the cached
// ticket with 401 (the retry logs in fresh through the resolver). Non-auth
// errors are returned as-is. Shared by the alert evaluator, the lifecycle
// evaluator, and the certificate check so the re-login path lives in one
// place.
func fetchClusterResources(ctx context.Context, conns *connections.Resolver, connID string) ([]pve.ClusterResource, error) {
	var resources []pve.ClusterResource
	err := conns.RetryOnUnauthorized(connID, func() error {
		client, cerr := conns.ClientFor(ctx, connID)
		if cerr != nil {
			return cerr
		}
		resources, cerr = client.ClusterResources(ctx)
		return cerr
	})
	return resources, err
}

// fetchClusterTasks reads the cluster's recent task list, with the same
// re-login handling as fetchClusterResources.
func fetchClusterTasks(ctx context.Context, conns *connections.Resolver, connID string) ([]pve.Task, error) {
	var tasks []pve.Task
	err := conns.RetryOnUnauthorized(connID, func() error {
		client, cerr := conns.ClientFor(ctx, connID)
		if cerr != nil {
			return cerr
		}
		tasks, cerr = client.ClusterTasks(ctx, 0)
		return cerr
	})
	return tasks, err
}

// probePBS checks whether a PBS connection is reachable with the cheapest
// authenticated call its client offers; the result is deliberately opaque —
// only success/failure feeds connection health.
func probePBS(ctx context.Context, conns *connections.Resolver, connID string) error {
	return conns.RetryOnUnauthorized(connID, func() error {
		client, err := conns.PBSClientFor(ctx, connID)
		if err != nil {
			return err
		}
		_, err = client.ListDatastores(ctx)
		return err
	})
}

func (e *AlertEvaluator) evaluateConnection(ctx context.Context, conn connections.Info, resources []pve.ClusterResource, rules []rule, seen map[string]map[string]bool) {
	for _, res := range resources {
		values := map[string]float64{}
		hold := "" // metric this poll can neither confirm nor clear
		switch res.Type {
		case "node":
			if res.Status == "offline" {
				// All its readings are 0, which would look like perfect
				// health. checkNodesOffline has this one.
				continue
			}
			values["node_cpu"] = res.CPU * 100
			if res.MaxMem > 0 {
				values["node_mem"] = float64(res.Mem) / float64(res.MaxMem) * 100
			}
			if res.MaxDisk > 0 {
				values["node_disk"] = float64(res.Disk) / float64(res.MaxDisk) * 100
			}
		case "qemu", "lxc":
			values["guest_cpu"] = res.CPU * 100
			if res.MaxMem > 0 {
				values["guest_mem"] = float64(res.Mem) / float64(res.MaxMem) * 100
			}
			if res.Template == 1 {
				break
			}
			switch {
			case res.Status == "running":
				values["guest_stopped"] = 0
			case res.Status == "stopped" && e.guests[conn.ID][res.ID].wentDown:
				values["guest_stopped"] = 1
			default:
				// Stopped since before PVECenter started watching, or its node
				// is offline. An alert already open stays open.
				hold = "guest_stopped"
			}
		case "storage":
			if res.MaxDisk > 0 {
				values["storage_usage"] = float64(res.Disk) / float64(res.MaxDisk) * 100
			}
		default:
			continue
		}

		for _, ru := range rules {
			if ru.ConnectionID != nil && *ru.ConnectionID != conn.ID {
				continue
			}
			value, ok := values[ru.Metric]
			if !ok && ru.Metric != hold {
				continue
			}
			// Prefixed with the connection id: raw PVE resource ids (e.g.
			// "qemu/100") are only unique within one connection, but a rule
			// with ConnectionID == nil evaluates across all of them.
			resourceID := conn.ID + "|" + res.ID
			if seen[ru.ID] == nil {
				seen[ru.ID] = map[string]bool{}
			}
			seen[ru.ID][resourceID] = true

			if !ok {
				continue
			}

			breachKey := ru.ID + "|" + resourceID
			if value < ru.Threshold {
				delete(e.breachSince, breachKey)
				e.resolveIfActive(ctx, ru.ID, resourceID)
				continue
			}
			since, breaching := e.breachSince[breachKey]
			if !breaching {
				since = time.Now()
				e.breachSince[breachKey] = since
			}
			if time.Since(since) < ru.Duration {
				continue
			}
			name := res.Name
			if name == "" {
				name = res.Storage
			}
			if name == "" {
				name = res.Node
			}
			e.upsertActive(ctx, ru, conn, resourceID, name, value)
		}
	}
}

// optedInEmails looks up every account that's opted in to per-user alert
// emails (user_preferences.notify_email), has an email address on file and
// may see the connection the alert is about.
// Best-effort: a lookup failure just means no per-user recipients get added
// this time, not a failed notification — the admin's global list still goes out.
func (e *AlertEvaluator) optedInEmails(ctx context.Context, connID string) []string {
	rows, err := e.db.QueryContext(ctx, `
		SELECT u.email FROM users u JOIN user_preferences p ON p.user_id = u.id
		LEFT JOIN user_connection_access a ON a.user_id = u.id AND a.connection_id = ?
		WHERE p.notify_email = 1 AND u.email != ''
			AND (u.is_admin = 1 OR COALESCE(a.level, u.default_access) <> 'none')`, connID)
	if err != nil {
		slog.Error("alert evaluator: loading opted-in notification emails failed", "error", err)
		return nil
	}
	defer rows.Close()
	var emails []string
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			slog.Error("alert evaluator: scanning opted-in email failed", "error", err)
			continue
		}
		emails = append(emails, email)
	}
	return emails
}

// loadRules returns the enabled admin-defined threshold rules.
func (e *AlertEvaluator) loadRules(ctx context.Context) ([]rule, error) {
	rows, err := e.db.QueryContext(ctx, `SELECT id, metric, connection_id, threshold, severity, duration_minutes FROM alert_rules WHERE enabled = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []rule
	for rows.Next() {
		var ru rule
		var connID *string
		var minutes int
		if err := rows.Scan(&ru.ID, &ru.Metric, &connID, &ru.Threshold, &ru.Severity, &minutes); err != nil {
			return nil, err
		}
		if IsSystemRule(ru.ID) {
			// Not a threshold on a metric: each built-in check opens and
			// closes its own alerts. Left in this list, reconcileMissing
			// would find none of them "seen" and resolve them all.
			continue
		}
		ru.Duration = time.Duration(minutes) * time.Minute
		ru.ConnectionID = connID
		rules = append(rules, ru)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return rules, nil
}

// reconcileMissing resolves still-active (or silenced) alerts whose resource
// no longer appears on a connection that WAS successfully polled this tick —
// without this pass, deleting a VM or unmounting a storage would leave its
// alert active forever.
func (e *AlertEvaluator) reconcileMissing(ctx context.Context, rules []rule, polled map[string]bool, seen map[string]map[string]bool) {
	for _, ru := range rules {
		rows, err := e.db.QueryContext(ctx,
			`SELECT id, resource_id FROM alert_instances WHERE rule_id = ? AND status IN ('active', 'silenced')`, ru.ID)
		if err != nil {
			slog.Error("alert evaluator: listing active instances failed", "error", err)
			continue
		}
		type instance struct{ id, resourceID string }
		var stale []instance
		for rows.Next() {
			var inst instance
			if err := rows.Scan(&inst.id, &inst.resourceID); err != nil {
				rows.Close()
				slog.Error("alert evaluator: scanning instances failed", "error", err)
				break
			}
			stale = append(stale, inst)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			slog.Error("alert enumerator: iterating instances failed", "error", err)
			continue
		}

		for _, inst := range stale {
			connID, _, found := strings.Cut(inst.resourceID, "|")
			if !found || !polled[connID] {
				continue // connection wasn't polled this tick — absence proves nothing
			}
			if seen[ru.ID][inst.resourceID] {
				continue // still present, handled by threshold evaluation
			}
			delete(e.breachSince, ru.ID+"|"+inst.resourceID)
			now := time.Now().UTC().Format(time.RFC3339)
			if _, err := e.db.ExecContext(ctx, `
				UPDATE alert_instances SET status = 'resolved', resolved_at = ?, updated_at = ?, silenced_until = NULL
				WHERE id = ? AND status IN ('active', 'silenced')`, now, now, inst.id); err != nil {
				slog.Error("alert evaluator: resolving vanished-resource alert failed", "error", err)
				continue
			}
			slog.Info("alert resolved (resource vanished)", "ruleId", ru.ID, "resourceId", inst.resourceID)
			if e.bus != nil {
				e.bus.Publish(events.Event{
					Type:       events.TypeAlertResolved,
					ResourceID: inst.resourceID,
					Payload:    map[string]any{"ruleId": ru.ID, "reason": "resource vanished"},
				})
			}
		}
	}
}

func (e *AlertEvaluator) upsertActive(ctx context.Context, ru rule, conn connections.Info, resourceID, resourceName string, value float64) {
	message := fmt.Sprintf("%s on %s is at %.0f%% (threshold %.0f%%)", ru.Metric, conn.Name, value, ru.Threshold)
	if ru.Metric == "guest_stopped" {
		message = fmt.Sprintf("%s on %s was running and is now stopped", resourceName, conn.Name)
	}
	e.raiseAlert(ctx, alertInput{
		RuleID: ru.ID, Metric: ru.Metric, Conn: conn, ResourceID: resourceID, ResourceName: resourceName,
		Value: value, Threshold: ru.Threshold, Severity: ru.Severity, Message: message,
	})
}

// ConnectionHealth is one row of connection_health — whether a configured
// Proxmox connection answered on the evaluator's last poll.
type ConnectionHealth struct {
	ConnectionID   string `json:"connectionId"`
	ConnectionName string `json:"connectionName"`
	Status         string `json:"status"` // "up" | "down"
	LastError      string `json:"lastError,omitempty"`
	Message        string `json:"message,omitempty"` // LastError in plain words
	Since          string `json:"since"`
	UpdatedAt      string `json:"updatedAt"`
}

// ConnectionHealthList returns every tracked connection's last-known
// reachability, most-recently-changed first — used by the API to surface
// "is Proxmox itself reachable" independently of any alert rule.
func (e *AlertEvaluator) ConnectionHealthList(ctx context.Context) ([]ConnectionHealth, error) {
	rows, err := e.db.QueryContext(ctx, `
		SELECT connection_id, connection_name, status, last_error, since, updated_at
		FROM connection_health ORDER BY since DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ConnectionHealth{}
	for rows.Next() {
		var h ConnectionHealth
		var lastError *string
		if err := rows.Scan(&h.ConnectionID, &h.ConnectionName, &h.Status, &lastError, &h.Since, &h.UpdatedAt); err != nil {
			return nil, err
		}
		if lastError != nil {
			h.LastError = *lastError
			h.Message = connections.ExplainText(*lastError)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// recordConnectionHealth persists whether conn answered this tick and fires
// a notification on every up<->down transition — a connection going
// unreachable is treated as a standalone, always-on critical event, never
// silently absorbed into "skipped this tick" the way it was before: if
// Proxmox itself is down, that's exactly when a notification matters most,
// and it must not depend on the admin having set up a metric threshold rule.
func (e *AlertEvaluator) recordConnectionHealth(ctx context.Context, conn connections.Info, ok bool, fetchErr error) {
	if conn.ID == "" {
		return // zero-value fetched{} for a connection that was never dialed (shouldn't happen, but don't record garbage)
	}
	status := "up"
	var lastError string
	if !ok {
		status = "down"
		if fetchErr != nil {
			lastError = fetchErr.Error()
		}
	}

	var prevStatus string
	hasPrev := e.db.QueryRowContext(ctx, `SELECT status FROM connection_health WHERE connection_id = ?`, conn.ID).Scan(&prevStatus) == nil
	now := time.Now().UTC().Format(time.RFC3339)
	if ok {
		delete(e.failedPolls, conn.ID)
	} else {
		e.failedPolls[conn.ID]++
		if hasPrev && prevStatus == "up" && e.failedPolls[conn.ID] < failedPollsBeforeDown {
			return // a single lost poll; the next one decides
		}
	}
	changed := !hasPrev || prevStatus != status

	if changed {
		if _, err := e.db.ExecContext(ctx, `
			INSERT INTO connection_health (connection_id, connection_name, status, last_error, since, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (connection_id) DO UPDATE SET
				connection_name = excluded.connection_name, status = excluded.status,
				last_error = excluded.last_error, since = excluded.since, updated_at = excluded.updated_at`,
			conn.ID, conn.Name, status, nullableString(lastError), now, now,
		); err != nil {
			slog.Error("alert evaluator: recording connection health failed", "connectionId", conn.ID, "error", err)
			return
		}
	} else {
		if _, err := e.db.ExecContext(ctx, `
			UPDATE connection_health SET connection_name = ?, last_error = ?, updated_at = ? WHERE connection_id = ?`,
			conn.Name, nullableString(lastError), now, conn.ID,
		); err != nil {
			slog.Error("alert evaluator: updating connection health failed", "connectionId", conn.ID, "error", err)
		}
		return
	}

	if !hasPrev && status == "up" {
		return // first-ever poll of a healthy connection isn't a "recovery" worth announcing
	}
	slog.Warn("connection health changed", "connectionId", conn.ID, "name", conn.Name, "status", status)
	if e.bus != nil {
		evtType := events.TypeConnectionUp
		if status == "down" {
			evtType = events.TypeConnectionDown
		}
		e.bus.Publish(events.Event{
			Type:         evtType,
			ConnectionID: conn.ID,
			Payload:      map[string]any{"connectionName": conn.Name, "status": status, "lastError": lastError},
		})
	}
	if status == "down" {
		e.send(conn.ID, fmt.Sprintf("[CRITICAL] %s unreachable", conn.Name),
			fmt.Sprintf("PVECenter can no longer reach %q. %s\n\nTechnical detail: %s", conn.Name, connections.Explain(fetchErr), lastError))
	} else {
		e.send(conn.ID, fmt.Sprintf("[RESOLVED] %s reachable again", conn.Name),
			fmt.Sprintf("PVECenter has re-established contact with %q.", conn.Name))
	}
}

func nullableString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// expireSilences returns alerts whose timed silence has run out to active.
// Open-ended silences (silenced_until IS NULL) are untouched. Each one is
// announced on the bus like a fresh trigger: from the operator's side an
// alert they had muted is demanding attention again, and without the event
// the header bell would only notice on its next slow poll. If the condition
// has actually cleared in the meantime, this same tick's evaluation resolves
// it straight away.
func (e *AlertEvaluator) expireSilences(ctx context.Context) {
	now := time.Now().UTC().Format(time.RFC3339)
	rows, err := e.db.QueryContext(ctx, `
		SELECT id, rule_id, connection_id, connection_name, resource_id, resource_name, metric, value, threshold, severity
		FROM alert_instances
		WHERE status = 'silenced' AND silenced_until IS NOT NULL AND silenced_until <= ?`, now)
	if err != nil {
		slog.Error("alert evaluator: looking up expired silences failed", "error", err)
		return
	}
	type expired struct {
		id, ruleID, connID, connName, resourceID, resourceName, metric, severity string
		value, threshold                                                         float64
	}
	var due []expired
	for rows.Next() {
		var x expired
		if err := rows.Scan(&x.id, &x.ruleID, &x.connID, &x.connName, &x.resourceID, &x.resourceName, &x.metric, &x.value, &x.threshold, &x.severity); err != nil {
			slog.Error("alert evaluator: reading an expired silence failed", "error", err)
			continue
		}
		due = append(due, x)
	}
	if err := rows.Err(); err != nil {
		slog.Error("alert evaluator: looking up expired silences failed", "error", err)
	}
	// Closed before the updates below: sqlite allows one writer, and an open
	// read cursor on the same table would make them wait on ourselves.
	rows.Close()

	for _, x := range due {
		// The status guard makes this a no-op if an admin un-silenced (or
		// re-silenced with a new deadline) between the SELECT and here.
		res, err := e.db.ExecContext(ctx, `
			UPDATE alert_instances SET status = 'active', silenced_until = NULL, updated_at = ?
			WHERE id = ? AND status = 'silenced' AND silenced_until IS NOT NULL AND silenced_until <= ?`, now, x.id, now)
		if err != nil {
			slog.Error("alert evaluator: ending a timed silence failed", "alert", x.id, "error", err)
			continue
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		slog.Info("alert silence expired", "alert", x.id, "resource", x.resourceName)
		if e.bus != nil {
			e.bus.Publish(events.Event{
				Type:         events.TypeAlertTriggered,
				ConnectionID: x.connID,
				ResourceID:   x.resourceID,
				Payload: map[string]any{
					"ruleId":         x.ruleID,
					"metric":         x.metric,
					"connectionName": x.connName,
					"resourceName":   x.resourceName,
					"value":          x.value,
					"threshold":      x.threshold,
					"severity":       x.severity,
					"silenceExpired": true,
				},
			})
		}
	}
}

// resolveIfActive closes the open incident for a (rule, resource) pair whose
// condition no longer holds. Silenced alerts are included: a mute is for the
// incident it was applied to, and leaving the row 'silenced' after the
// condition cleared carried the mute over to every later breach — the
// resource could never alert again until someone noticed and un-silenced it.
func (e *AlertEvaluator) resolveIfActive(ctx context.Context, ruleID, resourceID string) {
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := e.db.ExecContext(ctx, `
		UPDATE alert_instances SET status = 'resolved', resolved_at = ?, updated_at = ?, silenced_until = NULL
		WHERE rule_id = ? AND resource_id = ? AND status IN ('active', 'silenced')`, now, now, ruleID, resourceID)
	if err != nil {
		slog.Error("alert evaluator: resolving instance failed", "error", err)
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		slog.Info("alert resolved", "ruleId", ruleID, "resourceId", resourceID)
		if e.bus != nil {
			e.bus.Publish(events.Event{
				Type:       events.TypeAlertResolved,
				ResourceID: resourceID,
				Payload:    map[string]any{"ruleId": ruleID},
			})
		}
	}
}
