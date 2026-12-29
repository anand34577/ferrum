package mcp

import (
	"context"
	"encoding/json"

	"pvecenter/internal/auth"
)

// Changing tools: high availability. Registered in tools_actions.go.

type addHAResourceArgs struct {
	ConnectionID string `json:"connectionId"`
	SID          string `json:"sid"`
	Group        string `json:"group,omitempty"`
	MaxRestart   int    `json:"maxRestart,omitempty"`
	MaxRelocate  int    `json:"maxRelocate,omitempty"`
}

func toolAddHAResource(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a addHAResourceArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.SID == "" {
		return errorResult("connectionId and sid are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.AddHAResource(ctx, a.SID, a.Group, a.MaxRestart, a.MaxRelocate); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "ha.add-resource", "ha", a.SID)
	return textResult("HA resource added")
}

// updateHAResourceArgs uses pointers (unlike addHAResourceArgs) so an
// omitted field means "leave as-is" — 0 is a legitimate explicit value for
// MaxRestart/MaxRelocate, so a plain int can't distinguish "unset" from
// "set to zero"; -1 is pve.Client's own sentinel for "leave as-is" here.
type updateHAResourceArgs struct {
	ConnectionID string  `json:"connectionId"`
	SID          string  `json:"sid"`
	Group        *string `json:"group,omitempty"`
	MaxRestart   *int    `json:"maxRestart,omitempty"`
	MaxRelocate  *int    `json:"maxRelocate,omitempty"`
	Comment      *string `json:"comment,omitempty"`
}

func toolUpdateHAResource(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a updateHAResourceArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.SID == "" {
		return errorResult("connectionId and sid are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	group, maxRestart, maxRelocate, comment := "", -1, -1, ""
	if a.Group != nil {
		group = *a.Group
	}
	if a.MaxRestart != nil {
		maxRestart = *a.MaxRestart
	}
	if a.MaxRelocate != nil {
		maxRelocate = *a.MaxRelocate
	}
	if a.Comment != nil {
		comment = *a.Comment
	}
	if err := client.UpdateHAResource(ctx, a.SID, group, maxRestart, maxRelocate, comment); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "ha.update-resource", "ha", a.SID)
	return textResult("HA resource updated")
}

type createHAGroupArgs struct {
	ConnectionID string `json:"connectionId"`
	Group        string `json:"group"`
	Nodes        string `json:"nodes"`
	Restricted   bool   `json:"restricted,omitempty"`
	NoFailback   bool   `json:"nofailback,omitempty"`
	Comment      string `json:"comment,omitempty"`
}

func toolCreateHAGroup(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a createHAGroupArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Group == "" || a.Nodes == "" {
		return errorResult("connectionId, group, and nodes are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.CreateHAGroup(ctx, a.Group, a.Nodes, a.Restricted, a.NoFailback, a.Comment); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "ha.group.create", "ha", a.Group)
	return textResult("HA group created")
}

// haOptionsArgs backs update_ha_group/create_ha_rule/update_ha_rule — all
// three take a free-form string map on the PVE side (pve.Client already
// accepts map[string]string for these), so there's no fixed field list to
// declare beyond the identifier.
type haOptionsArgs struct {
	ConnectionID string            `json:"connectionId"`
	ID           string            `json:"id"` // group name, or rule id
	Options      map[string]string `json:"options"`
}

func toolUpdateHAGroup(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a haOptionsArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.ID == "" {
		return errorResult("connectionId and id (the group name) are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.UpdateHAGroup(ctx, a.ID, a.Options); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "ha.group.update", "ha", a.ID)
	return textResult("HA group updated")
}

func toolCreateHARule(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a haOptionsArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.ID == "" {
		return errorResult("connectionId and id are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.CreateHARule(ctx, a.ID, a.Options); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "ha.rule.create", "ha", a.ID)
	return textResult("HA rule created")
}

func toolUpdateHARule(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a haOptionsArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.ID == "" {
		return errorResult("connectionId and id are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.UpdateHARule(ctx, a.ID, a.Options); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "ha.rule.update", "ha", a.ID)
	return textResult("HA rule updated")
}
