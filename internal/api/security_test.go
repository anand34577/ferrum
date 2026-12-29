package api

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"pvecenter/internal/auth"
)

const testPassword = "correct horse battery"

func (e *testEnv) admin(t *testing.T) *http.Cookie {
	t.Helper()
	return e.loginAs(t, "admin", "admin@example.com", testPassword, true)
}

// withKey sends a request authenticated by an API key.
func (e *testEnv) withKey(t *testing.T, key, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) userID(t *testing.T, username string) (id string) {
	t.Helper()
	if err := e.db.QueryRow(`SELECT id FROM users WHERE username = ?`, username).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *testEnv) addUser(t *testing.T, admin *http.Cookie, username string) string {
	t.Helper()
	rec := e.do(t, http.MethodPost, "/api/v1/users/", map[string]any{"username": username, "email": username + "@example.com", "password": testPassword}, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("creating %s: %d %s", username, rec.Code, rec.Body)
	}
	return e.userID(t, username)
}

func wantCode(t *testing.T, what string, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Errorf("%s: status %d, want %d (%s)", what, rec.Code, want, strings.TrimSpace(rec.Body.String()))
	}
}

func enableAPI(t *testing.T, e *testEnv, admin *http.Cookie, api, mcp bool) {
	t.Helper()
	rec := e.do(t, http.MethodPut, "/api/v1/admin/settings/agent/", map[string]any{"apiEnabled": api, "mcpEnabled": mcp, "maxToolIterations": 8}, admin)
	if rec.Code == http.StatusNotFound {
		rec = e.do(t, http.MethodPut, "/api/v1/admin/settings/agent", map[string]any{"apiEnabled": api, "mcpEnabled": mcp, "maxToolIterations": 8}, admin)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("enabling the API: %d %s", rec.Code, rec.Body)
	}
}

func TestAPIStartsDisabled(t *testing.T) {
	e := newTestEnv(t)
	e.admin(t)
	key, _, err := e.auth().CreateAPIKey(t.Context(), e.userID(t, "admin"), "k", auth.ScopeAPI, 0)
	if err != nil {
		t.Fatal(err)
	}
	if rec := e.withKey(t, key, http.MethodGet, "/api/v1/auth/me", ""); rec.Code == http.StatusOK {
		t.Error("an API key worked although nobody enabled the API")
	}
}

func TestAPIKeysCannotManageCredentials(t *testing.T) {
	e := newTestEnv(t)
	admin := e.admin(t)
	enableAPI(t, e, admin, true, false)
	key, _, err := e.auth().CreateAPIKey(t.Context(), e.userID(t, "admin"), "k", auth.ScopeAPI, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, "reading with a key", e.withKey(t, key, http.MethodGet, "/api/v1/auth/me", ""), http.StatusOK)
	for _, c := range [][3]string{
		{http.MethodPost, "/api/v1/auth/apikeys/", `{"name":"x","scope":"api"}`},
		{http.MethodGet, "/api/v1/auth/apikeys/", ""},
		{http.MethodPost, "/api/v1/auth/2fa/enroll", "{}"},
		{http.MethodPost, "/api/v1/auth/2fa/disable", `{"password":"` + testPassword + `"}`},
		{http.MethodPost, "/api/v1/auth/me/password", `{"currentPassword":"` + testPassword + `","newPassword":"another password"}`},
	} {
		wantCode(t, c[0]+" "+c[1]+" with a key", e.withKey(t, key, c[0], c[1], c[2]), http.StatusForbidden)
	}
	wantCode(t, "listing keys with a session", e.get(t, "/api/v1/auth/apikeys/", admin), http.StatusOK)
}

func TestChangeOwnPassword(t *testing.T) {
	e := newTestEnv(t)
	here := e.admin(t)
	elsewhere := e.admin(t)
	change := func(current, next string) *httptest.ResponseRecorder {
		return e.do(t, http.MethodPost, "/api/v1/auth/me/password", map[string]any{"currentPassword": current, "newPassword": next}, here)
	}
	// Not a 401: the app would take that as an expired session.
	wantCode(t, "wrong current password", change("nope nope", "a new password"), http.StatusBadRequest)
	wantCode(t, "too short", change(testPassword, "short"), http.StatusBadRequest)
	wantCode(t, "too long for bcrypt", change(testPassword, strings.Repeat("é", 40)), http.StatusBadRequest)
	wantCode(t, "valid change", change(testPassword, "a new password"), http.StatusOK)
	wantCode(t, "this session", e.get(t, "/api/v1/auth/me", here), http.StatusOK)
	wantCode(t, "the other session", e.get(t, "/api/v1/auth/me", elsewhere), http.StatusUnauthorized)
	login := func(p string) *httptest.ResponseRecorder {
		return e.do(t, http.MethodPost, "/api/v1/auth/login", map[string]string{"username": "admin", "password": p}, nil)
	}
	wantCode(t, "old password", login(testPassword), http.StatusUnauthorized)
	wantCode(t, "new password", login("a new password"), http.StatusOK)

	for range loginMaxFailures {
		change("nope nope", "yet another one")
	}
	wantCode(t, "guessing the current password", change("nope nope", "yet another one"), http.StatusTooManyRequests)
}

func TestAdminPasswordResetEndsEveryWayIn(t *testing.T) {
	e := newTestEnv(t)
	admin := e.admin(t)
	enableAPI(t, e, admin, true, false)
	id := e.addUser(t, admin, "sam")
	rec := e.do(t, http.MethodPost, "/api/v1/auth/login", map[string]string{"username": "sam", "password": testPassword}, nil)
	sam := &http.Cookie{Name: auth.SessionCookieName, Value: rec.Result().Cookies()[0].Value}
	key, _, err := e.auth().CreateAPIKey(t.Context(), id, "k", auth.ScopeAPI, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, "session before", e.get(t, "/api/v1/auth/me", sam), http.StatusOK)
	wantCode(t, "key before", e.withKey(t, key, http.MethodGet, "/api/v1/auth/me", ""), http.StatusOK)
	wantCode(t, "reset", e.do(t, http.MethodPut, "/api/v1/users/"+id+"/", map[string]any{"password": "reset by admin"}, admin), http.StatusNoContent)
	wantCode(t, "session after", e.get(t, "/api/v1/auth/me", sam), http.StatusUnauthorized)
	wantCode(t, "key after", e.withKey(t, key, http.MethodGet, "/api/v1/auth/me", ""), http.StatusUnauthorized)
}

func TestAdminSeesAndRevokesEveryKeyAndResets2FA(t *testing.T) {
	e := newTestEnv(t)
	admin := e.admin(t)
	id := e.addUser(t, admin, "sam")
	if _, _, err := e.auth().CreateAPIKey(t.Context(), id, "sams key", auth.ScopeAPI, 0); err != nil {
		t.Fatal(err)
	}
	keys := decode[[]auth.OwnedAPIKey](t, e.get(t, "/api/v1/admin/apikeys", admin))
	if len(keys) != 1 || keys[0].Username != "sam" || keys[0].Name != "sams key" {
		t.Fatalf("keys = %+v", keys)
	}
	wantCode(t, "revoke", e.do(t, http.MethodDelete, "/api/v1/admin/apikeys/"+keys[0].ID, nil, admin), http.StatusNoContent)
	wantCode(t, "revoke again", e.do(t, http.MethodDelete, "/api/v1/admin/apikeys/"+keys[0].ID, nil, admin), http.StatusNotFound)

	if _, err := e.db.Exec(`UPDATE users SET totp_enabled = 1 WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	wantCode(t, "reset 2FA", e.do(t, http.MethodDelete, "/api/v1/users/"+id+"/2fa", nil, admin), http.StatusNoContent)
	var on int
	if err := e.db.QueryRow(`SELECT totp_enabled FROM users WHERE id = ?`, id).Scan(&on); err != nil || on != 0 {
		t.Errorf("totp_enabled = %d (%v), want 0", on, err)
	}
	wantCode(t, "resetting one's own", e.do(t, http.MethodDelete, "/api/v1/users/"+e.userID(t, "admin")+"/2fa", nil, admin), http.StatusBadRequest)
}

func TestMCPHonoursTheAdmin2FAPolicyAndAnswersPing(t *testing.T) {
	e := newTestEnv(t)
	admin := e.admin(t)
	enableAPI(t, e, admin, false, true)
	key, _, err := e.auth().CreateAPIKey(t.Context(), e.userID(t, "admin"), "m", auth.ScopeMCP, 0)
	if err != nil {
		t.Fatal(err)
	}
	ping := func() *httptest.ResponseRecorder {
		return e.withKey(t, key, http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":7,"method":"ping"}`)
	}
	rec := ping()
	wantCode(t, "ping", rec, http.StatusOK)
	if body := rec.Body.String(); !strings.Contains(body, `"id":7`) || !strings.Contains(body, `"result":{}`) {
		t.Errorf("ping answered %s, want an empty result carrying the id", body)
	}
	e.server.SetRequire2FAAdmins(true)
	wantCode(t, "admin without 2FA", ping(), http.StatusForbidden)
}

func TestInputValidation(t *testing.T) {
	e := newTestEnv(t)
	admin := e.admin(t)
	user := func(name, email, pw string) *httptest.ResponseRecorder {
		return e.do(t, http.MethodPost, "/api/v1/users/", map[string]any{"username": name, "email": email, "password": pw}, admin)
	}
	wantCode(t, "blank username", user("   ", "a@example.com", testPassword), http.StatusBadRequest)
	wantCode(t, "long username", user(strings.Repeat("x", 65), "a@example.com", testPassword), http.StatusBadRequest)
	wantCode(t, "bad email", user("a", "nonsense", testPassword), http.StatusBadRequest)
	wantCode(t, "73-byte password", user("a", "a@example.com", strings.Repeat("x", 73)), http.StatusBadRequest)
	wantCode(t, "padded username", user("  pat ", "pat@example.com", testPassword), http.StatusCreated)
	e.userID(t, "pat") // stored without the spaces

	conn := map[string]any{"name": "lab", "type": "pve", "host": "192.0.2.1", "port": 8006, "authType": "token", "tokenId": "root@pam!t", "tokenSecret": "s"}
	rec := e.do(t, http.MethodPost, "/api/v1/connections/", conn, admin)
	wantCode(t, "connection", rec, http.StatusCreated)
	id := decode[map[string]string](t, rec)["id"]
	put := func(body map[string]any) *httptest.ResponseRecorder {
		return e.do(t, http.MethodPut, "/api/v1/connections/"+id+"/", body, admin)
	}
	wantCode(t, "blank name", put(map[string]any{"name": "  "}), http.StatusBadRequest)
	wantCode(t, "blank host", put(map[string]any{"host": ""}), http.StatusBadRequest)
	wantCode(t, "URL as host", put(map[string]any{"host": "https://pve/"}), http.StatusBadRequest)
	wantCode(t, "rename", put(map[string]any{"name": "lab 2"}), http.StatusOK)
	wantCode(t, "unknown connection", e.do(t, http.MethodPut, "/api/v1/connections/none/", map[string]any{"name": "x"}, admin), http.StatusNotFound)
	conn["name"] = "LAB 2"
	if rec := e.do(t, http.MethodPost, "/api/v1/connections/", conn, admin); rec.Code != http.StatusCreated || decode[map[string]string](t, rec)["warning"] == "" {
		t.Errorf("duplicate name: %d without a warning", rec.Code)
	}
	if rec := e.get(t, "/api/v1/connections/none/cluster/status", admin); rec.Code != http.StatusNotFound {
		t.Errorf("status of an unknown connection: %d, want 404 (%s)", rec.Code, rec.Body)
	}
}

func TestLoginFloodIsBounded(t *testing.T) {
	e := newTestEnv(t)
	e.admin(t)
	login := func(name string) int {
		return e.do(t, http.MethodPost, "/api/v1/auth/login", map[string]string{"username": name, "password": "wrong password"}, nil).Code
	}
	if code := login(strings.Repeat("x", 100_000)); code != http.StatusUnauthorized {
		t.Errorf("oversized username: %d, want 401", code)
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'auth.login.failed'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("the oversized username was stored (%d rows, %v)", n, err)
	}
	last := 0
	for i := range loginMaxFailuresPerIP + 1 {
		last = login("guess" + time.Duration(i).String()) // a new name each time
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("after %d different usernames: %d, want 429", loginMaxFailuresPerIP, last)
	}
}

func TestLostAuditEntriesAreCounted(t *testing.T) {
	e := newTestEnv(t)
	admin := e.admin(t)
	failures := func() int64 {
		rec := e.get(t, "/api/v1/audit/status", admin)
		if rec.Code != http.StatusOK {
			t.Fatalf("audit status: %d %s", rec.Code, rec.Body)
		}
		return decode[struct {
			WriteFailures int64 `json:"writeFailures"`
		}](t, rec).WriteFailures
	}
	if n := failures(); n != 0 {
		t.Fatalf("writeFailures = %d at the start", n)
	}
	if _, err := e.db.Exec(`ALTER TABLE audit_log RENAME TO audit_log_gone`); err != nil {
		t.Fatal(err)
	}
	e.server.auditEntry(t.Context(), "", "x.y", "test", "z", "")
	if n := failures(); n != 1 {
		t.Errorf("writeFailures = %d after a lost entry, want 1", n)
	}
}

func TestNodeLogsAreForAdmins(t *testing.T) {
	e := newTestEnv(t)
	user := e.loginAs(t, "viewer", "v@example.com", testPassword, false)
	for _, log := range []string{"syslog", "journal"} {
		wantCode(t, log, e.get(t, "/api/v1/connections/x/nodes/n/"+log, user), http.StatusForbidden)
	}
}

func TestWebSocketOriginBehindProxy(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/ws/x", nil)
	req.Host = "pvecenter:8080"
	req.Header.Set("X-Forwarded-Host", "pvecenter.example.com")
	req.Header.Set("Origin", "https://pvecenter.example.com")
	behind, direct := newTestEnv(t).server, newTestEnv(t).server
	behind.options.BehindProxy = true
	if !behind.sameOriginWebSocket(req) {
		t.Error("a console was refused behind a proxy that rewrites Host")
	}
	if direct.sameOriginWebSocket(req) {
		t.Error("X-Forwarded-Host was believed without a trusted proxy")
	}
	req.Header.Set("Origin", "https://evil.example")
	if behind.sameOriginWebSocket(req) {
		t.Error("a foreign origin was accepted")
	}
}

func TestStaticFiles(t *testing.T) {
	e := newTestEnv(t)
	js := strings.Repeat("console.log('hello');", 500)
	e.server.SetWebFS(fstest.MapFS{"index.html": {Data: []byte("<html>shell</html>")}, "assets/app-abc.js": {Data: []byte(js)}})
	get := func(path string, h map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		for k, v := range h {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		e.router.ServeHTTP(rec, req)
		return rec
	}
	rec := get("/assets/app-abc.js", map[string]string{"Accept-Encoding": "gzip, br"})
	wantCode(t, "asset", rec, http.StatusOK)
	if rec.Header().Get("Content-Encoding") != "gzip" || rec.Body.Len() >= len(js) {
		t.Errorf("asset not compressed (%d of %d bytes)", rec.Body.Len(), len(js))
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("asset Cache-Control = %q", cc)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Errorf("asset Content-Type = %q", ct)
	}
	wantCode(t, "revalidation", get("/assets/app-abc.js", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": rec.Header().Get("ETag")}), http.StatusNotModified)
	if plain := get("/assets/app-abc.js", nil); plain.Body.String() != js {
		t.Error("uncompressed asset differs from the file")
	}
	wantCode(t, "asset of an older build", get("/assets/app-old.js", nil), http.StatusNotFound)
	shell := get("/inventory", nil)
	if shell.Code != http.StatusOK || !strings.Contains(shell.Body.String(), "shell") || shell.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("client route: %d %q %q", shell.Code, shell.Header().Get("Cache-Control"), shell.Body)
	}
	wantCode(t, "unknown API path", get("/api/v1/nope", nil), http.StatusNotFound)
}

// --- AI chat approvals ---

// fakeModel answers the first request with one tool call and every later one
// with plain text, recording which tools it was offered.
type fakeModel struct {
	offered map[string]bool
	results []string
}

func (m *fakeModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tools []struct {
			Function struct{ Name string }
		}
		Messages []struct {
			Role    string
			Content any
		}
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if m.offered == nil {
		m.offered = map[string]bool{}
		for _, tl := range req.Tools {
			m.offered[tl.Function.Name] = true
		}
	}
	last := req.Messages[len(req.Messages)-1]
	w.Header().Set("Content-Type", "application/json")
	if last.Role == "tool" {
		text, _ := last.Content.(string)
		m.results = append(m.results, text)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"done"}}]}`)
		return
	}
	_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"call1","type":"function","function":{"name":"guest_power_action","arguments":"{\"connectionId\":\"nope\",\"node\":\"n\",\"type\":\"qemu\",\"vmid\":100,\"action\":\"stop\"}"}}]}}]}`)
}

func runChat(t *testing.T, readOnly bool, answer func(srv, approvalID string, cookie *http.Cookie, e *testEnv)) (*fakeModel, string) {
	t.Helper()
	e := newTestEnv(t)
	cookie := e.admin(t)
	model := &fakeModel{}
	llm := httptest.NewServer(model)
	t.Cleanup(llm.Close)
	rec := e.do(t, http.MethodPost, "/api/v1/admin/settings/ai/providers/", map[string]any{"name": "fake", "baseUrl": llm.URL}, cookie)
	if rec.Code >= 300 {
		t.Fatalf("provider: %d %s", rec.Code, rec.Body)
	}
	id := decode[map[string]any](t, rec)["id"].(string)
	if rec := e.do(t, http.MethodPost, "/api/v1/admin/settings/ai/providers/"+id+"/models/", map[string]any{"label": "m", "modelId": "m", "isDefault": true}, cookie); rec.Code >= 300 {
		t.Fatalf("model: %d %s", rec.Code, rec.Body)
	}
	srv := httptest.NewServer(e.router)
	t.Cleanup(srv.Close)
	body, _ := json.Marshal(map[string]any{"readOnly": readOnly, "messages": []map[string]string{{"role": "user", "content": "stop guest 100 on my proxmox node"}}})
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/api/v1/ai/chat", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var all strings.Builder
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		line := sc.Text()
		all.WriteString(line + "\n")
		var evt struct {
			Approval *toolApproval `json:"pvecenter_tool_approval"`
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &evt) == nil && evt.Approval != nil {
			answer(srv.URL, evt.Approval.ApprovalID, cookie, e)
		}
	}
	return model, all.String()
}

func answerApproval(t *testing.T, srv, id string, cookie *http.Cookie, approve bool) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv+"/api/v1/ai/approvals/"+id, strings.NewReader(`{"approve":`+map[bool]string{true: "true", false: "false"}[approve]+`}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func TestAIChangesNeedApproval(t *testing.T) {
	asked := 0
	model, _ := runChat(t, false, func(srv, id string, cookie *http.Cookie, e *testEnv) {
		asked++
		// Somebody else's session must not be able to answer.
		if _, err := e.db.Exec(`UPDATE users SET is_admin = is_admin`); err != nil {
			t.Fatal(err)
		}
		e.addUser(t, cookie, "sam")
		rec := e.do(t, http.MethodPost, "/api/v1/auth/login", map[string]string{"username": "sam", "password": testPassword}, nil)
		sam := &http.Cookie{Name: auth.SessionCookieName, Value: rec.Result().Cookies()[0].Value}
		if code := answerApproval(t, srv, id, sam, true); code != http.StatusNotFound {
			t.Errorf("another user's answer: %d, want 404", code)
		}
		if code := answerApproval(t, srv, id, cookie, false); code != http.StatusNoContent {
			t.Errorf("declining: %d, want 204", code)
		}
		if code := answerApproval(t, srv, id, cookie, true); code != http.StatusNotFound {
			t.Errorf("answering twice: %d, want 404", code)
		}
	})
	if asked != 1 {
		t.Fatalf("asked %d times, want once", asked)
	}
	if len(model.results) != 1 || !strings.Contains(model.results[0], "declined") {
		t.Errorf("tool result after declining = %q", model.results)
	}

	model, _ = runChat(t, false, func(srv, id string, cookie *http.Cookie, _ *testEnv) {
		answerApproval(t, srv, id, cookie, true)
	})
	if len(model.results) != 1 || strings.Contains(model.results[0], "declined") || !strings.Contains(model.results[0], "not found") {
		t.Errorf("tool result after allowing = %q, want the tool's own error about the unknown connection", model.results)
	}
}

func TestAIReadOnlyMode(t *testing.T) {
	model, stream := runChat(t, true, func(string, string, *http.Cookie, *testEnv) { t.Error("asked for approval in read-only mode") })
	if model.offered["guest_power_action"] || !model.offered["list_guests"] {
		t.Errorf("tools offered in read-only mode: %v", model.offered)
	}
	if len(model.results) != 1 || !strings.Contains(model.results[0], "read-only") {
		t.Errorf("tool result = %q, want a refusal", model.results)
	}
	if !strings.Contains(stream, "[DONE]") {
		t.Error("the stream did not finish")
	}
}

func TestAIChatRejectsForeignRoles(t *testing.T) {
	e := newTestEnv(t)
	admin := e.admin(t)
	for _, role := range []string{"system", "tool", "developer", ""} {
		rec := e.do(t, http.MethodPost, "/api/v1/ai/chat", map[string]any{"messages": []map[string]string{{"role": role, "content": "x"}}}, admin)
		wantCode(t, "role "+role, rec, http.StatusBadRequest)
	}
}
