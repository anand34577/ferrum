package mcp

import (
	"context"
	"encoding/json"

	"pvecenter/internal/auth"
	"pvecenter/internal/pve"
)

// Changing tools: storage and SDN. Registered in tools_actions.go.

type storageArgs struct {
	ConnectionID string            `json:"connectionId"`
	Storage      string            `json:"storage"`
	Type         string            `json:"type,omitempty"` // required for create; ignored for update
	Content      string            `json:"content,omitempty"`
	Nodes        string            `json:"nodes,omitempty"`
	Shared       bool              `json:"shared,omitempty"`
	Disable      bool              `json:"disable,omitempty"`
	Extra        map[string]string `json:"extra,omitempty"`
}

func (a storageArgs) toOptions() pve.CreateStorageOptions {
	return pve.CreateStorageOptions{
		Storage: a.Storage, Type: a.Type, Content: a.Content, Nodes: a.Nodes,
		Shared: a.Shared, Disable: a.Disable, Extra: a.Extra,
	}
}

func toolCreateStorage(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a storageArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Storage == "" || a.Type == "" {
		return errorResult("connectionId, storage, and type are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.CreateStorage(ctx, a.toOptions()); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "storage.create", "storage", a.Storage)
	return textResult("storage pool created")
}

func toolUpdateStorage(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a storageArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Storage == "" {
		return errorResult("connectionId and storage are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.UpdateStorage(ctx, a.Storage, a.toOptions()); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "storage.update", "storage", a.Storage)
	return textResult("storage pool updated")
}

type sdnMapArgs struct {
	ConnectionID string            `json:"connectionId"`
	Name         string            `json:"name"`
	Options      map[string]string `json:"options,omitempty"`
}

func toolCreateSDNZone(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a sdnMapArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Name == "" {
		return errorResult("connectionId and name (the zone id) are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.CreateSDNZone(ctx, a.Name, a.Options); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "sdn.zone.create", "sdn", a.Name)
	return textResult("SDN zone created — call apply_sdn_config to activate it")
}

type createSDNVnetArgs struct {
	ConnectionID string `json:"connectionId"`
	Vnet         string `json:"vnet"`
	Zone         string `json:"zone"`
	Alias        string `json:"alias,omitempty"`
	Tag          int    `json:"tag,omitempty"`
	VLANAware    bool   `json:"vlanAware,omitempty"`
}

func toolCreateSDNVnet(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a createSDNVnetArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Vnet == "" || a.Zone == "" {
		return errorResult("connectionId, vnet, and zone are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.CreateSDNVnet(ctx, a.Vnet, a.Zone, a.Alias, a.Tag, a.VLANAware); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "sdn.vnet.create", "sdn", a.Vnet)
	return textResult("SDN vnet created — call apply_sdn_config to activate it")
}

type createSDNSubnetArgs struct {
	ConnectionID string `json:"connectionId"`
	Vnet         string `json:"vnet"`
	CIDR         string `json:"cidr"`
	Gateway      string `json:"gateway,omitempty"`
	SNAT         bool   `json:"snat,omitempty"`
}

func toolCreateSDNSubnet(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a createSDNSubnetArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Vnet == "" || a.CIDR == "" {
		return errorResult("connectionId, vnet, and cidr are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.CreateSDNSubnet(ctx, a.Vnet, a.CIDR, a.Gateway, a.SNAT); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "sdn.subnet.create", "sdn", a.Vnet+"/"+a.CIDR)
	return textResult("SDN subnet created — call apply_sdn_config to activate it")
}

func toolCreateSDNController(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a sdnMapArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Name == "" {
		return errorResult("connectionId and name (the controller id) are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.CreateSDNController(ctx, a.Name, a.Options); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "sdn.controller.create", "sdn", a.Name)
	return textResult("SDN controller created — call apply_sdn_config to activate it")
}

func toolCreateSDNIPAM(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a sdnMapArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Name == "" {
		return errorResult("connectionId and name (the IPAM id) are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	if err := client.CreateSDNIPAM(ctx, a.Name, a.Options); err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "sdn.ipam.create", "sdn", a.Name)
	return textResult("SDN IPAM created — call apply_sdn_config to activate it")
}

func toolApplySDNConfig(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a connectionIDArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" {
		return errorResult("connectionId is required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.ApplySDNConfig(ctx)
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "sdn.apply", "sdn", "")
	return textResult("SDN configuration applied — task " + upid)
}

// diskStorageArgs backs the create_zfs_pool/create_lvm_storage/
// create_lvm_thin_storage/create_directory_storage tools — they all take the
// same node+device+name+addStorage shape (see internal/pve/disks.go); ZFS
// additionally takes a device list and RAID level instead of one devpath.
type diskStorageArgs struct {
	nodeArgs
	Name       string `json:"name"`
	AddStorage bool   `json:"addStorage,omitempty"`
}

type createDiskBackedStorageArgs struct {
	diskStorageArgs
	Devpath string `json:"devpath"`
}

func toolCreateLVMStorage(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a createDiskBackedStorageArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Devpath == "" || a.Name == "" {
		return errorResult("connectionId, node, devpath, and name are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.CreateLVMStorage(ctx, a.Node, a.Devpath, a.Name, a.AddStorage)
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "storage.lvm.create", "storage", a.Name)
	return textResult("LVM storage creation started — task " + upid)
}

func toolCreateLVMThinStorage(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a createDiskBackedStorageArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Devpath == "" || a.Name == "" {
		return errorResult("connectionId, node, devpath, and name are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.CreateLVMThinStorage(ctx, a.Node, a.Devpath, a.Name, a.AddStorage)
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "storage.lvmthin.create", "storage", a.Name)
	return textResult("LVM-thin storage creation started — task " + upid)
}

func toolCreateDirectoryStorage(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a createDiskBackedStorageArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Devpath == "" || a.Name == "" {
		return errorResult("connectionId, node, devpath, and name are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.CreateDirectoryStorage(ctx, a.Node, a.Devpath, a.Name, a.AddStorage)
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "storage.directory.create", "storage", a.Name)
	return textResult("directory storage creation started — task " + upid)
}

type createZFSPoolArgs struct {
	diskStorageArgs
	Devices   []string `json:"devices"`
	RaidLevel string   `json:"raidLevel"`
	Ashift    int      `json:"ashift,omitempty"`
}

func toolCreateZFSPool(ctx context.Context, s *Server, user *auth.User, args json.RawMessage) toolCallResult {
	if r, ok := mayChange(user); !ok {
		return r
	}
	var a createZFSPoolArgs
	if err := json.Unmarshal(args, &a); err != nil || a.ConnectionID == "" || a.Node == "" || a.Name == "" || len(a.Devices) == 0 || a.RaidLevel == "" {
		return errorResult("connectionId, node, name, devices, and raidLevel are required")
	}
	client, err := s.clientFor(ctx, user, a.ConnectionID, auth.AccessManager)
	if err != nil {
		return errorResult(err.Error())
	}
	upid, err := client.CreateZFSPool(ctx, a.Node, a.Name, a.Devices, a.RaidLevel, a.Ashift, a.AddStorage)
	if err != nil {
		return errorResult(err.Error())
	}
	auditMCP(s, ctx, user, "storage.zfs.create", "storage", a.Name)
	return textResult("ZFS pool creation started — task " + upid)
}
