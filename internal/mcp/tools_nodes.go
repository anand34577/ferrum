package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"pvecenter/internal/auth"
	"pvecenter/internal/pve"
)

// Changing tools: node operations. Registered in tools_actions.go.

func toolWakeOnLan(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a nodeArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" {
		return errorResult("connectionId and node are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	result, err := client.WakeOnLan(ctx, a.Node)
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "node.wakeonlan", "node", a.Node)
	return textResult(result)
}

func toolStartAllGuests(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a nodeArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" {
		return errorResult("connectionId and node are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.StartAllGuests(ctx, a.Node)
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "node.startall", "node", a.Node)
	return textResult("starting all guests on " + a.Node + " — task " + upid)
}

func toolStopAllGuests(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a nodeArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" {
		return errorResult("connectionId and node are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.StopAllGuests(ctx, a.Node)
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "node.stopall", "node", a.Node)
	return textResult("stopping all guests on " + a.Node + " — task " + upid)
}

// allowedNodeServiceActions excludes "stop" — restarting/reloading a system
// service is recoverable within seconds; stopping one (pveproxy, pvedaemon,
// corosync, ...) can strand the node the same way shutdownNode would, which
// is exactly the class of action this tool catalog leaves out.
var allowedNodeServiceActions = map[string]bool{"start": true, "restart": true, "reload": true}

type nodeServiceArgs struct {
	nodeArgs
	Service string `json:"service"`
	Action  string `json:"action"`
}

func toolNodeServiceAction(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a nodeServiceArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Service == "" || a.Action == "" {
		return errorResult("connectionId, node, service, and action are required")
	}
	if !allowedNodeServiceActions[a.Action] {
		return errorResult("action must be one of: start, restart, reload (stop is not exposed here)")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.NodeServiceAction(ctx, a.Node, a.Service, a.Action); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "node.service."+a.Action, "node", a.Node+"/"+a.Service)
	return textResult(fmt.Sprintf("%s %sed on %s", a.Service, a.Action, a.Node))
}

func toolAptRefresh(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a nodeArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" {
		return errorResult("connectionId and node are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.RefreshAptIndex(ctx, a.Node)
	if err != nil {
		return errorResult(err.Error())
	}
	return textResult("package index refresh started — task " + upid)
}

func toolAptUpgrade(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a nodeArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" {
		return errorResult("connectionId and node are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.UpgradeNode(ctx, a.Node)
	if err != nil {
		if errors.Is(err, pve.ErrUpgradeNotSupported) {
			return errorResult("package upgrade is not supported on this node/platform")
		}
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "node.upgrade", "node", a.Node)
	return textResult("package upgrade started on " + a.Node + " — task " + upid)
}
