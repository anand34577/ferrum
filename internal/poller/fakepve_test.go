package poller

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"pvecenter/internal/connections"
	"pvecenter/internal/events"
	"pvecenter/internal/secrets"
	"pvecenter/internal/store"
	"pvecenter/internal/store/storetest"
)

type obj = map[string]any

// fakePVE is a small Proxmox VE whose answers a test can change between
// polls. Paths are relative to /api2/json; anything not set is a 404, and
// down makes every call fail.
type fakePVE struct {
	mu      sync.Mutex
	down    bool
	get     map[string]any // path -> data
	fail    map[string]bool
	deleted []string // DELETE paths, in order
	taskOK  string   // exitstatus of every finished task
}

func (f *fakePVE) set(path string, data any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.get[path] = data
}

func (f *fakePVE) setFail(path string, fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail[path] = fail
}

func (f *fakePVE) setDown(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = down
}

func (f *fakePVE) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api2/json")
	reply := func(data any) { _ = json.NewEncoder(w).Encode(obj{"data": data}) }
	if f.down || f.fail[path] {
		http.Error(w, "broken", http.StatusInternalServerError)
		return
	}
	if r.Method == http.MethodDelete {
		f.deleted = append(f.deleted, path)
		reply("UPID:pve1:0001:0001:0001:qmdelsnapshot:100:root@pam:")
		return
	}
	if strings.Contains(path, "/tasks/") && strings.HasSuffix(path, "/status") {
		reply(obj{"status": "stopped", "exitstatus": f.taskOK})
		return
	}
	data, ok := f.get[path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	reply(data)
}

type pollEnv struct {
	*fakePVE
	t    *testing.T
	db   *store.DB
	eval *AlertEvaluator
	conn connections.Info
	bus  *events.Bus
}

func newPollEnv(t *testing.T) *pollEnv {
	t.Helper()
	f := &fakePVE{get: map[string]any{}, fail: map[string]bool{}, taskOK: "OK"}
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	host, portStr, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)

	db := storetest.Open(t)
	box, err := secrets.New("test-secret-that-is-long-enough")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := box.Encrypt("s3cret")
	if err != nil {
		t.Fatal(err)
	}
	now := nowRFC3339()
	if _, err := db.Exec(`
		INSERT INTO connections (id, name, type, host, port, auth_type, token_id, token_secret_enc, verify_tls, behind_reverse_proxy, created_at, updated_at)
		VALUES ('c1', 'lab', 'pve', ?, ?, 'token', 'root@pam!t', ?, 0, 0, ?, ?)`, host, port, secret, now, now); err != nil {
		t.Fatal(err)
	}
	// Only the rules a test adds itself should be in play.
	if _, err := db.Exec(`DELETE FROM alert_rules`); err != nil {
		t.Fatal(err)
	}
	eval := NewAlertEvaluator(db, connections.New(db, box))
	bus := events.New()
	eval.SetBus(bus)
	eval.ensureSystemAlertRules(context.Background())
	e := &pollEnv{fakePVE: f, t: t, db: db, eval: eval, bus: bus, conn: connections.Info{ID: "c1", Name: "lab", Type: "pve"}}
	e.resources(node("pve1", "online"))
	e.set("/cluster/tasks", []obj{})
	e.set("/nodes/pve1/certificates/info", []obj{})
	return e
}

func (e *pollEnv) resources(r ...obj) { e.set("/cluster/resources", r) }

func (e *pollEnv) poll() { e.eval.evaluateOnce(context.Background()) }

func (e *pollEnv) open(metric string) int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM alert_instances WHERE metric = ? AND status = 'active'`, metric).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *pollEnv) wantOpen(when, metric string, want int) {
	e.t.Helper()
	if got := e.open(metric); got != want {
		e.t.Fatalf("%s: %d open %s alerts, want %d", when, got, metric, want)
	}
}

func (e *pollEnv) rule(metric string, threshold float64, minutes int) {
	e.t.Helper()
	if _, err := e.db.Exec(`INSERT INTO alert_rules (id, name, metric, threshold, severity, enabled, duration_minutes, created_at) VALUES (?, ?, ?, ?, 'warning', 1, ?, ?)`,
		"rule-"+metric, metric, metric, threshold, minutes, nowRFC3339()); err != nil {
		e.t.Fatal(err)
	}
}

func node(name, status string) obj {
	return obj{"id": "node/" + name, "type": "node", "node": name, "status": status, "cpu": 0.1, "maxcpu": 4, "mem": 1, "maxmem": 10}
}

func guest(kind string, vmid int, status string) obj {
	return obj{"id": fmt.Sprintf("%s/%d", kind, vmid), "type": kind, "node": "pve1", "vmid": vmid, "name": fmt.Sprintf("g%d", vmid), "status": status}
}

func hoursAgo(h float64) int64 { return time.Now().Add(-time.Duration(h * float64(time.Hour))).Unix() }
