package mcp

import (
	"context"
	"encoding/json"

	"pvecenter/internal/auth"
	"pvecenter/internal/pve"
)

// Changing tools: backup and replication. Registered in tools_actions.go.

type backupJobArgs struct {
	ConnectionID string `json:"connectionId"`
	JobID        string `json:"jobId,omitempty"` // required for update, ignored for create
	Schedule     string `json:"schedule"`
	Storage      string `json:"storage"`
	VMIDs        string `json:"vmids,omitempty"` // comma-separated, empty = all guests
	Mode         string `json:"mode,omitempty"`
	Compress     string `json:"compress,omitempty"`
	Enabled      bool   `json:"enabled,omitempty"`
	Comment      string `json:"comment,omitempty"`
	Prune        int    `json:"prune,omitempty"`
}

func (a backupJobArgs) toOptions() pve.CreateBackupJobOptions {
	return pve.CreateBackupJobOptions{
		Schedule: a.Schedule, Storage: a.Storage, VMIDs: a.VMIDs, Mode: a.Mode,
		Compress: a.Compress, Enabled: a.Enabled, Comment: a.Comment, Prune: a.Prune,
	}
}

func toolCreateBackupJob(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a backupJobArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Schedule == "" || a.Storage == "" {
		return errorResult("connectionId, schedule, and storage are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.CreateBackupJob(ctx, a.toOptions()); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "backup-job.create", "backup", a.Storage)
	return textResult("backup job created")
}

func toolUpdateBackupJob(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a backupJobArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.JobID == "" {
		return errorResult("connectionId and jobId are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.UpdateBackupJob(ctx, a.JobID, a.toOptions()); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "backup-job.update", "backup", a.JobID)
	return textResult("backup job updated")
}

type runBackupArgs struct {
	nodeArgs
	Storage string   `json:"storage"`
	VMIDs   []string `json:"vmids,omitempty"`
	Mode    string   `json:"mode,omitempty"`
}

func toolRunBackupNow(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a runBackupArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Storage == "" {
		return errorResult("connectionId, node, and storage are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessOperator)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.RunBackupNow(ctx, a.Node, a.Storage, a.VMIDs, a.Mode)
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "backup.run", "backup", a.Node+"/"+a.Storage)
	return textResult("backup started — task " + upid)
}

type replicationJobArgs struct {
	ConnectionID string `json:"connectionId"`
	JobID        string `json:"jobId,omitempty"` // required for create (as "id"); ignored for update
	Guest        int    `json:"guest,omitempty"`
	Target       string `json:"target"`
	Schedule     string `json:"schedule,omitempty"`
	Comment      string `json:"comment,omitempty"`
	Disable      bool   `json:"disable,omitempty"`
}

func (a replicationJobArgs) toOptions() pve.CreateReplicationJobOptions {
	return pve.CreateReplicationJobOptions{
		ID: a.JobID, Guest: a.Guest, Target: a.Target, Schedule: a.Schedule, Comment: a.Comment, Disable: a.Disable,
	}
}

func toolCreateReplicationJob(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a replicationJobArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.JobID == "" || a.Guest == 0 || a.Target == "" {
		return errorResult("connectionId, jobId, guest, and target are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.CreateReplicationJob(ctx, a.toOptions()); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "replication-job.create", "replication", a.JobID)
	return textResult("replication job created")
}

func toolUpdateReplicationJob(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a replicationJobArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.JobID == "" {
		return errorResult("connectionId and jobId are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.UpdateReplicationJob(ctx, a.JobID, a.toOptions()); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "replication-job.update", "replication", a.JobID)
	return textResult("replication job updated")
}

type runReplicationArgs struct {
	nodeArgs
	JobID string `json:"jobId"`
}

func toolRunReplicationNow(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a runReplicationArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.JobID == "" {
		return errorResult("connectionId, node, and jobId are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.ScheduleReplicationNow(ctx, a.Node, a.JobID)
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "replication.run", "node", a.Node+"/"+a.JobID)
	return textResult("replication started — task " + upid)
}
