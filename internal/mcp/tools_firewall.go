package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"pvecenter/internal/auth"
	"pvecenter/internal/pve"
)

// Changing tools: firewall and security. Registered in tools_actions.go.

//
// The rule's own direction ("in"/"out") is exposed as "direction" rather
// than "type" — guest-scoped tools already use "type" for the guest kind
// (qemu/lxc), and the two would collide in one flat argument object.

type firewallRuleArgs struct {
	Direction string `json:"direction"`
	Action    string `json:"action"`
	Source    string `json:"source,omitempty"`
	Dest      string `json:"dest,omitempty"`
	Proto     string `json:"proto,omitempty"`
	Dport     string `json:"dport,omitempty"`
	Sport     string `json:"sport,omitempty"`
	Macro     string `json:"macro,omitempty"`
	Comment   string `json:"comment,omitempty"`
	Enable    bool   `json:"enable,omitempty"`
}

func (a firewallRuleArgs) toRule() pve.NewFirewallRule {
	return pve.NewFirewallRule{
		Type: a.Direction, Action: a.Action, Source: a.Source, Dest: a.Dest,
		Proto: a.Proto, Dport: a.Dport, Sport: a.Sport, Macro: a.Macro, Comment: a.Comment, Enable: a.Enable,
	}
}

type addGuestFirewallRuleArgs struct {
	guestArgs
	firewallRuleArgs
}

func toolAddGuestFirewallRule(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a addGuestFirewallRuleArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Type == "" || a.VMID == 0 || a.Direction == "" || a.Action == "" {
		return errorResult("connectionId, node, type, vmid, direction, and action are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.AddGuestFirewallRule(ctx, a.Type, a.Node, a.VMID, a.toRule()); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "firewall.rule.create", "vm", fmt.Sprintf("%s/%s/%d", a.Node, a.Type, a.VMID))
	return textResult("firewall rule added")
}

type addNodeFirewallRuleArgs struct {
	nodeArgs
	firewallRuleArgs
}

func toolAddNodeFirewallRule(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a addNodeFirewallRuleArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Direction == "" || a.Action == "" {
		return errorResult("connectionId, node, direction, and action are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.AddNodeFirewallRule(ctx, a.Node, a.toRule()); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "firewall.rule.create", "firewall", "node:"+a.Node)
	return textResult("firewall rule added")
}

type addClusterFirewallRuleArgs struct {
	ConnectionID string `json:"connectionId"`
	firewallRuleArgs
}

func toolAddClusterFirewallRule(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a addClusterFirewallRuleArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Direction == "" || a.Action == "" {
		return errorResult("connectionId, direction, and action are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.AddClusterFirewallRule(ctx, a.toRule()); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "firewall.rule.create", "firewall", a.Action+" "+a.Source+"->"+a.Dest)
	return textResult("firewall rule added")
}

type aliasArgs struct {
	ConnectionID string `json:"connectionId"`
	Name         string `json:"name"`
	CIDR         string `json:"cidr"`
	Comment      string `json:"comment,omitempty"`
}

func toolAddFirewallAlias(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a aliasArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Name == "" || a.CIDR == "" {
		return errorResult("connectionId, name, and cidr are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.AddFirewallAlias(ctx, a.Name, a.CIDR, a.Comment); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "firewall.alias.create", "firewall", a.Name)
	return textResult("alias created")
}

type ipsetArgs struct {
	ConnectionID string `json:"connectionId"`
	Name         string `json:"name"`
	Comment      string `json:"comment,omitempty"`
}

func toolAddFirewallIPSet(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a ipsetArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Name == "" {
		return errorResult("connectionId and name are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.AddFirewallIPSet(ctx, a.Name, a.Comment); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "firewall.ipset.create", "firewall", a.Name)
	return textResult("IP set created")
}

type ipsetEntryArgs struct {
	ConnectionID string `json:"connectionId"`
	SetName      string `json:"setName"`
	CIDR         string `json:"cidr"`
	Comment      string `json:"comment,omitempty"`
}

func toolAddFirewallIPSetEntry(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a ipsetEntryArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.SetName == "" || a.CIDR == "" {
		return errorResult("connectionId, setName, and cidr are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.AddFirewallIPSetEntry(ctx, a.SetName, a.CIDR, a.Comment); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "firewall.ipset.add-entry", "firewall", a.SetName+"/"+a.CIDR)
	return textResult("IP set entry added")
}

func toolCreateFirewallSecurityGroup(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a ipsetArgs // same shape: connectionId, name, comment
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Name == "" {
		return errorResult("connectionId and name are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.CreateFirewallSecurityGroup(ctx, a.Name, a.Comment); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "firewall.security-group.create", "firewall", a.Name)
	return textResult("security group created")
}

type securityGroupRuleArgs struct {
	ConnectionID string `json:"connectionId"`
	GroupName    string `json:"groupName"`
	firewallRuleArgs
}

func toolAddSecurityGroupRule(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a securityGroupRuleArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.GroupName == "" || a.Direction == "" || a.Action == "" {
		return errorResult("connectionId, groupName, direction, and action are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.AddSecurityGroupRule(ctx, a.GroupName, a.toRule()); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "firewall.security-group.add-rule", "firewall", a.GroupName)
	return textResult("rule added to security group")
}

type guestFirewallOptionsArgs struct {
	guestArgs
	Enable bool `json:"enable"`
}

func toolUpdateGuestFirewallOptions(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a guestFirewallOptionsArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Type == "" || a.VMID == 0 {
		return errorResult("connectionId, node, type, and vmid are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.UpdateGuestFirewallOptions(ctx, a.Type, a.Node, a.VMID, a.Enable); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "firewall.options.update", "vm", fmt.Sprintf("%s/%s/%d", a.Node, a.Type, a.VMID))
	return textResult(fmt.Sprintf("guest firewall enable=%v", a.Enable))
}

type clusterFirewallOptionsArgs struct {
	ConnectionID string `json:"connectionId"`
	Enable       bool   `json:"enable"`
}

func toolUpdateClusterFirewallOptions(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a clusterFirewallOptionsArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" {
		return errorResult("connectionId is required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.UpdateClusterFirewallOptions(ctx, a.Enable); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "firewall.options.update", "firewall", fmt.Sprintf("enable=%v", a.Enable))
	return textResult(fmt.Sprintf("cluster firewall enable=%v", a.Enable))
}
