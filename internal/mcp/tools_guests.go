package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"pvecenter/internal/auth"
	"pvecenter/internal/pve"
)

// Changing tools: guest lifecycle. Registered in tools_actions.go.

type createVMArgs struct {
	ConnectionID string `json:"connectionId"`
	Node         string `json:"node"`
	VMID         int    `json:"vmid,omitempty"` // 0 = auto-assign via NextID
	Name         string `json:"name,omitempty"`
	Cores        int    `json:"cores"`
	MemoryMB     int    `json:"memoryMb"`
	Storage      string `json:"storage,omitempty"`
	DiskGB       int    `json:"diskGb,omitempty"`
	ISO          string `json:"iso,omitempty"`
	Bridge       string `json:"bridge,omitempty"`
	CIUser       string `json:"ciUser,omitempty"`
	CIPassword   string `json:"ciPassword,omitempty"`
	SSHPublicKey string `json:"sshPublicKey,omitempty"`
	IPConfig     string `json:"ipConfig,omitempty"`
}

func toolCreateVM(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a createVMArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Cores <= 0 || a.MemoryMB <= 0 {
		return errorResult("connectionId, node, cores, and memoryMb are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if a.VMID == 0 {
		if a.VMID, err = client.NextID(ctx); err != nil {
			return errorResult(err.Error())
		}
	}
	upid, err := client.CreateVM(ctx, pve.CreateVMOptions{
		VMID: a.VMID, Name: a.Name, Node: a.Node, Cores: a.Cores, Memory: a.MemoryMB,
		Storage: a.Storage, DiskGB: a.DiskGB, ISO: a.ISO, Bridge: a.Bridge,
		CIUser: a.CIUser, CIPassword: a.CIPassword, SSHPublicKey: a.SSHPublicKey, IPConfig: a.IPConfig,
	})
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "vm.create", "vm", fmt.Sprintf("%s/qemu/%d", a.Node, a.VMID))
	return textResult(fmt.Sprintf("VM %d created on %s — task %s", a.VMID, a.Node, upid))
}

type createLXCArgs struct {
	ConnectionID string `json:"connectionId"`
	Node         string `json:"node"`
	VMID         int    `json:"vmid,omitempty"`
	Hostname     string `json:"hostname,omitempty"`
	Cores        int    `json:"cores"`
	MemoryMB     int    `json:"memoryMb"`
	Storage      string `json:"storage,omitempty"`
	DiskGB       int    `json:"diskGb,omitempty"`
	Template     string `json:"template"`
	Bridge       string `json:"bridge,omitempty"`
	Password     string `json:"password,omitempty"`
	SSHPublicKey string `json:"sshPublicKey,omitempty"`
	IPConfig     string `json:"ipConfig,omitempty"`
	Unprivileged bool   `json:"unprivileged,omitempty"`
}

func toolCreateLXC(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a createLXCArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Cores <= 0 || a.MemoryMB <= 0 || a.Template == "" {
		return errorResult("connectionId, node, cores, memoryMb, and template are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if a.VMID == 0 {
		if a.VMID, err = client.NextID(ctx); err != nil {
			return errorResult(err.Error())
		}
	}
	upid, err := client.CreateLXC(ctx, pve.CreateLXCOptions{
		VMID: a.VMID, Hostname: a.Hostname, Node: a.Node, Cores: a.Cores, Memory: a.MemoryMB,
		Storage: a.Storage, DiskGB: a.DiskGB, Template: a.Template, Bridge: a.Bridge,
		Password: a.Password, SSHPublicKey: a.SSHPublicKey, IPConfig: a.IPConfig, Unprivileged: a.Unprivileged,
	})
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "lxc.create", "vm", fmt.Sprintf("%s/lxc/%d", a.Node, a.VMID))
	return textResult(fmt.Sprintf("container %d created on %s — task %s", a.VMID, a.Node, upid))
}

type cloneGuestArgs struct {
	guestArgs
	NewID       int    `json:"newId"`
	Name        string `json:"name,omitempty"`
	TargetNode  string `json:"targetNode,omitempty"`
	Full        bool   `json:"full,omitempty"`
	Storage     string `json:"storage,omitempty"`
	Description string `json:"description,omitempty"`
}

func toolCloneGuest(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a cloneGuestArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Type == "" || a.VMID == 0 || a.NewID == 0 {
		return errorResult("connectionId, node, type, vmid, and newId are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.CloneGuest(ctx, a.Type, a.Node, a.VMID, pve.CloneOptions{
		NewID: a.NewID, Name: a.Name, TargetNode: a.TargetNode, Full: a.Full, Storage: a.Storage, Description: a.Description,
	})
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "vm.clone", "vm", fmt.Sprintf("%s/%s/%d", a.Node, a.Type, a.VMID))
	return textResult(fmt.Sprintf("clone of %s/%d to new VMID %d started — task %s", a.Type, a.VMID, a.NewID, upid))
}

func toolListSnapshots(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	var a guestArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Type == "" || a.VMID == 0 {
		return errorResult("connectionId, node, type, and vmid are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessViewer)
	if err != nil {
		return errorResult(err.Error())
	}
	snaps, err := client.ListSnapshots(ctx, a.Type, a.Node, a.VMID)
	if err != nil {
		return errorResult(err.Error())
	}
	return jsonResult(snaps)
}

type createSnapshotArgs struct {
	guestArgs
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	IncludeState bool   `json:"includeState,omitempty"`
}

func toolCreateSnapshot(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a createSnapshotArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Type == "" || a.VMID == 0 || a.Name == "" {
		return errorResult("connectionId, node, type, vmid, and name are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessOperator)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.CreateSnapshot(ctx, a.Type, a.Node, a.VMID, a.Name, a.Description, a.IncludeState)
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "vm.snapshot.create", "vm", fmt.Sprintf("%s/%s/%d", a.Node, a.Type, a.VMID))
	return textResult(fmt.Sprintf("snapshot %q created — task %s", a.Name, upid))
}

type rollbackSnapshotArgs struct {
	guestArgs
	SnapshotName string `json:"snapshotName"`
}

func toolRollbackSnapshot(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a rollbackSnapshotArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Type == "" || a.VMID == 0 || a.SnapshotName == "" {
		return errorResult("connectionId, node, type, vmid, and snapshotName are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessOperator)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.RollbackSnapshot(ctx, a.Type, a.Node, a.VMID, a.SnapshotName)
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "vm.snapshot.rollback", "vm", fmt.Sprintf("%s/%s/%d", a.Node, a.Type, a.VMID))
	return textResult(fmt.Sprintf("rolled back to snapshot %q — task %s", a.SnapshotName, upid))
}

func toolUnlockGuest(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a guestArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Type == "" || a.VMID == 0 {
		return errorResult("connectionId, node, type, and vmid are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.UnlockGuest(ctx, a.Type, a.Node, a.VMID); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "vm.unlock", "vm", fmt.Sprintf("%s/%s/%d", a.Node, a.Type, a.VMID))
	return textResult("unlocked")
}

func toolSetGuestTemplate(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a guestArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Type == "" || a.VMID == 0 {
		return errorResult("connectionId, node, type, and vmid are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.SetTemplate(ctx, a.Type, a.Node, a.VMID); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "vm.convert-template", "vm", fmt.Sprintf("%s/%s/%d", a.Node, a.Type, a.VMID))
	return textResult("converted to template")
}
