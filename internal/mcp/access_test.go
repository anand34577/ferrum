package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"pvecenter/internal/auth"
)

// Every tool that takes a connection has to refuse one the user can't see,
// and every changing tool one they may only look at.
func TestToolsRespectConnectionAccess(t *testing.T) {
	s := newTestServer(t)
	for _, id := range []string{"mine", "theirs"} {
		if _, err := s.db.Exec(`INSERT INTO connections (id, name, type, host, port, auth_type, verify_tls, behind_reverse_proxy, created_at, updated_at)
			VALUES (?, ?, 'pve', '127.0.0.1', 1, 'token', 0, 0, 'x', 'x')`, id, id); err != nil {
			t.Fatal(err)
		}
	}
	args := func(conn string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"connectionId":%q,"node":"n1","type":"qemu","vmid":100,"name":"x","cores":2,"memoryMb":512,"template":"t","newId":101,"snapshotName":"s","service":"pveproxy","action":"start","direction":"in","cidr":"10.0.0.0/24","setName":"s1","groupName":"g1","jobId":"j","storage":"local","sid":"vm:100","group":"g","nodes":"n1","id":"i","options":{"k":"v"},"vnet":"v","zone":"z","devpath":"/dev/sdb","devices":["/dev/sdb"],"raidLevel":"single","guest":100,"target":"n2","schedule":"sat 02:00","enable":true,"enabled":true}`, conn))
	}
	user := func(mine, theirs auth.AccessLevel) *auth.User {
		return &auth.User{ID: "u", Access: auth.Access{Connections: map[string]auth.AccessLevel{"mine": mine, "theirs": theirs}}}
	}
	for name := range toolHandlers {
		if name == "list_connections" || name == "list_alerts" {
			continue // take no connection; filtered instead, below
		}
		text, isErr := s.CallTool(t.Context(), user(auth.AccessManager, auth.AccessNone), "chat", name, args("theirs"))
		if !isErr || !strings.Contains(text, "connection not found") {
			t.Errorf("%s on a hidden connection: %q", name, text)
		}
		if IsReadOnly(name) {
			continue
		}
		text, isErr = s.CallTool(t.Context(), user(auth.AccessManager, auth.AccessViewer), "chat", name, args("theirs"))
		if !isErr || !strings.Contains(text, "access to the cluster") {
			t.Errorf("%s as a viewer: %q", name, text)
		}
		text, _ = s.CallTool(t.Context(), user(auth.AccessOperator, auth.AccessNone), "chat", name, args("mine"))
		if refused := strings.Contains(text, "access to the cluster"); refused == operatorTools[name] {
			t.Errorf("%s as an operator: refused = %v (%q)", name, refused, text)
		}
	}
	text, _ := s.CallTool(t.Context(), user(auth.AccessViewer, auth.AccessNone), "chat", "list_connections", json.RawMessage(`{}`))
	if !strings.Contains(text, "mine") || strings.Contains(text, "theirs") {
		t.Errorf("list_connections = %s", text)
	}
	for level, want := range map[auth.AccessLevel]int{auth.AccessViewer: len(lookOnlyTools), auth.AccessOperator: len(lookOnlyTools) + len(operatorTools), auth.AccessManager: len(toolDefinitions)} {
		if got := len(ToolsFor(&auth.User{Access: auth.Access{Default: level}})); got != want {
			t.Errorf("%s is offered %d tools, want %d", level, got, want)
		}
	}
}
