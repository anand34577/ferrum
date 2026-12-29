package poller

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"pvecenter/internal/connections"
	"pvecenter/internal/pve"
)

// Synthetic, always-present alert_rules rows that back the built-in
// certificate-expiry and connection-staleness checks below. They live in
// the same alert_rules/alert_instances tables as user-defined metric
// threshold rules (see evaluateConnection in alerts.go) rather than a
// parallel table, so the existing /alerts UI, silence, and notification
// plumbing all work for them unmodified. Their ids are fixed so
// ensureSystemAlertRules is idempotent — INSERT ... ON CONFLICT DO NOTHING.
const (
	certExpiryRuleID      = "system-cert-expiry"
	connectionStaleRuleID = "system-connection-stale"

	// Certificate expiry thresholds, in days remaining until notAfter.
	certWarnDays     = 30.0
	certCriticalDays = 7.0

	// Connection staleness thresholds: how long since a connection last
	// answered a poll (connections.last_verified_at, bumped in
	// evaluateOnce). The evaluator polls every connection on every tick
	// (60s by default), so anything beyond a day without a successful poll
	// means sustained trouble, not a blip — connection_health already
	// notifies on the up/down transition itself; this is the persistent,
	// silenceable alert-list counterpart.
	staleWarn     = 24 * time.Hour
	staleCritical = 72 * time.Hour

	// certCheckInterval bounds how often the (network-heavy — one call per
	// node) certificate fetch runs, independent of the alert poll interval:
	// certificate lifetimes are measured in weeks, not seconds.
	certCheckInterval = 6 * time.Hour
	// certRecheckInterval applies while a certificate alert is open, so a
	// renewal clears it within the hour rather than half a day later.
	certRecheckInterval = 30 * time.Minute
)

// ensureSystemAlertRules seeds the built-in rules once so they always
// exist for evaluateOnce to attach instances to — safe to call on every
// Run() start; a second call is a no-op.
func (e *AlertEvaluator) ensureSystemAlertRules(ctx context.Context) {
	now := time.Now().UTC().Format(time.RFC3339)
	rules := []struct{ id, name, metric string }{
		{certExpiryRuleID, "Certificate expiring soon (built-in)", "cert_expiry"},
		{connectionStaleRuleID, "Connection not recently verified (built-in)", "connection_stale"},
		{nodeOfflineRuleID, "Node offline (built-in)", "node_offline"},
		{backupFailedRuleID, "Backup failed (built-in)", "backup_failed"},
	}
	for _, ru := range rules {
		if _, err := e.db.ExecContext(ctx, `
			INSERT INTO alert_rules (id, name, metric, connection_id, threshold, severity, enabled, created_at)
			VALUES (?, ?, ?, NULL, 0, 'warning', 1, ?)
			ON CONFLICT (id) DO NOTHING`,
			ru.id, ru.name, ru.metric, now,
		); err != nil {
			slog.Error("alert evaluator: seeding built-in alert rule failed", "rule", ru.id, "error", err)
		}
	}
}

// checkConnectionStaleness flags any connection whose credential hasn't
// been successfully exercised (last_verified_at) recently — cheap local-DB
// only, so it runs on every tick unlike the certificate check below.
func (e *AlertEvaluator) checkConnectionStaleness(ctx context.Context, conns []connections.Info) {
	now := time.Now().UTC()
	for _, conn := range conns {
		var lastVerified *string
		if err := e.db.QueryRowContext(ctx, `SELECT last_verified_at FROM connections WHERE id = ?`, conn.ID).Scan(&lastVerified); err != nil {
			continue
		}
		resourceID := conn.ID + "|staleness"
		if lastVerified == nil || *lastVerified == "" {
			// Never successfully verified yet — likely just created; not
			// "stale" in the sense this check cares about.
			e.resolveIfActive(ctx, connectionStaleRuleID, resourceID)
			continue
		}
		verifiedAt, err := time.Parse(time.RFC3339, *lastVerified)
		if err != nil {
			continue
		}
		age := now.Sub(verifiedAt)
		daysStale := age.Hours() / 24
		switch {
		case age >= staleCritical:
			e.raiseStale(ctx, conn, resourceID, daysStale, staleCritical, "critical")
		case age >= staleWarn:
			e.raiseStale(ctx, conn, resourceID, daysStale, staleWarn, "warning")
		default:
			e.resolveIfActive(ctx, connectionStaleRuleID, resourceID)
		}
	}
}

func (e *AlertEvaluator) raiseStale(ctx context.Context, conn connections.Info, resourceID string, days float64, limit time.Duration, severity string) {
	e.raiseAlert(ctx, alertInput{
		RuleID: connectionStaleRuleID, Metric: "connection_stale", Conn: conn, ResourceID: resourceID, ResourceName: conn.Name,
		Value: days, Threshold: limit.Hours() / 24, Severity: severity, Escalates: true,
		Message: fmt.Sprintf("PVECenter has not successfully polled %q in %.0f day(s)", conn.Name, days),
	})
}

// checkCertificateExpiry fetches every node's TLS certificates (PVE's
// /nodes/{node}/certificates/info) for every PVE connection and alerts on
// ones nearing expiry. It costs one HTTP round trip per node, so each
// connection is checked at its own slow pace; one that was unreachable when
// its turn came is checked on the next poll that reaches it.
// resourcesByConn is this tick's cluster/resources, shared in rather than
// fetched again.
//
// An alert here stays open until a later check finds the certificate
// renewed or gone. "Not checked this tick" is never a reason to resolve it.
//
// PBS certificate monitoring isn't implemented: PBS cert info needs its own
// client work rather than reusing this PVE call shape, so only PVE
// connections are covered here.
func (e *AlertEvaluator) checkCertificateExpiry(ctx context.Context, conns []connections.Info, resourcesByConn map[string][]pve.ClusterResource) {
	open := map[string]bool{}
	for _, resourceID := range e.openResources(ctx, certExpiryRuleID) {
		connID, _, _ := strings.Cut(resourceID, "|")
		open[connID] = true
	}
	for _, conn := range conns {
		resources, ok := resourcesByConn[conn.ID]
		if !ok {
			continue // unreachable (or PBS) this tick — already covered by connection_health/staleness
		}
		interval := certCheckInterval
		if open[conn.ID] {
			interval = certRecheckInterval
		}
		if last, checked := e.certChecked[conn.ID]; checked && time.Since(last) < interval {
			continue
		}
		e.certChecked[conn.ID] = time.Now()
		e.checkConnectionCertificates(ctx, conn, resources)
	}
}

func (e *AlertEvaluator) checkConnectionCertificates(ctx context.Context, conn connections.Info, resources []pve.ClusterResource) {
	unread := map[string]bool{} // nodes whose certificates couldn't be read
	seen := map[string]bool{}
	for _, res := range resources {
		if res.Type != "node" || res.Node == "" {
			continue
		}
		certs, err := e.nodeCertificates(ctx, conn.ID, res.Node)
		if err != nil {
			unread[res.Node] = true
			slog.Warn("alert evaluator: fetching node certificates failed", "connectionId", conn.ID, "node", res.Node, "error", err)
			continue
		}
		for _, cert := range certs {
			if cert.NotAfter == 0 {
				continue
			}
			daysLeft := time.Until(time.Unix(cert.NotAfter, 0)).Hours() / 24
			resourceID := fmt.Sprintf("%s|cert|%s|%s", conn.ID, res.Node, cert.Filename)
			seen[resourceID] = true
			severity, limit := "warning", certWarnDays
			if daysLeft <= certCriticalDays {
				severity, limit = "critical", certCriticalDays
			}
			if daysLeft > certWarnDays {
				e.resolveIfActive(ctx, certExpiryRuleID, resourceID)
				continue
			}
			message := fmt.Sprintf("Certificate %q of node %s (%s) expires in %.0f day(s)", cert.Filename, res.Node, conn.Name, daysLeft)
			if daysLeft <= 0 {
				message = fmt.Sprintf("Certificate %q of node %s (%s) has expired", cert.Filename, res.Node, conn.Name)
			}
			e.raiseAlert(ctx, alertInput{
				RuleID: certExpiryRuleID, Metric: "cert_expiry", Conn: conn,
				ResourceID: resourceID, ResourceName: res.Node + ": " + cert.Filename,
				Value: daysLeft, Threshold: limit, Severity: severity, Message: message, Escalates: true,
			})
		}
	}
	// Certificates (or whole nodes) that no longer exist.
	e.resolveOthers(ctx, certExpiryRuleID, conn.ID+"|cert|", func(resourceID string) bool {
		node, _, _ := strings.Cut(strings.TrimPrefix(resourceID, conn.ID+"|cert|"), "|")
		return seen[resourceID] || unread[node]
	})
}

// nodeCertificates fetches one node's certificates, re-resolving the client
// and retrying once when upstream rejects the cached ticket with 401 (see
// Resolver.RetryOnUnauthorized).
func (e *AlertEvaluator) nodeCertificates(ctx context.Context, connID, node string) ([]pve.NodeCertificate, error) {
	var certs []pve.NodeCertificate
	err := e.conns.RetryOnUnauthorized(connID, func() error {
		client, cerr := e.conns.ClientFor(ctx, connID)
		if cerr != nil {
			return cerr
		}
		certs, cerr = client.NodeCertificates(ctx, node)
		return cerr
	})
	return certs, err
}
