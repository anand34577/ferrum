package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"pvecenter/internal/auth"
	"pvecenter/internal/events"
)

// accessEnv has two clusters, "mine" and "theirs", with an alert on each,
// and an account called sam. Neither cluster answers: what is tested is who
// gets as far as trying.
type accessEnv struct {
	*testEnv
	admin, sam *http.Cookie
	samID      string
}

func newAccessEnv(t *testing.T) *accessEnv {
	t.Helper()
	e := newTestEnv(t)
	a := &accessEnv{testEnv: e, admin: e.admin(t)}
	for _, id := range []string{"mine", "theirs"} {
		if _, err := e.db.Exec(`INSERT INTO connections (id, name, type, host, port, auth_type, verify_tls, behind_reverse_proxy, created_at, updated_at)
			VALUES (?, ?, 'pve', '127.0.0.1', 1, 'token', 0, 0, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, id, id); err != nil {
			t.Fatal(err)
		}
		if _, err := e.db.Exec(`INSERT INTO alert_rules (id, name, metric, connection_id, threshold, severity, enabled, created_at) VALUES (?, ?, 'node_cpu', ?, 90, 'warning', 1, 'x')`, "rule-"+id, "rule-"+id, id); err != nil {
			t.Fatal(err)
		}
		if _, err := e.db.Exec(`INSERT INTO alert_instances (id, rule_id, connection_id, connection_name, resource_id, resource_name, metric, value, threshold, severity, status, triggered_at, updated_at)
			VALUES (?, ?, ?, ?, 'r', 'r', 'node_cpu', 1, 1, 'critical', 'active', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, "alert-"+id, "rule-"+id, id, id); err != nil {
			t.Fatal(err)
		}
	}
	a.samID = e.addUser(t, a.admin, "sam")
	rec := e.do(t, http.MethodPost, "/api/v1/auth/login", map[string]string{"username": "sam", "password": testPassword}, nil)
	a.sam = &http.Cookie{Name: auth.SessionCookieName, Value: rec.Result().Cookies()[0].Value}
	return a
}

func (a *accessEnv) grant(t *testing.T, def string, conns map[string]string) {
	t.Helper()
	rec := a.do(t, http.MethodPut, "/api/v1/users/"+a.samID+"/", map[string]any{"access": map[string]any{"default": def, "connections": conns}}, a.admin)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("granting: %d %s", rec.Code, rec.Body)
	}
}

func TestNewAccountsMayViewEverything(t *testing.T) {
	a := newAccessEnv(t)
	me := decode[auth.User](t, a.get(t, "/api/v1/auth/me", a.sam))
	if me.Access.Default != auth.AccessViewer || len(me.Access.Connections) != 0 {
		t.Errorf("access = %+v, want viewer by default", me.Access)
	}
}

// Fleet-wide answers must not mention a cluster the user isn't given.
func TestHiddenConnectionsAppearNowhere(t *testing.T) {
	a := newAccessEnv(t)
	for name, grant := range map[string]func(){
		"only mine allowed": func() { a.grant(t, "none", map[string]string{"mine": "viewer"}) },
		"only theirs taken": func() { a.grant(t, "viewer", map[string]string{"theirs": "none"}) },
	} {
		grant()
		for _, path := range []string{"/connections/", "/inventory/", "/overview", "/health-score", "/search?q=a", "/tags/", "/forecast/capacity-warnings", "/drift/summary", "/alerts/", "/alerts/?status=active", "/alert-rules/", "/connection-health", "/lifecycle/actions"} {
			rec := a.get(t, "/api/v1"+path, a.sam)
			if rec.Code != http.StatusOK {
				t.Errorf("%s: %s: status %d", name, path, rec.Code)
			}
			if strings.Contains(rec.Body.String(), "theirs") {
				t.Errorf("%s: %s mentions the hidden cluster: %s", name, path, rec.Body)
			}
		}
		if body := a.get(t, "/api/v1/alerts/", a.sam).Body.String(); !strings.Contains(body, "alert-mine") {
			t.Errorf("%s: the visible cluster's alert is missing: %s", name, body)
		}
		if n := decode[map[string]int](t, a.get(t, "/api/v1/alerts/summary", a.sam))["critical"]; n != 1 {
			t.Errorf("%s: summary counts %d critical alerts, want 1", name, n)
		}
	}
}

// Walks the real route table, so a route added later is covered as well.
func TestEveryConnectionRouteIsGuarded(t *testing.T) {
	a := newAccessEnv(t)
	fill := strings.NewReplacer("{type}", "qemu", "{node}", "n1", "{vmid}", "100", "{action}", "start", "{snapname}", "s1", "/*", "")
	type route struct{ method, path string }
	var routes []route
	const prefix = "/api/v1/connections/{id}"
	if err := chi.Walk(a.router.(chi.Routes), func(method, path string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if strings.HasPrefix(path, prefix) {
			routes = append(routes, route{method, path})
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(routes) < 150 {
		t.Fatalf("only %d routes found under %s", len(routes), prefix)
	}
	concrete := func(r route, conn string) string {
		p := fill.Replace(strings.Replace(r.path, "{id}", conn, 1))
		for strings.Contains(p, "{") {
			i, j := strings.Index(p, "{"), strings.Index(p, "}")
			p = p[:i] + "x1" + p[j+1:]
		}
		return p
	}

	a.grant(t, "none", nil)
	for _, r := range routes {
		if rec := a.do(t, r.method, concrete(r, "theirs"), nil, a.sam); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "connection not found") {
			t.Errorf("without access: %s %s: %d %s", r.method, r.path, rec.Code, rec.Body)
		}
	}

	a.grant(t, "viewer", map[string]string{"mine": "manager"})
	for _, r := range routes {
		if r.method == http.MethodGet {
			continue
		}
		if rec := a.do(t, r.method, concrete(r, "theirs"), nil, a.sam); rec.Code != http.StatusForbidden {
			t.Errorf("viewer: %s %s: %d, want 403", r.method, r.path, rec.Code)
		}
	}

	a.grant(t, "operator", nil)
	allowed := map[string]bool{}
	for _, r := range routes {
		if r.method == http.MethodGet {
			continue
		}
		if rec := a.do(t, r.method, concrete(r, "mine"), nil, a.sam); rec.Code != http.StatusForbidden {
			allowed[r.method+" "+strings.TrimSuffix(strings.TrimPrefix(r.path, prefix), "/")] = true
		}
	}
	const g = "/guests/{type}/{node}/{vmid}"
	want := []string{
		"POST " + g + "/power/{action}", "POST " + g + "/console", "POST " + g + "/shell", "POST " + g + "/sendkey",
		"POST " + g + "/snapshots", "POST " + g + "/snapshots/{snapname}/rollback", "DELETE " + g + "/snapshots/{snapname}",
		"POST " + g + "/agent/ping", "POST " + g + "/agent/shutdown", "POST /cluster/backup-jobs/run",
	}
	for _, w := range want {
		if !allowed[w] {
			t.Errorf("an operator is refused %s", w)
		}
		delete(allowed, w)
	}
	for extra := range allowed {
		t.Errorf("an operator may %s", extra)
	}
}

func TestOperatorPathsCannotBeDressedUp(t *testing.T) {
	a := newAccessEnv(t)
	a.grant(t, "operator", nil)
	const c = "/api/v1/connections/mine"
	for _, path := range []string{
		"/guests/qemu/../100/power/start", "/guests/qemu/n1%2F..%2F..%2Fx/100/power/start", "/guests/qemu/%2E%2E/100/power/start",
		"/guests/qemu%2F..%2Flxc/n1/100/power/start", "/guests/qemu/n1/100/snapshots/a%2Fb/rollback", "/guests/other/n1/100/power/start",
		"/nodes/n1/reboot", "/guests/qemu/n1/100/clone", "/guests/qemu/n1/100/agent/exec", "/nodes/n1/shell",
	} {
		req := httptest.NewRequest(http.MethodPost, c+path, nil)
		req.AddCookie(a.sam)
		rec := httptest.NewRecorder()
		a.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
}

func TestManagersStopAtTheConnectionItself(t *testing.T) {
	a := newAccessEnv(t)
	a.grant(t, "manager", nil)
	wantCode(t, "editing the connection", a.do(t, http.MethodPut, "/api/v1/connections/mine/", map[string]any{"host": "evil"}, a.sam), http.StatusForbidden)
	wantCode(t, "deleting the connection", a.do(t, http.MethodDelete, "/api/v1/connections/mine/", nil, a.sam), http.StatusForbidden)
	wantCode(t, "adding a connection", a.do(t, http.MethodPost, "/api/v1/connections/", map[string]any{}, a.sam), http.StatusForbidden)
	wantCode(t, "the stored SSH login", a.do(t, http.MethodPost, "/api/v1/connections/mine/ssh-session", map[string]any{}, a.sam), http.StatusForbidden)
	wantCode(t, "users", a.get(t, "/api/v1/users/", a.sam), http.StatusForbidden)
	wantCode(t, "giving themselves more", a.do(t, http.MethodPut, "/api/v1/users/"+a.samID+"/", map[string]any{"isAdmin": true}, a.sam), http.StatusForbidden)
	if rec := a.get(t, "/api/v1/connections/mine/nodes/n1/syslog", a.sam); rec.Code == http.StatusForbidden || rec.Code == http.StatusNotFound {
		t.Errorf("a manager is refused node logs: %d", rec.Code)
	}
}

func TestAlertsAndBulkFollowTheCluster(t *testing.T) {
	a := newAccessEnv(t)
	a.grant(t, "none", map[string]string{"mine": "operator"})
	silence := func(id string) *httptest.ResponseRecorder {
		return a.do(t, http.MethodPost, "/api/v1/alerts/"+id+"/silence", nil, a.sam)
	}
	wantCode(t, "own alert", silence("alert-mine"), http.StatusOK)
	wantCode(t, "hidden alert", silence("alert-theirs"), http.StatusNotFound)
	a.grant(t, "viewer", map[string]string{"mine": "operator"})
	wantCode(t, "alert that may only be seen", silence("alert-theirs"), http.StatusForbidden)

	bulk := func(action string) []bulkActionResult {
		rec := a.do(t, http.MethodPost, "/api/v1/bulk/guests/action", map[string]any{"action": action, "targets": []map[string]any{
			{"connId": "mine", "type": "qemu", "node": "n1", "vmid": 1}, {"connId": "theirs", "type": "qemu", "node": "n1", "vmid": 1}, {"connId": "mine", "type": "qemu", "node": "..", "vmid": 1},
		}}, a.sam)
		if rec.Code != http.StatusOK {
			t.Fatalf("bulk: %d %s", rec.Code, rec.Body)
		}
		return decode[[]bulkActionResult](t, rec)
	}
	res := bulk("reboot")
	if strings.Contains(res[0].Error, "access") || !strings.Contains(res[1].Error, "operator access") || res[2].Error != "invalid target" {
		t.Errorf("reboot: %+v", res)
	}
	if res = bulk("delete"); !strings.Contains(res[0].Error, "manager access") {
		t.Errorf("an operator could delete: %+v", res[0])
	}
	a.grant(t, "viewer", nil)
	wantCode(t, "bulk as a viewer", a.do(t, http.MethodPost, "/api/v1/bulk/guests/action", map[string]any{}, a.sam), http.StatusForbidden)
}

func TestAccessIsValidatedAndTakesEffectAtOnce(t *testing.T) {
	a := newAccessEnv(t)
	put := func(access any) *httptest.ResponseRecorder {
		return a.do(t, http.MethodPut, "/api/v1/users/"+a.samID+"/", map[string]any{"access": access}, a.admin)
	}
	wantCode(t, "unknown level", put(map[string]any{"default": "root"}), http.StatusBadRequest)
	wantCode(t, "unknown connection", put(map[string]any{"default": "none", "connections": map[string]string{"nope": "viewer"}}), http.StatusBadRequest)
	wantCode(t, "still as before", a.get(t, "/api/v1/connections/theirs/cluster/tasks", a.sam), http.StatusBadGateway)
	a.grant(t, "none", nil)
	wantCode(t, "same session, access gone", a.get(t, "/api/v1/connections/theirs/cluster/tasks", a.sam), http.StatusNotFound)

	a.grant(t, "none", map[string]string{"mine": "viewer"})
	if _, err := a.db.Exec(`DELETE FROM connections WHERE id = 'mine'`); err != nil {
		t.Fatalf("a connection with grants can't be deleted: %v", err)
	}
}

func TestEventStreamHidesOtherClusters(t *testing.T) {
	a := newAccessEnv(t)
	bus := events.New()
	a.server.SetEventBus(bus)
	a.grant(t, "none", map[string]string{"mine": "viewer"})
	srv := httptest.NewServer(a.router)
	defer srv.Close()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/api/v1/events", nil)
	req.AddCookie(a.sam)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	buf := make([]byte, 4096)
	n, _ := res.Body.Read(buf) // ": connected" — subscribed from here on
	bus.Publish(events.Event{Type: events.TypeTaskCompleted, ConnectionID: "theirs"})
	bus.Publish(events.Event{Type: events.TypeTaskCompleted, ConnectionID: "mine"})
	got := string(buf[:n])
	for !strings.Contains(got, `"mine"`) {
		n, err := res.Body.Read(buf)
		if err != nil {
			t.Fatalf("stream ended: %v (%q)", err, got)
		}
		got += string(buf[:n])
	}
	if strings.Contains(got, "theirs") {
		t.Errorf("event of a hidden cluster was sent: %s", got)
	}
}
