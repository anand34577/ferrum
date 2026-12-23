package mcp

import (
	"context"

	"ferrum/internal/auth"
)

// This file registers every mutating tool that isn't a plain delete — guest
// lifecycle, node operations, firewall/security, and backup/replication/HA/
// storage/SDN management — to the catalog tools.go started with read-only
// lookups plus guest_power_action. Every tool here follows the same shape
// that established: a thin wrapper around an existing pve.Client method (no
// new business logic), admin-gated the same way guest_power_action already
// is, audited on success, and registered into the shared toolDefinitions/
// toolHandlers below via init().
//
// Deliberately left out (tracked as a follow-up, not an oversight): actions
// that are just as destructive as a delete even though they aren't one —
// migrate/resize/move-disk on a running guest, reboot/shutdown a node,
// wiping a disk, revoking a certificate, and removing a node from the
// cluster. node_service_action is included but restricted to start/restart/
// reload — "stop" is excluded for the same reason.

// requireAdmin is the guest_power_action admin check, repeated rather than
// abstracted — every mutating handler below needs the exact same two lines,
// and they're already the established pattern in this package.
func requireAdmin(user *auth.User) (toolCallResult, bool) {
	if user == nil || !user.IsAdmin {
		return errorResult("admin access required for this operation"), false
	}
	return toolCallResult{}, true
}

// prop is one JSON-schema property for buildSchema — tools.go's
// schemaRequired only ever builds all-string schemas; the tools below need a
// mix of string/integer/boolean/object properties.
type prop struct {
	Type        string
	Description string
}

func buildSchema(props map[string]prop, required ...string) map[string]any {
	p := map[string]any{}
	for name, def := range props {
		p[name] = map[string]string{"type": def.Type, "description": def.Description}
	}
	s := map[string]any{"type": "object", "properties": p}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

const (
	descConnID = "The connection ID from list_connections."
	descNode   = "The node name."
	descGType  = "\"qemu\" or \"lxc\"."
	descVMID   = "The guest's numeric VMID."
)

// auditMCP records a mutating tool call the same way the REST handlers'
// s.audit(r, ...) does — MCP tools have no *http.Request to pull that from,
// so this is the ctx/user-based equivalent, skipped entirely (like
// toolGuestPowerAction already does) when no audit sink is wired up.
func auditMCP(s *Server, ctx context.Context, user *auth.User, action, category, target string) {
	if s.audit != nil {
		s.audit(ctx, user.ID, action, category, target+" (via MCP)")
	}
}

func init() {
	toolDefinitions = append(toolDefinitions,
		Tool{Name: "create_vm", Description: "Create a new VM on a node. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "vmid": {"integer", "Numeric VMID; omit to auto-assign."},
			"name": {"string", "Guest name."}, "cores": {"integer", "CPU core count."}, "memoryMb": {"integer", "Memory in MB."},
			"storage": {"string", "Target storage for the boot disk."}, "diskGb": {"integer", "Boot disk size in GB."},
			"iso": {"string", "Boot ISO volume, e.g. local:iso/ubuntu-24.04.iso."}, "bridge": {"string", "Network bridge, e.g. vmbr0."},
			"ciUser": {"string", "Cloud-init user (enables cloud-init when set)."}, "ciPassword": {"string", "Cloud-init password."},
			"sshPublicKey": {"string", "Cloud-init SSH public key."}, "ipConfig": {"string", "Cloud-init IP config, e.g. ip=dhcp."},
		}, "connectionId", "node", "cores", "memoryMb")},
		Tool{Name: "create_lxc", Description: "Create a new LXC container on a node. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "vmid": {"integer", "Numeric VMID; omit to auto-assign."},
			"hostname": {"string", "Container hostname."}, "cores": {"integer", "CPU core count."}, "memoryMb": {"integer", "Memory in MB."},
			"storage": {"string", "Target storage for the rootfs."}, "diskGb": {"integer", "Rootfs size in GB."},
			"template": {"string", "Template volume, e.g. local:vztmpl/ubuntu-24.04-standard_24.04-1_amd64.tar.zst."},
			"bridge":   {"string", "Network bridge, e.g. vmbr0."}, "password": {"string", "Root password."},
			"sshPublicKey": {"string", "SSH public key for root."}, "ipConfig": {"string", "IP config, e.g. ip=dhcp."},
			"unprivileged": {"boolean", "Create as an unprivileged container (recommended)."},
		}, "connectionId", "node", "cores", "memoryMb", "template")},
		Tool{Name: "clone_guest", Description: "Clone a VM/container to a new VMID. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "type": {"string", descGType}, "vmid": {"integer", "The source guest's VMID."},
			"newId": {"integer", "The new guest's VMID."}, "name": {"string", "Name for the clone."}, "targetNode": {"string", "Node for the clone; omit for the same node."},
			"full": {"boolean", "Full clone (true) vs linked clone (false, only valid from a template)."}, "storage": {"string", "Target storage (full clones only)."},
			"description": {"string", "Description for the clone."},
		}, "connectionId", "node", "type", "vmid", "newId")},
		Tool{Name: "list_snapshots", Description: "List snapshots of one VM/container.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "type": {"string", descGType}, "vmid": {"integer", descVMID},
		}, "connectionId", "node", "type", "vmid")},
		Tool{Name: "create_snapshot", Description: "Create a snapshot of a VM/container. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "type": {"string", descGType}, "vmid": {"integer", descVMID},
			"name": {"string", "Snapshot name."}, "description": {"string", "Snapshot description."}, "includeState": {"boolean", "Include RAM state (VMs only)."},
		}, "connectionId", "node", "type", "vmid", "name")},
		Tool{Name: "rollback_snapshot", Description: "Roll a VM/container back to a snapshot, discarding changes made since. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "type": {"string", descGType}, "vmid": {"integer", descVMID},
			"snapshotName": {"string", "The snapshot to roll back to."},
		}, "connectionId", "node", "type", "vmid", "snapshotName")},
		Tool{Name: "unlock_guest", Description: "Clear a stuck lock on a VM/container. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "type": {"string", descGType}, "vmid": {"integer", descVMID},
		}, "connectionId", "node", "type", "vmid")},
		Tool{Name: "set_guest_template", Description: "Convert a VM/container into a template. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "type": {"string", descGType}, "vmid": {"integer", descVMID},
		}, "connectionId", "node", "type", "vmid")},

		Tool{Name: "wake_on_lan", Description: "Send a wake-on-LAN packet to power on a node. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode},
		}, "connectionId", "node")},
		Tool{Name: "start_all_guests", Description: "Start every guest on a node (respects each guest's configured startup order/delay). Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode},
		}, "connectionId", "node")},
		Tool{Name: "stop_all_guests", Description: "Stop every guest on a node. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode},
		}, "connectionId", "node")},
		Tool{Name: "node_service_action", Description: "Start, restart, or reload a system service on a node (stop is not exposed). Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "service": {"string", "The service name, e.g. pveproxy."},
			"action": {"string", "One of: start, restart, reload."},
		}, "connectionId", "node", "service", "action")},
		Tool{Name: "apt_refresh", Description: "Refresh a node's APT package index. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode},
		}, "connectionId", "node")},
		Tool{Name: "apt_upgrade", Description: "Upgrade all outdated packages on a node. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode},
		}, "connectionId", "node")},

		Tool{Name: "add_guest_firewall_rule", Description: "Add a firewall rule to one VM/container. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "type": {"string", descGType}, "vmid": {"integer", descVMID},
			"direction": {"string", "\"in\" or \"out\"."}, "action": {"string", "ACCEPT, DROP, REJECT, or a security group name."},
			"source": {"string", "Source address/CIDR/alias."}, "dest": {"string", "Destination address/CIDR/alias."},
			"proto": {"string", "Protocol, e.g. tcp."}, "dport": {"string", "Destination port(s)."}, "sport": {"string", "Source port(s)."},
			"macro": {"string", "A firewall macro name, e.g. SSH."}, "comment": {"string", "Rule comment."}, "enable": {"boolean", "Enable the rule immediately."},
		}, "connectionId", "node", "type", "vmid", "direction", "action")},
		Tool{Name: "add_node_firewall_rule", Description: "Add a firewall rule to one node. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode},
			"direction": {"string", "\"in\" or \"out\"."}, "action": {"string", "ACCEPT, DROP, REJECT, or a security group name."},
			"source": {"string", "Source address/CIDR/alias."}, "dest": {"string", "Destination address/CIDR/alias."},
			"proto": {"string", "Protocol, e.g. tcp."}, "dport": {"string", "Destination port(s)."}, "sport": {"string", "Source port(s)."},
			"macro": {"string", "A firewall macro name, e.g. SSH."}, "comment": {"string", "Rule comment."}, "enable": {"boolean", "Enable the rule immediately."},
		}, "connectionId", "node", "direction", "action")},
		Tool{Name: "add_cluster_firewall_rule", Description: "Add a cluster-wide firewall rule. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID},
			"direction":    {"string", "\"in\" or \"out\"."}, "action": {"string", "ACCEPT, DROP, REJECT, or a security group name."},
			"source": {"string", "Source address/CIDR/alias."}, "dest": {"string", "Destination address/CIDR/alias."},
			"proto": {"string", "Protocol, e.g. tcp."}, "dport": {"string", "Destination port(s)."}, "sport": {"string", "Source port(s)."},
			"macro": {"string", "A firewall macro name, e.g. SSH."}, "comment": {"string", "Rule comment."}, "enable": {"boolean", "Enable the rule immediately."},
		}, "connectionId", "direction", "action")},
		Tool{Name: "add_firewall_alias", Description: "Add a cluster firewall alias (a named CIDR). Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "name": {"string", "Alias name."}, "cidr": {"string", "The address/CIDR it refers to."}, "comment": {"string", "Comment."},
		}, "connectionId", "name", "cidr")},
		Tool{Name: "add_firewall_ipset", Description: "Create a cluster firewall IP set. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "name": {"string", "IP set name."}, "comment": {"string", "Comment."},
		}, "connectionId", "name")},
		Tool{Name: "add_firewall_ipset_entry", Description: "Add a CIDR entry to an existing firewall IP set. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "setName": {"string", "The IP set's name."}, "cidr": {"string", "Address/CIDR to add."}, "comment": {"string", "Comment."},
		}, "connectionId", "setName", "cidr")},
		Tool{Name: "create_firewall_security_group", Description: "Create a reusable firewall security group. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "name": {"string", "Security group name."}, "comment": {"string", "Comment."},
		}, "connectionId", "name")},
		Tool{Name: "add_security_group_rule", Description: "Add a rule to a firewall security group. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "groupName": {"string", "The security group's name."},
			"direction": {"string", "\"in\" or \"out\"."}, "action": {"string", "ACCEPT, DROP, or REJECT."},
			"source": {"string", "Source address/CIDR/alias."}, "dest": {"string", "Destination address/CIDR/alias."},
			"proto": {"string", "Protocol, e.g. tcp."}, "dport": {"string", "Destination port(s)."}, "sport": {"string", "Source port(s)."},
			"macro": {"string", "A firewall macro name, e.g. SSH."}, "comment": {"string", "Rule comment."}, "enable": {"boolean", "Enable the rule immediately."},
		}, "connectionId", "groupName", "direction", "action")},
		Tool{Name: "update_guest_firewall_options", Description: "Turn a VM/container's own firewall on or off (rules stay inert until this is on). Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "type": {"string", descGType}, "vmid": {"integer", descVMID}, "enable": {"boolean", "Enable the guest's firewall."},
		}, "connectionId", "node", "type", "vmid", "enable")},
		Tool{Name: "update_cluster_firewall_options", Description: "Turn the cluster-wide firewall on or off. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "enable": {"boolean", "Enable the cluster firewall."},
		}, "connectionId", "enable")},

		Tool{Name: "create_backup_job", Description: "Create a scheduled backup job. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "schedule": {"string", "PVE calendar-event schedule, e.g. \"sat 02:00\"."}, "storage": {"string", "Target storage for backups."},
			"vmids": {"string", "Comma-separated VMIDs; omit for all guests."}, "mode": {"string", "\"snapshot\", \"suspend\", or \"stop\"."},
			"compress": {"string", "\"0\", \"lzo\", \"gzip\", or \"zstd\"."}, "enabled": {"boolean", "Enable the job."}, "comment": {"string", "Comment."},
			"prune": {"integer", "Keep-last count for backup retention; 0 = unset."},
		}, "connectionId", "schedule", "storage")},
		Tool{Name: "update_backup_job", Description: "Update an existing scheduled backup job. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "jobId": {"string", "The backup job's id."}, "schedule": {"string", "PVE calendar-event schedule."}, "storage": {"string", "Target storage."},
			"vmids": {"string", "Comma-separated VMIDs; omit for all guests."}, "mode": {"string", "\"snapshot\", \"suspend\", or \"stop\"."},
			"compress": {"string", "\"0\", \"lzo\", \"gzip\", or \"zstd\"."}, "enabled": {"boolean", "Enable the job."}, "comment": {"string", "Comment."},
			"prune": {"integer", "Keep-last count for backup retention; 0 = unset."},
		}, "connectionId", "jobId")},
		Tool{Name: "run_backup_now", Description: "Run a one-off backup immediately. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "storage": {"string", "Target storage for the backup."}, "mode": {"string", "\"snapshot\", \"suspend\", or \"stop\"."},
			"vmids": {"array", "VMIDs to back up (array of strings); omit for all guests."},
		}, "connectionId", "node", "storage")},
		Tool{Name: "create_replication_job", Description: "Create a storage replication job for a guest. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "jobId": {"string", "New job id, e.g. \"100-0\"."}, "guest": {"integer", "The guest's VMID."}, "target": {"string", "Target node."},
			"schedule": {"string", "PVE calendar-event schedule."}, "comment": {"string", "Comment."}, "disable": {"boolean", "Create disabled."},
		}, "connectionId", "jobId", "guest", "target")},
		Tool{Name: "update_replication_job", Description: "Update an existing storage replication job. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "jobId": {"string", "The replication job's id."}, "target": {"string", "Target node."},
			"schedule": {"string", "PVE calendar-event schedule."}, "comment": {"string", "Comment."}, "disable": {"boolean", "Disable the job."},
		}, "connectionId", "jobId")},
		Tool{Name: "run_replication_now", Description: "Run a replication job immediately. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "jobId": {"string", "The replication job's id."},
		}, "connectionId", "node", "jobId")},

		Tool{Name: "add_ha_resource", Description: "Add a guest to HA management. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "sid": {"string", "HA resource id, e.g. \"vm:100\"."}, "group": {"string", "HA group name."},
			"maxRestart": {"integer", "Max restart attempts."}, "maxRelocate": {"integer", "Max relocation attempts."},
		}, "connectionId", "sid")},
		Tool{Name: "update_ha_resource", Description: "Update an HA-managed resource's settings. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "sid": {"string", "HA resource id, e.g. \"vm:100\"."}, "group": {"string", "HA group name."},
			"maxRestart": {"integer", "Max restart attempts."}, "maxRelocate": {"integer", "Max relocation attempts."}, "comment": {"string", "Comment."},
		}, "connectionId", "sid")},
		Tool{Name: "create_ha_group", Description: "Create an HA group (a set of nodes resources can run on). Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "group": {"string", "Group name."}, "nodes": {"string", "Comma-separated node list, e.g. \"node1,node2\"."},
			"restricted": {"boolean", "Restrict resources to only these nodes."}, "nofailback": {"boolean", "Disable automatic failback."}, "comment": {"string", "Comment."},
		}, "connectionId", "group", "nodes")},
		Tool{Name: "update_ha_group", Description: "Update an HA group's raw options. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "id": {"string", "The HA group's name."}, "options": {"object", "Raw PVE option key/value pairs to set, e.g. {\"nodes\":\"node1,node2\"}."},
		}, "connectionId", "id", "options")},
		Tool{Name: "create_ha_rule", Description: "Create an HA rule (raw PVE option key/value pairs). Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "id": {"string", "New rule id."}, "options": {"object", "Raw PVE option key/value pairs."},
		}, "connectionId", "id", "options")},
		Tool{Name: "update_ha_rule", Description: "Update an HA rule's raw options. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "id": {"string", "The rule's id."}, "options": {"object", "Raw PVE option key/value pairs to set."},
		}, "connectionId", "id", "options")},

		Tool{Name: "create_storage", Description: "Register a new storage pool. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "storage": {"string", "Storage id/name."}, "type": {"string", "PVE storage type, e.g. \"dir\", \"nfs\", \"lvm\", \"zfspool\"."},
			"content": {"string", "Comma-separated content types, e.g. \"images,iso,backup\"."}, "nodes": {"string", "Comma-separated node restriction; omit for all nodes."},
			"shared": {"boolean", "Mark as shared storage."}, "disable": {"boolean", "Create disabled."}, "extra": {"object", "Additional raw PVE storage options."},
		}, "connectionId", "storage", "type")},
		Tool{Name: "update_storage", Description: "Update an existing storage pool's settings. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "storage": {"string", "Storage id/name."}, "content": {"string", "Comma-separated content types."},
			"nodes": {"string", "Comma-separated node restriction."}, "shared": {"boolean", "Mark as shared storage."}, "disable": {"boolean", "Disable the storage."},
			"extra": {"object", "Additional raw PVE storage options."},
		}, "connectionId", "storage")},
		Tool{Name: "create_sdn_zone", Description: "Create an SDN zone. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "name": {"string", "Zone id."}, "options": {"object", "Raw PVE zone options, e.g. {\"type\":\"simple\"}."},
		}, "connectionId", "name")},
		Tool{Name: "create_sdn_vnet", Description: "Create an SDN vnet within a zone. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "vnet": {"string", "Vnet id."}, "zone": {"string", "The zone to create it in."},
			"alias": {"string", "Display alias."}, "tag": {"integer", "VLAN/VXLAN tag."}, "vlanAware": {"boolean", "Allow VLAN-tagged traffic through."},
		}, "connectionId", "vnet", "zone")},
		Tool{Name: "create_sdn_subnet", Description: "Create a subnet on an SDN vnet. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "vnet": {"string", "The vnet to attach it to."}, "cidr": {"string", "Subnet CIDR."},
			"gateway": {"string", "Gateway address."}, "snat": {"boolean", "Enable SNAT for this subnet."},
		}, "connectionId", "vnet", "cidr")},
		Tool{Name: "create_sdn_controller", Description: "Create an SDN controller. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "name": {"string", "Controller id."}, "options": {"object", "Raw PVE controller options, e.g. {\"type\":\"evpn\"}."},
		}, "connectionId", "name")},
		Tool{Name: "create_sdn_ipam", Description: "Create an SDN IPAM. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "name": {"string", "IPAM id."}, "options": {"object", "Raw PVE IPAM options, e.g. {\"type\":\"pve\"}."},
		}, "connectionId", "name")},
		Tool{Name: "apply_sdn_config", Description: "Apply pending SDN configuration changes across the cluster. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID},
		}, "connectionId")},
		Tool{Name: "create_zfs_pool", Description: "Create a ZFS storage pool on a node from raw disks. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "name": {"string", "Pool name."}, "devices": {"array", "Array of device paths, e.g. [\"/dev/sdb\"]."},
			"raidLevel": {"string", "\"single\", \"mirror\", \"raid10\", \"raidz\", \"raidz2\", or \"raidz3\"."}, "ashift": {"integer", "ZFS ashift value."},
			"addStorage": {"boolean", "Also register it as a PVE storage pool."},
		}, "connectionId", "node", "name", "devices", "raidLevel")},
		Tool{Name: "create_lvm_storage", Description: "Create an LVM storage pool on a node from a raw disk. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "devpath": {"string", "The raw device path, e.g. /dev/sdb."}, "name": {"string", "Volume group / storage name."},
			"addStorage": {"boolean", "Also register it as a PVE storage pool."},
		}, "connectionId", "node", "devpath", "name")},
		Tool{Name: "create_lvm_thin_storage", Description: "Create an LVM-thin storage pool on a node from a raw disk. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "devpath": {"string", "The raw device path, e.g. /dev/sdb."}, "name": {"string", "Thin pool / storage name."},
			"addStorage": {"boolean", "Also register it as a PVE storage pool."},
		}, "connectionId", "node", "devpath", "name")},
		Tool{Name: "create_directory_storage", Description: "Format and mount a raw disk as directory storage on a node. Requires an admin API key.", InputSchema: buildSchema(map[string]prop{
			"connectionId": {"string", descConnID}, "node": {"string", descNode}, "devpath": {"string", "The raw device path, e.g. /dev/sdb."}, "name": {"string", "Storage name."},
			"addStorage": {"boolean", "Also register it as a PVE storage pool."},
		}, "connectionId", "node", "devpath", "name")},
	)

	for name, fn := range map[string]toolFunc{
		"create_vm": toolCreateVM, "create_lxc": toolCreateLXC, "clone_guest": toolCloneGuest,
		"list_snapshots": toolListSnapshots, "create_snapshot": toolCreateSnapshot, "rollback_snapshot": toolRollbackSnapshot,
		"unlock_guest": toolUnlockGuest, "set_guest_template": toolSetGuestTemplate,

		"wake_on_lan": toolWakeOnLan, "start_all_guests": toolStartAllGuests, "stop_all_guests": toolStopAllGuests,
		"node_service_action": toolNodeServiceAction, "apt_refresh": toolAptRefresh, "apt_upgrade": toolAptUpgrade,

		"add_guest_firewall_rule": toolAddGuestFirewallRule, "add_node_firewall_rule": toolAddNodeFirewallRule,
		"add_cluster_firewall_rule": toolAddClusterFirewallRule, "add_firewall_alias": toolAddFirewallAlias,
		"add_firewall_ipset": toolAddFirewallIPSet, "add_firewall_ipset_entry": toolAddFirewallIPSetEntry,
		"create_firewall_security_group": toolCreateFirewallSecurityGroup, "add_security_group_rule": toolAddSecurityGroupRule,
		"update_guest_firewall_options": toolUpdateGuestFirewallOptions, "update_cluster_firewall_options": toolUpdateClusterFirewallOptions,

		"create_backup_job": toolCreateBackupJob, "update_backup_job": toolUpdateBackupJob, "run_backup_now": toolRunBackupNow,
		"create_replication_job": toolCreateReplicationJob, "update_replication_job": toolUpdateReplicationJob, "run_replication_now": toolRunReplicationNow,

		"add_ha_resource": toolAddHAResource, "update_ha_resource": toolUpdateHAResource,
		"create_ha_group": toolCreateHAGroup, "update_ha_group": toolUpdateHAGroup,
		"create_ha_rule": toolCreateHARule, "update_ha_rule": toolUpdateHARule,

		"create_storage": toolCreateStorage, "update_storage": toolUpdateStorage,
		"create_sdn_zone": toolCreateSDNZone, "create_sdn_vnet": toolCreateSDNVnet, "create_sdn_subnet": toolCreateSDNSubnet,
		"create_sdn_controller": toolCreateSDNController, "create_sdn_ipam": toolCreateSDNIPAM, "apply_sdn_config": toolApplySDNConfig,
		"create_zfs_pool": toolCreateZFSPool, "create_lvm_storage": toolCreateLVMStorage,
		"create_lvm_thin_storage": toolCreateLVMThinStorage, "create_directory_storage": toolCreateDirectoryStorage,
	} {
		toolHandlers[name] = fn
	}
}
