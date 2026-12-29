import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query"
import type { ColumnDef } from "@tanstack/react-table"
import { Bot, CheckCircle2, ClipboardList, XCircle } from "lucide-react"
import { useMemo, useState } from "react"
import { Link } from "react-router-dom"
import { Badge } from "@/components/ui/badge"
import { Card, CardContent } from "@/components/ui/card"
import { DataTable } from "@/components/ui/data-table"
import { ErrorState } from "@/components/ui/error-state"
import { FormError } from "@/components/ui/form-error"
import { MultiSelect } from "@/components/ui/multi-select"
import { PageHeader } from "@/components/ui/page-header"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Timestamp } from "@/components/ui/timestamp"
import { api, type ToolCallRecord } from "@/lib/api"
import { DateRangePicker } from "@/components/ui/date-range-picker"
import { type DateRange, rangeToInstants } from "@/lib/dates"
import { cn } from "@/lib/utils"

interface AuditEntry {
  id: string
  username: string
  action: string
  category: string
  target?: string
  ip?: string
  createdAt: string
}

const categoryVariant: Record<string, "ok" | "warn" | "error" | "default"> = {
  admin: "error",
  connections: "warn",
  vm: "ok",
}

export function AuditPage() {
  const queryClient = useQueryClient()
  return (
    <div className="space-y-4">
      <PageHeader
        title="Audit Log"
        description="Every action taken through this PVECenter instance."
        icon={ClipboardList}
        onRefresh={() => {
          void queryClient.invalidateQueries({ queryKey: ["audit"] })
          void queryClient.invalidateQueries({ queryKey: ["admin", "ai", "activity"] })
        }}
      />
      <AuditStatusNote />
      <Tabs defaultValue="audit">
        <TabsList>
          <TabsTrigger value="audit">General audit log</TabsTrigger>
          <TabsTrigger value="ai">AI &amp; MCP activity</TabsTrigger>
        </TabsList>
        <TabsContent value="audit"><GeneralAuditLog /></TabsContent>
        <TabsContent value="ai"><AIActivityLog /></TabsContent>
      </Tabs>
    </div>
  )
}

/** Says how far back the log goes — and, if entries were lost, that it is
 * incomplete. An audit log that silently misses entries is worse than none. */
function AuditStatusNote() {
  const { data } = useQuery({
    queryKey: ["audit", "status"],
    queryFn: () => api.get<{ writeFailures: number; retentionDays: number }>("/audit/status"),
  })
  if (!data) return null
  return (
    <>
      {data.writeFailures > 0 && (
        <FormError
          message={`${data.writeFailures} ${data.writeFailures === 1 ? "entry" : "entries"} could not be saved since PVECenter started, so this log is incomplete. The server's own log has them, along with the reason.`}
        />
      )}
      <p className="text-xs text-[var(--text-muted)]">
        Entries are kept for {data.retentionDays} days.{" "}
        <Link to="/settings#system" className="underline underline-offset-2 hover:text-[var(--text)]">
          Change
        </Link>
      </p>
    </>
  )
}

// Mirrors auditLogDefaultLimit / auditLogMaxLimit in internal/api/users.go.
const RECENT_LIMIT = 200
const RANGE_LIMIT = 5000

function GeneralAuditLog() {
  const [range, setRange] = useState<DateRange>({})
  const { from, to } = rangeToInstants(range)
  const limit = from ? RANGE_LIMIT : RECENT_LIMIT
  const { data, isLoading, isError, refetch, isPlaceholderData } = useQuery({
    queryKey: ["audit", from ?? null, to ?? null],
    queryFn: () => {
      const params = new URLSearchParams({ limit: String(limit) })
      if (from) params.set("from", from)
      if (to) params.set("to", to)
      return api.get<AuditEntry[]>(`/audit?${params.toString()}`)
    },
    // Keep the previous rows on screen while a new range loads instead of
    // collapsing the table to skeletons on every calendar click.
    placeholderData: keepPreviousData,
  })
  const [category, setCategory] = useState<string[]>([])
  const truncated = (data?.length ?? 0) >= limit

  const categories = useMemo(() => Array.from(new Set((data ?? []).map((e) => e.category))).sort(), [data])
  const filtered = useMemo(
    () => (category.length === 0 ? data ?? [] : (data ?? []).filter((e) => category.includes(e.category))),
    [data, category],
  )

  const columns = useMemo<ColumnDef<AuditEntry>[]>(
    () => [
      {
        accessorKey: "createdAt",
        header: "Time",
        // Forensic surface: absolute first, relative age on hover.
        cell: (c) => <Timestamp iso={c.getValue<string>()} mode="absolute" className="text-xs text-[var(--text-muted)]" />,
      },
      { accessorKey: "username", header: "User" },
      {
        accessorKey: "action",
        header: "Action",
        cell: (c) => <span className="font-mono text-xs">{c.getValue<string>()}</span>,
      },
      {
        accessorKey: "category",
        header: "Category",
        cell: (c) => <Badge variant={categoryVariant[c.getValue<string>()] ?? "default"}>{c.getValue<string>()}</Badge>,
      },
      { accessorKey: "target", header: "Target", meta: { hideBelowMd: true }, cell: (c) => <span className="text-xs text-[var(--text-muted)]">{c.getValue<string>()}</span> },
      { accessorKey: "ip", header: "IP", meta: { hideBelowMd: true }, cell: (c) => <span className="font-mono text-xs text-[var(--text-muted)]">{c.getValue<string>()}</span> },
    ],
    [],
  )

  if (isError) return <ErrorState title="Couldn't load the audit log" onRetry={refetch} />

  return (
    // Dimmed while a newly-picked range is loading: the rows still on screen
    // belong to the previous range.
    <Card className={cn("transition-opacity", isPlaceholderData && "opacity-60")} aria-busy={isPlaceholderData || undefined}>
      <CardContent className="pt-4">
        <DataTable
          storageKey="audit-1"
          columns={columns}
          data={filtered}
          loading={isLoading}
          searchPlaceholder="Search audit log..."
          emptyMessage={range.from ? "Nothing was recorded in this date range." : "No activity recorded yet."}
          exportName={`pvecenter-audit-${new Date().toISOString().slice(0, 10)}`}
          toolbar={
            <>
              <DateRangePicker value={range} onChange={setRange} maxDate={new Date()} className="w-full sm:w-56" />
              <MultiSelect
                options={categories.map((c) => ({ value: c, label: c }))}
                selected={category}
                onChange={setCategory}
                allLabel="All categories"
                label="Filter by category"
                className="w-44"
              />
            </>
          }
        />
        {/* The server caps how much it returns — say so, and say how to see
            the rest, instead of letting a partial log pass for a complete one. */}
        {!isLoading && truncated && (
          <p className="mt-3 text-xs text-[var(--text-muted)]">
            {range.from
              ? `Showing the newest ${limit.toLocaleString()} entries in this range — narrow the dates to see earlier ones.`
              : `Showing the latest ${limit.toLocaleString()} entries — pick a date range to look further back.`}
          </p>
        )}
      </CardContent>
    </Card>
  )
}

/** Every tool call any user's AI Assistant session or MCP client has made,
 * across the whole instance — what state-changing REST actions look like in
 * the general audit log above, this is for the read+write agentic surface:
 * "who let an LLM do what, and did it succeed." */
function AIActivityLog() {
  const { data, isLoading, isError, refetch } = useQuery({ queryKey: ["admin", "ai", "activity"], queryFn: () => api.get<ToolCallRecord[]>("/admin/ai/activity") })

  const columns = useMemo<ColumnDef<ToolCallRecord>[]>(
    () => [
      {
        accessorKey: "createdAt",
        header: "Time",
        cell: (c) => <Timestamp iso={c.getValue<string>()} mode="absolute" className="text-xs text-[var(--text-muted)]" />,
      },
      { accessorKey: "username", header: "User" },
      {
        accessorKey: "source",
        header: "Source",
        cell: (c) => <Badge variant={c.getValue<string>() === "mcp" ? "brand" : "outline"}>{c.getValue<string>() === "mcp" ? "MCP" : "Chat"}</Badge>,
      },
      { accessorKey: "tool", header: "Tool", cell: (c) => <span className="font-mono text-xs">{c.getValue<string>()}</span> },
      {
        accessorKey: "ok",
        header: "Result",
        cell: (c) =>
          c.getValue<boolean>() ? (
            <span className="inline-flex items-center gap-1 text-xs text-[var(--status-ok)]"><CheckCircle2 className="h-3.5 w-3.5" /> OK</span>
          ) : (
            // The provider's error text renders right in the cell — a
            // title-only tooltip is unreachable by keyboard and easy to miss.
            <span className="inline-flex max-w-56 flex-col items-start text-xs text-[var(--status-error)]">
              <span className="inline-flex items-center gap-1"><XCircle className="h-3.5 w-3.5" /> Failed</span>
              {c.row.original.error && (
                <span className="w-full truncate text-[10px] text-[var(--text-muted)]" data-tip={c.row.original.error}>
                  {c.row.original.error}
                </span>
              )}
            </span>
          ),
      },
    ],
    [],
  )

  if (isError) return <ErrorState title="Couldn't load AI/MCP activity" onRetry={refetch} />

  return (
    <Card>
      <CardContent className="pt-4">
        <DataTable
          storageKey="audit-2"
          columns={columns}
          data={data ?? []}
          loading={isLoading}
          searchPlaceholder="Search tool calls..."
          exportName={`pvecenter-ai-activity-${new Date().toISOString().slice(0, 10)}`}
          emptyMessage="No AI or MCP tool calls recorded yet."
        />
        {!isLoading && (data?.length ?? 0) === 0 && (
          <p className="mt-3 flex items-center gap-1.5 text-xs text-[var(--text-muted)]">
            <Bot className="h-3.5 w-3.5" /> This fills in once someone uses the AI Assistant or connects an MCP client.
          </p>
        )}
      </CardContent>
    </Card>
  )
}
