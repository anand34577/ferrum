package poller

import (
	"context"
	"testing"
	"time"

	"pvecenter/internal/events"
)

func TestCertificateAlertSurvivesPollsBetweenChecks(t *testing.T) {
	e := newPollEnv(t)
	cert := func(days int) {
		e.set("/nodes/pve1/certificates/info", []obj{{"filename": "pve-ssl.pem", "notafter": time.Now().AddDate(0, 0, days).Unix()}})
	}
	cert(20)
	e.poll()
	e.wantOpen("first poll", "cert_expiry", 1)
	e.poll() // certificates are not read again on this one
	e.wantOpen("second poll", "cert_expiry", 1)

	// Six days left: the same alert has to become critical.
	cert(6)
	e.eval.certChecked = map[string]time.Time{}
	e.poll()
	var severity string
	if err := e.db.QueryRow(`SELECT severity FROM alert_instances WHERE metric = 'cert_expiry' AND status = 'active'`).Scan(&severity); err != nil || severity != "critical" {
		t.Fatalf("severity = %q (%v), want critical", severity, err)
	}

	cert(300)
	e.eval.certChecked = map[string]time.Time{}
	e.poll()
	e.wantOpen("after renewal", "cert_expiry", 0)
}

func TestNodeOfflineNeedsTwoPollsAndResolves(t *testing.T) {
	e := newPollEnv(t)
	e.resources(node("pve1", "online"), node("pve2", "offline"))
	e.poll()
	e.wantOpen("one poll", "node_offline", 0)
	e.poll()
	e.wantOpen("two polls", "node_offline", 1)
	e.resources(node("pve1", "online"), node("pve2", "unknown"))
	e.poll()
	e.wantOpen("unknown is not recovery", "node_offline", 1)
	e.resources(node("pve1", "online"), node("pve2", "online"))
	e.poll()
	e.wantOpen("back online", "node_offline", 0)
}

func TestFailedBackupAlertsUntilALaterRunSucceeds(t *testing.T) {
	e := newPollEnv(t)
	run := func(status string, h float64) obj {
		return obj{"upid": "UPID:" + status, "node": "pve1", "type": "vzdump", "id": "100", "status": status, "starttime": hoursAgo(h + 1), "endtime": hoursAgo(h)}
	}
	e.set("/cluster/tasks", []obj{run("job errors", 2)})
	e.poll()
	e.wantOpen("failed run", "backup_failed", 1)
	e.set("/cluster/tasks", []obj{})
	e.poll()
	e.wantOpen("scrolled out of the task list", "backup_failed", 1)
	e.set("/cluster/tasks", []obj{run("OK", 1), run("job errors", 2)})
	e.poll()
	e.wantOpen("later success", "backup_failed", 0)
}

func TestGuestStoppedOnlyFiresForGuestsSeenRunning(t *testing.T) {
	e := newPollEnv(t)
	e.rule("guest_stopped", 1, 0)
	e.resources(node("pve1", "online"), guest("qemu", 100, "running"), guest("qemu", 101, "stopped"))
	e.poll()
	e.wantOpen("nothing went down", "guest_stopped", 0)
	e.resources(node("pve1", "online"), guest("qemu", 100, "stopped"), guest("qemu", 101, "stopped"))
	e.poll()
	e.wantOpen("100 went down", "guest_stopped", 1)
	e.resources(node("pve1", "online"), guest("qemu", 100, "running"), guest("qemu", 101, "stopped"))
	e.poll()
	e.wantOpen("100 is back", "guest_stopped", 0)
}

func TestRuleDurationHoldsBackShortSpikes(t *testing.T) {
	e := newPollEnv(t)
	e.rule("node_cpu", 90, 5)
	busy := node("pve1", "online")
	busy["cpu"] = 0.99
	e.resources(busy)
	e.poll()
	e.wantOpen("just crossed", "node_cpu", 0)
	for k := range e.eval.breachSince {
		e.eval.breachSince[k] = time.Now().Add(-6 * time.Minute)
	}
	e.poll()
	e.wantOpen("over for six minutes", "node_cpu", 1)

	e.resources(node("pve1", "online"))
	e.poll()
	e.wantOpen("recovered", "node_cpu", 0)
	e.resources(busy)
	e.poll()
	e.wantOpen("the clock restarts", "node_cpu", 0)
}

func TestOneLostPollIsNotAnOutage(t *testing.T) {
	e := newPollEnv(t)
	status := func() string {
		list, err := e.eval.ConnectionHealthList(context.Background())
		if err != nil || len(list) != 1 {
			t.Fatalf("health list = %v, %v", list, err)
		}
		return list[0].Status
	}
	e.poll()
	e.setDown(true)
	e.poll()
	if got := status(); got != "up" {
		t.Fatalf("after one failed poll: %q, want up", got)
	}
	e.poll()
	if got := status(); got != "down" {
		t.Fatalf("after two failed polls: %q, want down", got)
	}
	e.setDown(false)
	e.poll()
	if got := status(); got != "up" {
		t.Fatalf("after recovery: %q, want up", got)
	}
}

func TestPollPublishesPowerHAAndTaskEvents(t *testing.T) {
	e := newPollEnv(t)
	got := map[string]int{}
	ch, cancel := e.bus.Subscribe()
	defer cancel()

	g := guest("qemu", 100, "running")
	g["hastate"] = "started"
	e.resources(node("pve1", "online"), g)
	e.set("/cluster/tasks", []obj{{"upid": "old", "node": "pve1", "type": "qmstart", "status": "OK", "starttime": 1, "endtime": 2}})
	e.poll()
	g2 := guest("qemu", 100, "stopped")
	g2["hastate"] = "error"
	e.resources(node("pve1", "online"), g2)
	e.set("/cluster/tasks", []obj{
		{"upid": "old", "node": "pve1", "type": "qmstart", "status": "OK", "starttime": 1, "endtime": 2},
		{"upid": "new", "node": "pve1", "type": "qmstop", "status": "OK", "starttime": 3, "endtime": 4},
	})
	e.poll()
	e.poll() // nothing changed: nothing more to announce
	for {
		select {
		case evt := <-ch:
			got[string(evt.Type)]++
			continue
		case <-time.After(200 * time.Millisecond):
		}
		break
	}
	for _, want := range []string{string(events.TypeGuestPowerChanged), string(events.TypeHAStatusChanged), string(events.TypeTaskCompleted)} {
		if got[want] != 1 {
			t.Errorf("%s published %d times, want 1 (all: %v)", want, got[want], got)
		}
	}
}

// --- lifecycle ---

func (e *pollEnv) sweep() {
	l := NewLifecycleEvaluator(e.db, e.eval.conns)
	l.SetAlerts(e.eval)
	l.evaluateOnce(context.Background())
}

func (e *pollEnv) orphanSetup() {
	e.resources(node("pve1", "online"), guest("qemu", 100, "running"), guest("lxc", 101, "running"),
		obj{"id": "storage/pve1/lvm", "type": "storage", "node": "pve1", "storage": "lvm", "status": "available"})
	e.set("/nodes/pve1/qemu/100/config", obj{"name": "g100", "scsi0": "lvm:vm-100-disk-0,size=8G", "efidisk0": "lvm:vm-100-disk-1,size=4M", "tpmstate0": "lvm:vm-100-disk-2,size=4M", "unused0": "lvm:vm-100-disk-3"})
	e.set("/nodes/pve1/lxc/101/config", obj{"hostname": "g101", "rootfs": "lvm:vm-101-disk-0,size=8G"})
	e.set("/nodes/pve1/qemu/100/snapshot", []obj{{"name": "current"}})
	e.set("/nodes/pve1/lxc/101/snapshot", []obj{{"name": "current"}})
	vol := func(id string) obj { return obj{"volid": id, "content": "images", "size": 1 << 20} }
	e.set("/nodes/pve1/storage/lvm/content", []obj{vol("lvm:vm-100-disk-0"), vol("lvm:vm-100-disk-1"), vol("lvm:vm-100-disk-2"), vol("lvm:vm-100-disk-3"), vol("lvm:vm-101-disk-0"), vol("lvm:vm-999-disk-0")})
}

func TestOrphanCheckKnowsEveryKindOfVolume(t *testing.T) {
	e := newPollEnv(t)
	e.orphanSetup()
	e.sweep()
	e.wantOpen("only vm-999 is orphaned", "storage_orphan_disk", 1)
	e.poll()
	e.wantOpen("a normal poll leaves it open", "storage_orphan_disk", 1)
}

func TestOrphanCheckJudgesNothingWhenAConfigIsUnreadable(t *testing.T) {
	e := newPollEnv(t)
	e.orphanSetup()
	e.setFail("/nodes/pve1/lxc/101/config", true)
	e.sweep()
	e.wantOpen("no verdict without the full picture", "storage_orphan_disk", 0)
}

func (e *pollEnv) actions() (n int, dryRun int, status string) {
	e.t.Helper()
	if err := e.db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(dry_run), 0), COALESCE(MAX(status), '') FROM lifecycle_actions`).Scan(&n, &dryRun, &status); err != nil {
		e.t.Fatal(err)
	}
	return
}

func (e *pollEnv) retention(enforce int) {
	e.t.Helper()
	if _, err := e.db.Exec(`DELETE FROM lifecycle_settings`); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO lifecycle_settings (id, retention_days, enforce, updated_at) VALUES (1, 7, ?, ?)`, enforce, nowRFC3339()); err != nil {
		e.t.Fatal(err)
	}
	e.resources(node("pve1", "online"), guest("qemu", 100, "running"))
	e.set("/nodes/pve1/qemu/100/snapshot", []obj{{"name": "current"}, {"name": "old", "snaptime": hoursAgo(24 * 30)}})
	e.set("/nodes/pve1/qemu/100/config", obj{"name": "g100"})
}

func TestRetentionPreviewIsNotRepeatedAndGoesAway(t *testing.T) {
	e := newPollEnv(t)
	e.retention(0)
	e.sweep()
	e.sweep()
	if n, dry, _ := e.actions(); n != 1 || dry != 1 {
		t.Fatalf("two sweeps logged %d entries (dry_run=%d), want one preview", n, dry)
	}
	if len(e.deleted) != 0 {
		t.Fatalf("a preview deleted something: %v", e.deleted)
	}
	e.set("/nodes/pve1/qemu/100/snapshot", []obj{{"name": "current"}})
	e.sweep()
	if n, _, _ := e.actions(); n != 0 {
		t.Fatalf("%d previews left for a snapshot that no longer exists", n)
	}
}

func TestRetentionRecordsTheRealTaskResult(t *testing.T) {
	defer func(d time.Duration) { taskPollInterval = d }(taskPollInterval)
	taskPollInterval = time.Millisecond
	for exit, want := range map[string]string{"OK": "ok", "snapshot is locked": "error"} {
		e := newPollEnv(t)
		e.retention(1)
		e.taskOK = exit
		e.sweep()
		if n, dry, status := e.actions(); n != 1 || dry != 0 || status != want {
			t.Errorf("task ended %q: %d entries, dry_run=%d, status=%q, want one %q", exit, n, dry, status, want)
		}
		if len(e.deleted) != 1 {
			t.Errorf("deleted = %v, want one snapshot", e.deleted)
		}
	}
}

func TestFailedLoginsCannotPushOutTheAuditLog(t *testing.T) {
	e := newPollEnv(t)
	add := func(id, action string, at time.Time) {
		if _, err := e.db.Exec(`INSERT INTO audit_log (id, action, category, created_at) VALUES (?, ?, 'x', ?)`, id, action, at.UTC().Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	add("keep", "users.delete", time.Now().AddDate(0, 0, -300))
	add("old", "users.delete", time.Now().AddDate(0, 0, -400))
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := range retainedFailedLogins + 50 {
		if _, err := tx.Exec(`INSERT INTO audit_log (id, action, category, created_at) VALUES (?, 'auth.login.failed', 'auth', ?)`, "f"+time.Duration(i).String(), nowRFC3339()); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	NewLifecycleEvaluator(e.db, e.eval.conns).pruneActivityLogs(context.Background())
	count := func(q string) (n int) {
		if err := e.db.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}
	if n := count(`SELECT COUNT(*) FROM audit_log WHERE action = 'auth.login.failed'`); n != retainedFailedLogins {
		t.Errorf("%d failed sign-ins kept, want %d", n, retainedFailedLogins)
	}
	if n := count(`SELECT COUNT(*) FROM audit_log WHERE id = 'keep'`); n != 1 {
		t.Error("an entry within the retention period was deleted")
	}
	if n := count(`SELECT COUNT(*) FROM audit_log WHERE id = 'old'`); n != 0 {
		t.Error("an entry past the retention period was kept")
	}
}

func TestAlertEmailsFollowAccess(t *testing.T) {
	e := newPollEnv(t)
	for id, access := range map[string]string{"viewer": "viewer", "none": "none", "exception": "none", "excluded": "manager"} {
		if _, err := e.db.Exec(`INSERT INTO users (id, username, email, password_hash, is_admin, default_access, created_at, updated_at) VALUES (?, ?, ?, 'x', 0, ?, 'x', 'x')`, id, id, id, access); err != nil {
			t.Fatal(err)
		}
		if _, err := e.db.Exec(`INSERT INTO user_preferences (user_id, notify_email, updated_at) VALUES (?, 1, 'x')`, id); err != nil {
			t.Fatal(err)
		}
	}
	for id, level := range map[string]string{"exception": "viewer", "excluded": "none"} {
		if _, err := e.db.Exec(`INSERT INTO user_connection_access (user_id, connection_id, level) VALUES (?, 'c1', ?)`, id, level); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string]bool{}
	for _, email := range e.eval.optedInEmails(context.Background(), "c1") {
		got[email] = true
	}
	if len(got) != 2 || !got["viewer"] || !got["exception"] {
		t.Errorf("recipients = %v, want viewer and exception", got)
	}
}
