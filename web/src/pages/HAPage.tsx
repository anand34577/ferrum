import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query"
import { Plus, ShieldCheck, Trash2 } from "lucide-react"
import { useState } from "react"
import { toast } from "sonner"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { CollapsibleCard } from "@/components/ui/collapsible-card"
import { Checkbox } from "@/components/ui/checkbox"
import { Combobox } from "@/components/ui/combobox"
import { useConfirm } from "@/components/ui/confirm-dialog"
import { EmptyState } from "@/components/ui/empty-state"
import { ErrorState } from "@/components/ui/error-state"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { ListSearch } from "@/components/ui/list-search"
import { PageHeader } from "@/components/ui/page-header"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Hint } from "@/components/ui/tooltip"
import { api, ApiError, type ClusterResource, type ConnectionInventory, type HAGroup, type HARule, type HAResource, type HAStatus } from "@/lib/api"
import { ConnectionScope, isAllowed, useAuth } from "@/lib/auth"
import { veOnly } from "@/lib/fleet"

function haStateVariant(state?: string): "ok" | "warn" | "error" | "default" {
  if (state === "started") return "ok"
  if (state === "error" || state === "fence") return "error"
  if (!state) return "default"
  return "warn"
}

/** Live HA manager status badge — /cluster/ha/status/current statuses look
 * like "started (pve1)", so compare on the first word. */
function haStatusVariant(status?: string): "ok" | "warn" | "error" | "default" {
  const base = status?.split(" ")[0] ?? ""
  if (base === "started") return "ok"
  if (base === "error" || base === "fence") return "error"
  if (base === "stopped") return "warn"
  return "default"
}

export function HAPage() {
  const queryClient = useQueryClient()
  const confirm = useConfirm()
  const { data: inventory, isLoading, isError, refetch, isRefetching } = useQuery({
    queryKey: ["inventory"],
    queryFn: () => api.get<ConnectionInventory[]>("/inventory/"),
    select: veOnly,
    refetchInterval: 30_000,
  })
  const connections = inventory ?? []
  const { user } = useAuth()
  const manageable = connections.filter((c) => isAllowed(user, "manager", c.connectionId))

  const resourceQueries = useQueries({
    queries: connections.map((c) => ({
      queryKey: ["ha-resources", c.connectionId],
      queryFn: () => api.get<HAResource[]>(`/connections/${c.connectionId}/cluster/ha/resources`),
      retry: false,
    })),
  })
  const groupQueries = useQueries({
    queries: connections.map((c) => ({
      queryKey: ["ha-groups", c.connectionId],
      queryFn: () => api.get<HAGroup[]>(`/connections/${c.connectionId}/cluster/ha/groups`),
      retry: false,
    })),
  })
  // Live manager state per resource/node — still served on Proxmox 9 where
  // the legacy groups API is gone.
  const statusQueries = useQueries({
    queries: connections.map((c) => ({
      queryKey: ["ha-status", c.connectionId],
      queryFn: () => api.get<HAStatus[]>(`/connections/${c.connectionId}/cluster/ha/status`),
      retry: false,
    })),
  })
  // HA rules (Proxmox 9). Older servers just answer an empty list (see
  // pve.HARules), so this never needs the "unavailable" fallback text the
  // legacy groups query does.
  const ruleQueries = useQueries({
    queries: connections.map((c) => ({
      queryKey: ["ha-rules", c.connectionId],
      queryFn: () => api.get<HARule[]>(`/connections/${c.connectionId}/cluster/ha/rules`),
      retry: false,
    })),
  })

  const [form, setForm] = useState({ connId: "", guestId: "", group: "" })
  const selectedGuest = form.connId
    ? (connections.find((c) => c.connectionId === form.connId)?.resources ?? []).find(
        (r) => (r.type === "qemu" || r.type === "lxc") && String(r.id) === form.guestId,
      )
    : undefined
  // PVE expects a service id like vm:100 or ct:101 — build it from the
  // picked guest instead of asking for the format in a free-text box.
  const sid = selectedGuest ? `${selectedGuest.type === "lxc" ? "ct" : "vm"}:${selectedGuest.vmid}` : ""
  const groupOptions = form.connId ? groupQueries[connections.findIndex((c) => c.connectionId === form.connId)]?.data ?? [] : []

  const addResource = useMutation({
    mutationFn: () => api.post(`/connections/${form.connId}/cluster/ha/resources`, { sid, group: form.group || undefined }),
    onSuccess: () => {
      toast.success("HA resource added")
      queryClient.invalidateQueries({ queryKey: ["ha-resources"] })
      setForm({ ...form, guestId: "", group: "" })
    },
    onError: (err) => toast.error(err instanceof ApiError ? err.message : "Failed to add HA resource"),
  })

  const removeResource = useMutation({
    mutationFn: ({ connId, sid }: { connId: string; sid: string }) =>
      api.delete(`/connections/${connId}/cluster/ha/resources/${encodeURIComponent(sid)}`),
    onSuccess: () => {
      toast.success("HA resource removed")
      queryClient.invalidateQueries({ queryKey: ["ha-resources"] })
    },
    onError: (err) => toast.error(err instanceof ApiError ? err.message : "Failed to remove HA resource"),
  })

  async function removeHA(connId: string, resSid: string) {
    const ok = await confirm({
      title: `Remove ${resSid} from HA?`,
      description: "The guest leaves HA management — it stays running where it is, but won't be restarted automatically after a node failure.",
      confirmLabel: "Remove from HA",
    })
    if (ok) removeResource.mutate({ connId, sid: resSid })
  }

  const [groupForm, setGroupForm] = useState({ connId: "", group: "", nodes: "", restricted: false, nofailback: false })
  const addGroup = useMutation({
    mutationFn: () =>
      api.post(`/connections/${groupForm.connId}/cluster/ha/groups`, {
        group: groupForm.group,
        nodes: groupForm.nodes,
        restricted: groupForm.restricted,
        nofailback: groupForm.nofailback,
      }),
    onSuccess: () => {
      toast.success("HA group created")
      queryClient.invalidateQueries({ queryKey: ["ha-groups"] })
      setGroupForm({ ...groupForm, group: "", nodes: "", restricted: false, nofailback: false })
    },
    onError: (err) => toast.error(err instanceof ApiError ? err.message : "Failed to create HA group"),
  })
  const deleteGroup = useMutation({
    mutationFn: ({ connId, group }: { connId: string; group: string }) =>
      api.delete(`/connections/${connId}/cluster/ha/groups/${encodeURIComponent(group)}`),
    onSuccess: () => {
      toast.success("HA group deleted")
      queryClient.invalidateQueries({ queryKey: ["ha-groups"] })
    },
    onError: (err) => toast.error(err instanceof ApiError ? err.message : "Failed to delete HA group"),
  })
  async function removeGroup(connId: string, group: string) {
    const ok = await confirm({
      title: `Delete group ${group}?`,
      description: "Resources assigned to this group lose their node preference until reassigned.",
      confirmLabel: "Delete group",
    })
    if (ok) deleteGroup.mutate({ connId, group })
  }

  const [ruleForm, setRuleForm] = useState({ connId: "", rule: "", resources: "", nodes: "", strict: false })
  const addRule = useMutation({
    mutationFn: () =>
      api.post(`/connections/${ruleForm.connId}/cluster/ha/rules`, {
        rule: ruleForm.rule,
        options: {
          type: "node-affinity",
          resources: ruleForm.resources,
          nodes: ruleForm.nodes,
          strict: ruleForm.strict ? "1" : "0",
        },
      }),
    onSuccess: () => {
      toast.success("HA rule created")
      queryClient.invalidateQueries({ queryKey: ["ha-rules"] })
      setRuleForm({ ...ruleForm, rule: "", resources: "", nodes: "", strict: false })
    },
    onError: (err) => toast.error(err instanceof ApiError ? err.message : "Failed to create HA rule"),
  })
  const deleteRule = useMutation({
    mutationFn: ({ connId, rule }: { connId: string; rule: string }) =>
      api.delete(`/connections/${connId}/cluster/ha/rules/${encodeURIComponent(rule)}`),
    onSuccess: () => {
      toast.success("HA rule deleted")
      queryClient.invalidateQueries({ queryKey: ["ha-rules"] })
    },
    onError: (err) => toast.error(err instanceof ApiError ? err.message : "Failed to delete HA rule"),
  })
  async function removeRule(connId: string, rule: string) {
    const ok = await confirm({
      title: `Delete rule ${rule}?`,
      description: "The affinity constraint is removed — HA is free to place these resources on any eligible node again.",
      confirmLabel: "Delete rule",
    })
    if (ok) deleteRule.mutate({ connId, rule })
  }

  const guestOptionsForConn = (c: ConnectionInventory): ClusterResource[] =>
    (c.resources ?? []).filter((r) => r.type === "qemu" || r.type === "lxc")

  // Resources is the one list here that scales with guest count rather than
  // with how much an admin has manually configured (a big cluster can have
  // hundreds of HA-managed guests) — Groups/Rules stay small and hand-typed,
  // so only Resources gets a search box, one per connection.
  const [resourceFilter, setResourceFilter] = useState<Record<string, string>>({})

  return (
    <div className="space-y-4">
      <PageHeader
        title="High Availability"
        description="Proxmox's built-in HA resources and groups."
        icon={ShieldCheck}
        onRefresh={() => {
          void queryClient.invalidateQueries({ queryKey: ["inventory"] })
          void queryClient.invalidateQueries({ queryKey: ["ha-resources"] })
          void queryClient.invalidateQueries({ queryKey: ["ha-groups"] })
          void queryClient.invalidateQueries({ queryKey: ["ha-rules"] })
          void queryClient.invalidateQueries({ queryKey: ["ha-status"] })
        }}
        refreshing={isRefetching}
      />

      {isError ? (
        <ErrorState title="Couldn't load connections" onRetry={refetch} />
      ) : isLoading ? (
        <div className="space-y-3" aria-busy>
          <Skeleton className="h-32" />
          <Skeleton className="h-48" />
        </div>
      ) : connections.length === 0 ? (
        <EmptyState
          icon={ShieldCheck}
          title="No connections configured yet"
          description="HA is managed per Proxmox cluster — add a connection first."
        />
      ) : (
        <>
          <CollapsibleCard needs="manager" title="Add HA resource">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <div className="space-y-1.5">
                  <Label>Connection</Label>
                  <Select value={form.connId} onValueChange={(v) => setForm({ connId: v, guestId: "", group: "" })}>
                    <SelectTrigger>
                      <SelectValue placeholder="Select..." />
                    </SelectTrigger>
                    <SelectContent>
                      {manageable.map((c) => (
                        <SelectItem key={c.connectionId} value={c.connectionId}>{c.name}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                <div className="space-y-1.5">
                  <Label>Guest</Label>
                  {/* Combobox, not Select — a cluster can hand this hundreds
                      of guests and Select has no way to search one. */}
                  <Combobox
                    value={form.guestId}
                    onChange={(v) => setForm({ ...form, guestId: v })}
                    placeholder={form.connId ? "Pick a guest…" : "Pick a connection first"}
                    searchPlaceholder="Search guests..."
                    disabled={!form.connId}
                    options={(connections.find((c) => c.connectionId === form.connId)
                      ? guestOptionsForConn(connections.find((c) => c.connectionId === form.connId)!)
                      : []
                    ).map((g) => ({ value: String(g.id), label: `${g.name} #${g.vmid}` }))}
                  />
                  {sid && <p className="text-xs text-[var(--text-faint)]">Service ID: <span className="font-mono">{sid}</span></p>}
                </div>
                <div className="space-y-1.5">
                  <Label>Group (optional)</Label>
                  <Select value={form.group} onValueChange={(v) => setForm({ ...form, group: v })}>
                    <SelectTrigger>
                      <SelectValue placeholder={groupOptions.length ? "Any group…" : "No groups defined"} />
                    </SelectTrigger>
                    <SelectContent>
                      {groupOptions.map((g) => (
                        <SelectItem key={g.group} value={g.group}>{g.group}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  {form.connId &&
                    !groupOptions.length &&
                    (() => {
                      const gq = groupQueries[connections.findIndex((c) => c.connectionId === form.connId)]
                      return gq && !gq.isPending && !gq.data ? (
                        <p className="text-xs text-[var(--text-faint)]">Group list unavailable (Proxmox 9 uses HA rules) — leaving it empty lets HA place the guest on any node.</p>
                      ) : null
                    })()}
                </div>
              </div>
              <Button className="mt-3" size="sm" loading={addResource.isPending} disabled={!form.connId || !sid} onClick={() => addResource.mutate()}>
                {!addResource.isPending && <Plus className="h-3.5 w-3.5" />} Add resource
              </Button>
          </CollapsibleCard>

          <CollapsibleCard needs="manager" title="Create HA group">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-4">
                <div className="space-y-1.5">
                  <Label>Connection</Label>
                  <Select value={groupForm.connId} onValueChange={(v) => setGroupForm({ ...groupForm, connId: v })}>
                    <SelectTrigger>
                      <SelectValue placeholder="Select..." />
                    </SelectTrigger>
                    <SelectContent>
                      {manageable.map((c) => (
                        <SelectItem key={c.connectionId} value={c.connectionId}>{c.name}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                <div className="space-y-1.5">
                  <Label>Group name</Label>
                  <Input value={groupForm.group} onChange={(e) => setGroupForm({ ...groupForm, group: e.target.value })} placeholder="webservers" />
                </div>
                <div className="space-y-1.5 sm:col-span-2">
                  <Label>Nodes</Label>
                  <Input value={groupForm.nodes} onChange={(e) => setGroupForm({ ...groupForm, nodes: e.target.value })} placeholder="pve1,pve2:2" />
                </div>
              </div>
              <div className="mt-3 flex flex-wrap items-center gap-4">
                <label className="flex items-center gap-2 text-sm">
                  <Checkbox checked={groupForm.restricted} onCheckedChange={(v) => setGroupForm({ ...groupForm, restricted: v === true })} />
                  Restricted
                </label>
                <label className="flex items-center gap-2 text-sm">
                  <Checkbox checked={groupForm.nofailback} onCheckedChange={(v) => setGroupForm({ ...groupForm, nofailback: v === true })} />
                  No failback
                </label>
              </div>
              <Button
                className="mt-3"
                size="sm"
                loading={addGroup.isPending}
                disabled={!groupForm.connId || !groupForm.group || !groupForm.nodes}
                onClick={() => addGroup.mutate()}
              >
                {!addGroup.isPending && <Plus className="h-3.5 w-3.5" />} Create group
              </Button>
          </CollapsibleCard>

          <CollapsibleCard needs="manager" title="Add node-affinity rule">
              <p className="mb-3 text-xs text-[var(--text-muted)]">
                Proxmox 9's HA rules — pins one or more resources to a set of nodes. Only meaningful on Proxmox 9; older clusters use groups instead.
              </p>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-4">
                <div className="space-y-1.5">
                  <Label>Connection</Label>
                  <Select value={ruleForm.connId} onValueChange={(v) => setRuleForm({ ...ruleForm, connId: v })}>
                    <SelectTrigger>
                      <SelectValue placeholder="Select..." />
                    </SelectTrigger>
                    <SelectContent>
                      {manageable.map((c) => (
                        <SelectItem key={c.connectionId} value={c.connectionId}>{c.name}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                <div className="space-y-1.5">
                  <Label>Rule ID</Label>
                  <Input value={ruleForm.rule} onChange={(e) => setRuleForm({ ...ruleForm, rule: e.target.value })} placeholder="pin-web" />
                </div>
                <div className="space-y-1.5">
                  <Label>Resource SID(s)</Label>
                  <Input value={ruleForm.resources} onChange={(e) => setRuleForm({ ...ruleForm, resources: e.target.value })} placeholder="vm:100,ct:101" />
                </div>
                <div className="space-y-1.5">
                  <Label>Node(s)</Label>
                  <Input value={ruleForm.nodes} onChange={(e) => setRuleForm({ ...ruleForm, nodes: e.target.value })} placeholder="pve1,pve2" />
                </div>
              </div>
              <label className="mt-3 flex items-center gap-2 text-sm">
                <Checkbox checked={ruleForm.strict} onCheckedChange={(v) => setRuleForm({ ...ruleForm, strict: v === true })} />
                Strict (never place on any other node)
              </label>
              <Button
                className="mt-3"
                size="sm"
                loading={addRule.isPending}
                disabled={!ruleForm.connId || !ruleForm.rule || !ruleForm.resources || !ruleForm.nodes}
                onClick={() => addRule.mutate()}
              >
                {!addRule.isPending && <Plus className="h-3.5 w-3.5" />} Add rule
              </Button>
          </CollapsibleCard>

          {connections.map((c, i) => (
            <ConnectionScope key={c.connectionId} id={c.connectionId}>
            <Card>
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <ShieldCheck className="h-4 w-4" /> {c.name}
                </CardTitle>
              </CardHeader>
              <CardContent className="space-y-4">
                <div>
                  <p className="mb-2 text-xs font-medium text-[var(--text-muted)]">Live status</p>
                  {statusQueries[i].data && (statusQueries[i].data?.length ?? 0) > 0 ? (
                    <div className="flex flex-wrap gap-2">
                      {statusQueries[i].data!.map((s) => (
                        <div key={`${s.id}-${s.node ?? ""}`} className="flex items-center gap-2 rounded-md bg-[var(--bg-muted)] px-3 py-1.5 text-sm">
                          <span className="font-mono text-xs">{s.id}</span>
                          {s.node && <span className="text-xs text-[var(--text-muted)]">{s.node}</span>}
                          <Badge variant={haStatusVariant(s.status)}>{s.status ?? "unknown"}</Badge>
                        </div>
                      ))}
                    </div>
                  ) : statusQueries[i].isPending ? (
                    <p className="text-xs text-[var(--text-muted)]">Checking HA manager state…</p>
                  ) : (
                    <p className="text-xs text-[var(--text-muted)]">HA manager status isn't available for this connection (standalone servers have no HA stack).</p>
                  )}
                </div>
                <div>
                  <p className="mb-2 text-xs font-medium text-[var(--text-muted)]">Resources</p>
                  {(resourceQueries[i].data?.length ?? 0) > 8 && (
                    <ListSearch
                      value={resourceFilter[c.connectionId] ?? ""}
                      onChange={(v) => setResourceFilter((f) => ({ ...f, [c.connectionId]: v }))}
                      placeholder="Search HA resources..."
                      className="mb-2"
                    />
                  )}
                  <div className={(resourceQueries[i].data?.length ?? 0) > 10 ? "max-h-72 space-y-1.5 overflow-y-auto pr-1" : "space-y-1.5"}>
                    {resourceQueries[i].isError && <ErrorState className="py-6" title={`Couldn't load HA resources for ${c.name}`} onRetry={resourceQueries[i].refetch} />}
                    {resourceQueries[i].data?.length === 0 && <p className="text-sm text-[var(--text-muted)]">No HA-managed guests.</p>}
                    {(resourceQueries[i].data ?? [])
                      .filter((res) => {
                        const q = (resourceFilter[c.connectionId] ?? "").toLowerCase()
                        return !q || res.sid.toLowerCase().includes(q) || res.group?.toLowerCase().includes(q)
                      })
                      .map((res) => (
                      <div key={res.sid} className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-[var(--border)] px-3 py-2 text-sm">
                        <span className="truncate font-mono text-xs">{res.sid}</span>
                        <div className="flex flex-wrap items-center gap-2">
                          {res.state && <Badge variant={haStateVariant(res.state)}>{res.state}</Badge>}
                          {res.group && <span className="text-xs text-[var(--text-muted)]">group: {res.group}</span>}
                          {(res.max_restart ?? 0) > 0 && (
                            <span className="text-xs text-[var(--text-muted)] tabular">restart×{res.max_restart}</span>
                          )}
                          {(res.max_relocate ?? 0) > 0 && (
                            <span className="text-xs text-[var(--text-muted)] tabular">relocate×{res.max_relocate}</span>
                          )}
                          <Hint label="Remove from HA">
                            <Button needs="manager"
                              size="icon"
                              variant="ghost-danger"
                              aria-label={`Remove ${res.sid} from HA`}
                              onClick={() => removeHA(c.connectionId, res.sid)}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </Button>
                          </Hint>
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
                <div>
                  <p className="mb-2 text-xs font-medium text-[var(--text-muted)]">Groups</p>
                  <div className="space-y-1.5">
                    {groupQueries[i].data?.length === 0 && <p className="text-sm text-[var(--text-muted)]">No HA groups configured.</p>}
                    {groupQueries[i].data?.map((g) => (
                      <div key={g.group} className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-[var(--border)] px-3 py-2 text-sm">
                        <div className="min-w-0">
                          <span className="font-medium">{g.group}</span>
                          {g.comment && <span className="ml-2 text-xs text-[var(--text-muted)]">{g.comment}</span>}
                        </div>
                        <div className="flex flex-wrap items-center gap-2">
                          {g.restricted === 1 && <Badge variant="warn">Restricted</Badge>}
                          {g.nofailback === 1 && <Badge variant="default">No failback</Badge>}
                          <span className="break-all font-mono text-xs text-[var(--text-muted)]">{g.nodes}</span>
                          <Hint label="Delete group">
                            <Button needs="manager"
                              size="icon"
                              variant="ghost-danger"
                              aria-label={`Delete group ${g.group}`}
                              onClick={() => removeGroup(c.connectionId, g.group)}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </Button>
                          </Hint>
                        </div>
                      </div>
                    ))}
                    {!groupQueries[i].data && !groupQueries[i].isPending && (
                      // The old groups API 500s on Proxmox 9 ("ha groups have
                      // been migrated to rules") — say so instead of rendering
                      // a silently empty section.
                      <p className="text-xs text-[var(--text-muted)]">
                        Group list unavailable for this connection — Proxmox 9 retired HA groups in favor of HA rules, so legacy group definitions may no longer be exposed.
                      </p>
                    )}
                  </div>
                </div>
                <div>
                  <p className="mb-2 text-xs font-medium text-[var(--text-muted)]">HA rules (Proxmox 9)</p>
                  <div className="space-y-1.5">
                    {ruleQueries[i].isError && <ErrorState className="py-6" title={`Couldn't load HA rules for ${c.name}`} onRetry={ruleQueries[i].refetch} />}
                    {ruleQueries[i].data?.length === 0 && (
                      <p className="text-sm text-[var(--text-muted)]">No HA rules configured.</p>
                    )}
                    {ruleQueries[i].data?.map((rule) => (
                      <div key={rule.rule as string} className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-[var(--border)] px-3 py-2 text-sm">
                        <div className="min-w-0">
                          <span className="font-medium">{rule.rule as string}</span>
                          <Badge className="ml-2" variant="default">{rule.type as string}</Badge>
                          {rule.comment != null && <span className="ml-2 text-xs text-[var(--text-muted)]">{String(rule.comment)}</span>}
                        </div>
                        <div className="flex flex-wrap items-center gap-2">
                          {rule.disable ? <Badge variant="warn">Disabled</Badge> : null}
                          {rule.resources != null && <span className="break-all font-mono text-xs text-[var(--text-muted)]">{String(rule.resources)}</span>}
                          {rule.nodes != null && <span className="break-all font-mono text-xs text-[var(--text-muted)]">→ {String(rule.nodes)}</span>}
                          <Hint label="Delete rule">
                            <Button needs="manager"
                              size="icon"
                              variant="ghost-danger"
                              aria-label={`Delete rule ${rule.rule as string}`}
                              onClick={() => removeRule(c.connectionId, rule.rule as string)}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </Button>
                          </Hint>
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              </CardContent>
            </Card>
            </ConnectionScope>
          ))}
        </>
      )}
    </div>
  )
}
