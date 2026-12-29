package connections

import (
	"context"
	"errors"
	"strings"
)

// ErrWrongType is returned when a connection is asked for the client of the
// other product: a Backup Server driven as a VE cluster, or the reverse.
var ErrWrongType = errors.New("connection type mismatch")

// ErrNotFound is returned for a connection id that isn't stored (any more).
var ErrNotFound = errors.New("connection not found")

// ErrSlow is returned in place of data when a host hasn't answered yet and
// the caller chose not to keep waiting.
var ErrSlow = errors.New("still waiting for the server to answer")

// Explain turns a failure to talk to a Proxmox server into what happened and
// what to check, for someone who doesn't read Go error strings. The original
// error belongs next to it (a detail toggle, a log), not in place of it.
func Explain(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrSlow):
		return "The server is slow to answer. PVECenter is still waiting and will show its data when it arrives."
	case errors.Is(err, ErrWrongType):
		return "That feature isn't available for this type of connection. Proxmox VE and Proxmox Backup Server offer different ones."
	case errors.Is(err, ErrNotFound):
		return "This connection no longer exists."
	case errors.Is(err, context.DeadlineExceeded):
		return explainTimeout
	}
	return ExplainText(err.Error())
}

const explainTimeout = "The server didn't answer in time. Check that it is switched on and not overloaded, and that a firewall isn't blocking its port."

// ExplainText is Explain for an error that only survives as stored text.
func ExplainText(raw string) string {
	s := strings.ToLower(raw)
	has := func(subs ...string) bool {
		for _, sub := range subs {
			if strings.Contains(s, sub) {
				return true
			}
		}
		return false
	}
	switch {
	case raw == "":
		return ""
	case has("fingerprint mismatch"):
		return "The server's certificate changed and no longer matches the saved fingerprint. If you renewed it, update the fingerprint in the connection's settings. If you didn't, find out why before trusting it."
	case has("x509", "certificate", "tls: "):
		return "The server's certificate isn't trusted. Install a valid certificate on it, or save its fingerprint in the connection's settings."
	case has("no such host", "server misbehaving", "name resolution"):
		return "The server's name couldn't be found. Check the address in the connection's settings, and your DNS."
	case has("connection refused", "actively refused"):
		return "The server refused the connection. Check that the Proxmox web service is running and that the port is right."
	case has("no route to host", "network is unreachable", "unreachable host", "unreachable network"):
		return "The server can't be reached over the network. Check that it is switched on and connected."
	case has("timeout", "deadline exceeded", "timed out", "failed to respond"):
		return explainTimeout
	case has("login failed", "unauthorized", "(401)"):
		return "The server rejected the saved sign-in. Update the password or API token in the connection's settings."
	case has("(403)", "permission check failed"):
		return "The saved account isn't allowed to do this. Give it the needed permissions in Proxmox."
	case has("(500)", "(501)", "(502)", "(503)", "(504)", "(595)", "(596)"):
		return "The server answered with an error of its own. Check its status in Proxmox."
	case has("eof", "connection reset", "broken pipe", "forcibly closed"):
		return "The server closed the connection. It may be restarting. PVECenter will try again."
	case has("cipher", "decrypt", "message authentication failed"):
		return "The saved credentials can't be read. PVECenter's secret may have changed. Enter the password or token again in the connection's settings."
	}
	return "PVECenter couldn't talk to this server. Check that it is switched on and that the connection's settings are right."
}
