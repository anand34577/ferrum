import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import type { ColumnDef } from "@tanstack/react-table"
import { AlertTriangle, BellOff, ChartPie, ChevronDown, Pencil, Plus, ShieldAlert, Trash2, WifiOff } from "lucide-react"
import { useMemo, useState } from "react"
import { Link } from "react-router-dom"
import { toast } from "sonner"
import { DonutChart } from "@/components/charts/DonutChart"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { StatusDot } from "@/components/ui/status-dot"
import { DataTable } from "@/components/ui/data-table"
import { useConfirm } from "@/components/ui/confirm-dialog"
import { ErrorState } from "@/components/ui/error-state"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { PageHeader } from "@/components/ui/page-header"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Timestamp } from "@/components/ui/timestamp"
import { Hint } from "@/components/ui/tooltip"
import { api, ApiError, type AlertInstance, type AlertRule, type ConnectionHealth, type ConnectionInventory } from "@/lib/api"
import { ALERT_METRIC_LABELS, alertUrl, formatAlertValue, formatTimeLeft } from "@/lib/utils"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"

/** How long ago `since` was, as a short "3h 12m" style duration — connection
 * downtime is the one alert-adjacent number worth reading at a glance. */
function ageFrom(iso: string): string {
  const ms = Date.now() - new Date(iso).getTime()
  if (ms < 0) return "0m"
  const mins = Math.floor(ms / 60_000)
  if (mins < 60) return `${mins}m`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}h ${mins % 60}m`
  const days = Math.floor(hours / 24)
  return `${days}d ${hours % 24}h`
}


// Metrics the rule API accepts (validMetrics server-side). All but
// guest_stopped are 0-100 percentages; that one has no threshold to set. The
// built-in checks (certificates, unreachable hosts, offline nodes, failed
// backups, orphaned volumes) always run and aren't rules.
const RULE_METRICS = ["node_cpu", "node_mem", "node_disk", "guest_cpu", "guest_mem", "guest_stopped", "storage_usage"] as const

const DURATION_CHOICES = [
  { minutes: 0, label: "Immediately" },
  { minutes: 5, label: "After 5 minutes" },
  { minutes: 15, label: "After 15 minutes" },
  { minutes: 30, label: "After 30 minutes" },
  { minutes: 60, label: "After 1 hour" },
]

function ruleDurationLabel(minutes: number): string {
  return DURATION_CHOICES.find((d) => d.minutes === minutes)?.label ?? `After ${minutes} minutes`
}

// Mirrors maxSilenceMinutes (30 days) in internal/api/alerts.go.
const SILENCE_CHOICES = [
  { minutes: 60, label: "1 hour" },
  { minutes: 4 * 60, label: "4 hours" },
  { minutes: 24 * 60, label: "24 hours" },
  { minutes: 7 * 24 * 60, label: "7 days" },
]

interface RuleFormState {
  id?: string
  name: string
  metric: string
  connectionId: string
  threshold: string
  durationMinutes: number
  severity: string
}

const EMPTY_RULE_FORM: RuleFormState = { name: "", metric: "node_cpu", connectionId: "", threshold: "90", durationMinutes: 5, severity: "warning" }

/** Stands in for "all healthy" while some hosts can't be checked at all. */
function downConnectionsText(health: ConnectionHealth[] | undefined): string | undefined {
  const down = (health ?? []).filter((h) => h.status === "down").length
  if (down === 0) return undefined
  return `No active alerts from the hosts PVECenter can reach. ${down} connection${down === 1 ? " is" : "s are"} unreachable and can't be checked.`
}

export function AlertsPage() {
  const queryClient = useQueryClient()
  const confirm = useConfirm()
  const [showForm, setShowForm] = useState(false)
  const [form, setForm] = useState<RuleFormState>(EMPTY_RULE_FORM)

  const summaryQuery = useQuery({
    queryKey: ["alerts-summary"],
    queryFn: () => api.get<{ warning: number; critical: number }>("/alerts/summary"),
    refetchInterval: 30_000,
  })
  const activeAlertsQuery = useQuery({
    queryKey: ["alerts", "active"],
    queryFn: () => api.get<AlertInstance[]>("/alerts/?status=active"),
    refetchInterval: 30_000,
  })
  // Silenced alerts get their own query so they can be surfaced (and
  // un-silenced) instead of vanishing into nowhere after the Silence click.
  const silencedAlertsQuery = useQuery({
    queryKey: ["alerts", "silenced"],
    queryFn: () => api.get<AlertInstance[]>("/alerts/?status=silenced"),
    refetchInterval: 30_000,
  })
  const rulesQuery = useQuery({ queryKey: ["alert-rules"], queryFn: () => api.get<AlertRule[]>("/alert-rules/") })
  const healthQuery = useQuery({
    queryKey: ["connection-health"],
    queryFn: () => api.get<ConnectionHealth[]>("/connection-health"),
    refetchInterval: 30_000,
  })
  // "Healthy" is only true if PVECenter could actually look.
  const cannotSee = downConnectionsText(healthQuery.data)
  const downConnections = (healthQuery.data ?? []).filter((h) => h.status === "down")
  const { data: inventory } = useQuery({ queryKey: ["inventory"], queryFn: () => api.get<ConnectionInventory[]>("/inventory/") })

  // Pending state is tracked per alert id — the previous shared
  // `mutation.isPending` spun the Silence button on every visible row at
  // once whenever any one of them was clicked.
  const [silencingId, setSilencingId] = useState<string | null>(null)
  const silenceMutation = useMutation({
    mutationFn: ({ id, minutes }: { id: string; minutes: number }) => {
      setSilencingId(id)
      return api.post(`/alerts/${id}/silence`, { durationMinutes: minutes })
    },
    onSettled: () => setSilencingId(null),
    onSuccess: (_data, { minutes }) => {
      const choice = SILENCE_CHOICES.find((c) => c.minutes === minutes)
      toast.success(minutes > 0 ? `Alert silenced for ${choice?.label ?? `${minutes} minutes`}` : "Alert silenced until it resolves")
      queryClient.invalidateQueries({ queryKey: ["alerts"] })
      queryClient.invalidateQueries({ queryKey: ["alerts-summary"] })
    },
    onError: (err) => toast.error(err instanceof ApiError ? err.message : "Failed to silence alert"),
  })
  const [unsilencingId, setUnsilencingId] = useState<string | null>(null)
  const unsilenceMutation = useMutation({
    mutationFn: (id: string) => {
      setUnsilencingId(id)
      return api.post(`/alerts/${id}/unsilence`)
    },
    onSettled: () => setUnsilencingId(null),
    onSuccess: () => {
      toast.success("Alert re-enabled — it will fire again while its threshold is breached")
      queryClient.invalidateQueries({ queryKey: ["alerts"] })
      queryClient.invalidateQueries({ queryKey: ["alerts-summary"] })
    },
    onError: (err) => toast.error(err instanceof ApiError ? err.message : "Failed to un-silence alert"),
  })

  const createRuleMutation = useMutation({
    mutationFn: () =>
      api.post("/alert-rules/", {
        name: form.name,
        metric: form.metric,
        connectionId: form.connectionId || undefined,
        threshold: form.metric === "guest_stopped" ? 1 : Number(form.threshold),
        durationMinutes: form.durationMinutes,
        severity: form.severity,
      }),
    onSuccess: () => {
      toast.success("Alert rule created")
      queryClient.invalidateQueries({ queryKey: ["alert-rules"] })
      setForm(EMPTY_RULE_FORM)
      setShowForm(false)
    },
    onError: (err) => toast.error(err instanceof ApiError ? err.message : "Failed to create rule"),
  })

  const updateRuleMutation = useMutation({
    mutationFn: () =>
      api.put(`/alert-rules/${form.id}`, {
        name: form.name,
        metric: form.metric,
        connectionId: form.connectionId || undefined,
        threshold: form.metric === "guest_stopped" ? 1 : Number(form.threshold),
        durationMinutes: form.durationMinutes,
        severity: form.severity,
      }),
    onSuccess: () => {
      toast.success("Alert rule updated")
      queryClient.invalidateQueries({ queryKey: ["alert-rules"] })
      setForm(EMPTY_RULE_FORM)
      setShowForm(false)
    },
    onError: (err) => toast.error(err instanceof ApiError ? err.message : "Failed to update rule"),
  })

  const deleteRuleMutation = useMutation({
    mutationFn: (id: string) => api.delete(`/alert-rules/${id}`),
    onSuccess: () => {
      toast.success("Rule deleted")
      queryClient.invalidateQueries({ queryKey: ["alert-rules"] })
    },
    onError: (err) => toast.error(err instanceof ApiError ? err.message : "Failed to delete rule"),
  })

  async function removeRule(rule: AlertRule) {
    const ok = await confirm({
      title: `Delete rule "${rule.name}"?`,
      description: "PVECenter stops evaluating this threshold. Existing alerts stay until they resolve or are silenced.",
      confirmLabel: "Delete rule",
    })
    if (ok) deleteRuleMutation.mutate(rule.id)
  }

  function editRule(rule: AlertRule) {
    setForm({
      id: rule.id,
      name: rule.name,
      metric: rule.metric,
      connectionId: rule.connectionId ?? "",
      threshold: rule.metric === "guest_stopped" ? "90" : String(rule.threshold),
      durationMinutes: rule.durationMinutes ?? 0,
      severity: rule.severity,
    })
    setShowForm(true)
    // Bring the form into view when the edit button lives at the bottom.
    requestAnimationFrame(() => document.getElementById("alert-rule-form")?.scrollIntoView({ behavior: "smooth", block: "start" }))
  }

  const donutData = useMemo(
    () => [
      { name: "Critical", value: summaryQuery.data?.critical ?? 0, color: "var(--status-error)" },
      { name: "Warning", value: summaryQuery.data?.warning ?? 0, color: "var(--status-warn)" },
    ],
    [summaryQuery.data],
  )
  const totalActive = (summaryQuery.data?.critical ?? 0) + (summaryQuery.data?.warning ?? 0)

  const thresholdNum = Number(form.threshold)
  const needsThreshold = form.metric !== "guest_stopped"
  const thresholdInvalid = needsThreshold && (form.threshold.trim() === "" || !Number.isFinite(thresholdNum) || thresholdNum <= 0 || thresholdNum > 100)
  const ruleFormInvalid = !form.name.trim() || thresholdInvalid

  const alertColumns = useMemo<ColumnDef<AlertInstance>[]>(
    () => [
      {
        accessorKey: "severity",
        header: "Severity",
        cell: (c) => <Badge variant={c.getValue<string>() === "critical" ? "error" : "warn"}>{c.getValue<string>()}</Badge>,
      },
      {
        accessorKey: "resourceName",
        header: "Resource",
        cell: (c) => (
          <Link to={alertUrl(c.row.original)} className="underline-offset-2 hover:underline" data-tip="Open this resource">
            {c.getValue<string>()}
          </Link>
        ),
      },
      { accessorKey: "connectionName", header: "Connection", meta: { hideBelowMd: true } },
      { accessorKey: "metric", header: "Metric", cell: (c) => ALERT_METRIC_LABELS[c.getValue<string>()] ?? c.getValue<string>() },
      {
        id: "value",
        header: "Value",
        meta: { hideBelowMd: true },
        cell: (c) => (
          <span className="font-mono text-xs whitespace-nowrap tabular">
            {formatAlertValue(c.row.original.metric, c.row.original.value, c.row.original.threshold)}
          </span>
        ),
      },
      {
        accessorKey: "triggeredAt",
        header: "Triggered",
        cell: (c) => <Timestamp iso={c.getValue<string>()} className="text-xs text-[var(--text-muted)]" />,
      },
      {
        id: "actions",
        header: "",
        cell: (c) => (
          // A menu rather than a single button: "mute this for the 4 hours
          // the maintenance takes" is the common case, and an open-ended
          // mute is the one people forget to undo.
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button
                needs="operator"
                connId={c.row.original.connectionId}
                size="sm"
                variant="ghost"
                loading={silencingId === c.row.original.id}
                disabled={silencingId !== null && silencingId !== c.row.original.id}
                aria-label={`Silence alert for ${c.row.original.resourceName}`}
              >
                {silencingId !== c.row.original.id && <BellOff className="h-3.5 w-3.5" />} Silence
                <ChevronDown className="h-3 w-3 opacity-60" aria-hidden />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuLabel>Silence for</DropdownMenuLabel>
              {SILENCE_CHOICES.map((choice) => (
                <DropdownMenuItem key={choice.minutes} onSelect={() => silenceMutation.mutate({ id: c.row.original.id, minutes: choice.minutes })}>
                  {choice.label}
                </DropdownMenuItem>
              ))}
              <DropdownMenuSeparator />
              <DropdownMenuItem onSelect={() => silenceMutation.mutate({ id: c.row.original.id, minutes: 0 })}>Until it resolves</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        ),
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [silencingId],
  )

  const silencedColumns = useMemo<ColumnDef<AlertInstance>[]>(
    () => [
      {
        accessorKey: "severity",
        header: "Severity",
        cell: (c) => <Badge variant={c.getValue<string>() === "critical" ? "error" : "warn"}>{c.getValue<string>()}</Badge>,
      },
      { accessorKey: "resourceName", header: "Resource" },
      { accessorKey: "connectionName", header: "Connection", meta: { hideBelowMd: true } },
      { accessorKey: "metric", header: "Metric", cell: (c) => ALERT_METRIC_LABELS[c.getValue<string>()] ?? c.getValue<string>() },
      {
        accessorKey: "silencedUntil",
        header: "Returns",
        cell: (c) => {
          const until = c.getValue<string | undefined>()
          const left = until ? formatTimeLeft(until) : ""
          if (!until) return <span className="text-xs text-[var(--text-muted)]">When un-silenced or resolved</span>
          return (
            <span className="text-xs tabular" data-tip={new Date(until).toLocaleString()}>
              {left ? `in ${left}` : "any moment"}
            </span>
          )
        },
      },
      {
        id: "actions",
        header: "",
        cell: (c) => (
          <Button
            needs="operator"
                connId={c.row.original.connectionId}
            size="sm"
            variant="ghost"
            loading={unsilencingId === c.row.original.id}
            disabled={unsilencingId !== null && unsilencingId !== c.row.original.id}
            onClick={() => unsilenceMutation.mutate(c.row.original.id)}
          >
            Un-silence
          </Button>
        ),
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [unsilencingId],
  )

  const ruleColumns = useMemo<ColumnDef<AlertRule>[]>(
    () => [
      { accessorKey: "name", header: "Name" },
      { accessorKey: "metric", header: "Metric", cell: (c) => ALERT_METRIC_LABELS[c.getValue<string>()] ?? c.getValue<string>() },
      {
        accessorKey: "threshold",
        header: "Threshold",
        cell: (c) => <span className="tabular">{c.row.original.metric === "guest_stopped" ? "—" : `${c.getValue<number>()}%`}</span>,
      },
      {
        accessorKey: "durationMinutes",
        header: "Fires",
        meta: { hideBelowMd: true },
        cell: (c) => <span className="text-[var(--text-muted)]">{ruleDurationLabel(c.getValue<number | undefined>() ?? 0)}</span>,
      },
      {
        accessorKey: "severity",
        header: "Severity",
        cell: (c) => <Badge variant={c.getValue<string>() === "critical" ? "error" : "warn"}>{c.getValue<string>()}</Badge>,
      },
      {
        id: "scope",
        header: "Scope",
        meta: { hideBelowMd: true },
        cell: (c) => {
          const id = c.row.original.connectionId
          if (!id) return "All connections"
          return inventory?.find((conn) => conn.connectionId === id)?.name ?? "One connection"
        },
      },
      {
        id: "actions",
        header: "",
        cell: (c) => (
          <div className="flex items-center gap-0.5">
            <Hint label="Edit rule">
              <Button adminOnly size="icon" variant="ghost" aria-label={`Edit rule ${c.row.original.name}`} onClick={() => editRule(c.row.original)}>
                <Pencil className="h-4 w-4" />
              </Button>
            </Hint>
            <Hint label="Delete rule">
              <Button
                adminOnly
                size="icon"
                variant="ghost-danger"
                aria-label={`Delete rule ${c.row.original.name}`}
                onClick={() => removeRule(c.row.original)}
              >
                <Trash2 className="h-4 w-4" />
              </Button>
            </Hint>
          </div>
        ),
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [deleteRuleMutation, inventory],
  )

  return (
    <div className="space-y-4">
      <PageHeader
        title="Alerts"
        description="Your own rules, plus built-in checks for unreachable hosts, offline nodes, failed backups and expiring certificates."
        icon={AlertTriangle}
        onRefresh={() => {
          void queryClient.invalidateQueries({ queryKey: ["alerts"] })
          void queryClient.invalidateQueries({ queryKey: ["alerts-summary"] })
          void queryClient.invalidateQueries({ queryKey: ["alert-rules"] })
          void queryClient.invalidateQueries({ queryKey: ["connection-health"] })
        }}
        refreshing={activeAlertsQuery.isRefetching || summaryQuery.isRefetching}
        actions={
          <Button adminOnly onClick={() => { setForm(EMPTY_RULE_FORM); setShowForm((s) => !s) }}>
            <Plus className="h-4 w-4" /> New rule
          </Button>
        }
      />

      {downConnections.length > 0 && (
        <Card className="border-[var(--status-error)]/40 bg-[color-mix(in_oklab,var(--status-error)_6%,transparent)]">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-[var(--status-error)]">
              <WifiOff className="h-4 w-4" /> {downConnections.length} connection{downConnections.length === 1 ? "" : "s"} unreachable
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-2">
            <p className="text-xs text-[var(--text-muted)]">
              PVECenter can't reach these Proxmox hosts at all — a notification was already sent to every configured channel.
              This is tracked independently of threshold rules below, since there's no metric to evaluate when a host is fully offline.
            </p>
            {downConnections.map((h) => (
              <div key={h.connectionId} className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-[var(--status-error)]/30 bg-[var(--bg-surface)] px-3 py-2 text-sm">
                <div className="flex min-w-0 items-center gap-2">
                  <Badge variant="error">down</Badge>
                  <span className="font-medium">{h.connectionName}</span>
                  {h.lastError && <span className="min-w-0 text-xs text-[var(--text-muted)]" data-tip={h.lastError}>{h.message ?? h.lastError}</span>}
                </div>
                <span className="shrink-0 text-xs text-[var(--text-muted)] tabular">unreachable for {ageFrom(h.since)}</span>
              </div>
            ))}
          </CardContent>
        </Card>
      )}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <Card className="lg:col-span-1">
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <ChartPie className="h-4 w-4" /> Alert summary
            </CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col items-center gap-2">
            {summaryQuery.isError ? (
              <ErrorState title="Couldn't load summary" onRetry={summaryQuery.refetch} />
            ) : summaryQuery.isLoading ? (
              <div className="py-4" aria-busy>
                <div className="mx-auto h-[150px] w-[150px] animate-pulse rounded-full bg-[var(--bg-muted)]" />
              </div>
            ) : (
              <>
                <DonutChart data={donutData} centerValue={String(totalActive)} centerLabel="active" height={150} />
                <div className="flex gap-4 text-xs">
                  <span className="flex items-center gap-1.5"><StatusDot status="error" /> Critical: <span className="tabular">{summaryQuery.data?.critical ?? 0}</span></span>
                  <span className="flex items-center gap-1.5"><StatusDot status="warn" /> Warning: <span className="tabular">{summaryQuery.data?.warning ?? 0}</span></span>
                </div>
              </>
            )}
          </CardContent>
        </Card>

        <Card className="lg:col-span-2">
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <ShieldAlert className="h-4 w-4" /> Active alerts
            </CardTitle>
          </CardHeader>
          <CardContent>
            {activeAlertsQuery.isError ? (
              <ErrorState title="Couldn't load active alerts" onRetry={activeAlertsQuery.refetch} />
            ) : (
              <DataTable
                storageKey="alerts-1"
                columns={alertColumns}
                data={activeAlertsQuery.data ?? []}
                loading={activeAlertsQuery.isLoading}
                searchPlaceholder="Search alerts..."
                emptyMessage={cannotSee ?? "No active alerts — everything PVECenter watches is healthy."}
                pageSize={5}
              />
            )}
          </CardContent>
        </Card>
      </div>

      {/* Silenced alerts used to vanish with no trace and no way back — this
          card is the way back. Hidden entirely while there's nothing silenced
          (and no error worth surfacing about it). */}
      {(silencedAlertsQuery.isError || (silencedAlertsQuery.data?.length ?? 0) > 0) && (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <BellOff className="h-4 w-4" /> Silenced alerts
              <Badge variant="outline">{silencedAlertsQuery.data?.length ?? 0}</Badge>
            </CardTitle>
            <p className="text-xs text-[var(--text-muted)]">Muted on purpose. A timed silence ends by itself; any silence ends early if you un-silence it or the condition clears.</p>
          </CardHeader>
          <CardContent>
            {silencedAlertsQuery.isError ? (
              <ErrorState title="Couldn't load silenced alerts" onRetry={silencedAlertsQuery.refetch} />
            ) : (
              <DataTable
                storageKey="alerts-2"
                columns={silencedColumns}
                data={silencedAlertsQuery.data ?? []}
                loading={silencedAlertsQuery.isLoading}
                searchPlaceholder="Search silenced alerts..."
                emptyMessage="Nothing is silenced."
                pageSize={5}
              />
            )}
          </CardContent>
        </Card>
      )}

      {showForm && (
        <Card id="alert-rule-form">
          <CardHeader>
            <CardTitle>{form.id ? `Edit rule "${form.name}"` : "New alert rule"}</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
              <div className="space-y-1.5">
                <Label>Name</Label>
                <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="e.g. Storage node CPU" />
              </div>
              <div className="space-y-1.5">
                <Label>Metric</Label>
                <Select value={form.metric} onValueChange={(v) => setForm({ ...form, metric: v })}>
                  <SelectTrigger><SelectValue /></SelectTrigger>
                  <SelectContent>
                    {RULE_METRICS.map((k) => (
                      <SelectItem key={k} value={k}>{ALERT_METRIC_LABELS[k]}</SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              {needsThreshold && (
                <div className="space-y-1.5">
                  <Label>Threshold (%)</Label>
                  <Input type="number" min={1} max={100} value={form.threshold} onChange={(e) => setForm({ ...form, threshold: e.target.value })} />
                </div>
              )}
              <div className="space-y-1.5">
                <Label>Fires</Label>
                <Select value={String(form.durationMinutes)} onValueChange={(v) => setForm({ ...form, durationMinutes: Number(v) })}>
                  <SelectTrigger><SelectValue /></SelectTrigger>
                  <SelectContent>
                    {DURATION_CHOICES.some((d) => d.minutes === form.durationMinutes) ? null : (
                      <SelectItem value={String(form.durationMinutes)}>{ruleDurationLabel(form.durationMinutes)}</SelectItem>
                    )}
                    {DURATION_CHOICES.map((d) => (
                      <SelectItem key={d.minutes} value={String(d.minutes)}>{d.label}</SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label>Severity</Label>
                <Select value={form.severity} onValueChange={(v) => setForm({ ...form, severity: v })}>
                  <SelectTrigger><SelectValue /></SelectTrigger>
                  <SelectContent>
                    <SelectItem value="warning">Warning</SelectItem>
                    <SelectItem value="critical">Critical</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5 sm:col-span-2">
                <Label>Applies to</Label>
                {/* "all" is a sentinel for the empty connectionId: a Select can't
                    choose "no value", so without an explicit option a rule
                    scoped to one connection could never be widened again. */}
                <Select value={form.connectionId || "all"} onValueChange={(v) => setForm({ ...form, connectionId: v === "all" ? "" : v })}>
                  <SelectTrigger><SelectValue /></SelectTrigger>
                  <SelectContent>
                    <SelectItem value="all">All connections</SelectItem>
                    {inventory?.map((c) => (
                      <SelectItem key={c.connectionId} value={c.connectionId}>{c.name}</SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </div>
            <p className="text-xs text-[var(--text-muted)]">
              {needsThreshold
                ? "A delay keeps short spikes quiet: the value has to stay above the threshold for that long."
                : "Fires for guests that were running and then stopped. Guests that were already off stay quiet."}
            </p>
            {thresholdInvalid && form.threshold.trim() !== "" && (
              <p className="text-xs text-[var(--status-error)]">Threshold must be a number between 1 and 100.</p>
            )}
            <div className="flex gap-2">
              {form.id ? (
                <Button disabled={ruleFormInvalid} loading={updateRuleMutation.isPending} onClick={() => updateRuleMutation.mutate()}>
                  Save changes
                </Button>
              ) : (
                <Button disabled={ruleFormInvalid} loading={createRuleMutation.isPending} onClick={() => createRuleMutation.mutate()}>
                  Create rule
                </Button>
              )}
              <Button variant="ghost" onClick={() => { setShowForm(false); setForm(EMPTY_RULE_FORM) }}>Cancel</Button>
            </div>
          </CardContent>
        </Card>
      )}

      <Card>
        <CardHeader>
          <CardTitle>Alert rules</CardTitle>
        </CardHeader>
        <CardContent>
          {rulesQuery.isError ? (
            <ErrorState title="Couldn't load alert rules" onRetry={rulesQuery.refetch} />
          ) : (
            <DataTable
              storageKey="alerts-3"
              columns={ruleColumns}
              data={rulesQuery.data ?? []}
              loading={rulesQuery.isLoading}
              searchPlaceholder="Search rules..."
              emptyMessage="No alert rules configured — create one to start monitoring."
            />
          )}
        </CardContent>
      </Card>
    </div>
  )
}
