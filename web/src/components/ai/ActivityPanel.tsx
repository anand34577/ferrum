import { useQuery } from "@tanstack/react-query"
import { Activity, CheckCircle2, ChevronDown, XCircle } from "lucide-react"
import { formatJSON, toolLabel } from "@/components/ai/chatStream"
import { Badge } from "@/components/ui/badge"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type ToolCallRecord } from "@/lib/api"
import { formatRelativeTime } from "@/lib/utils"

/**
 * "What has the AI done on my behalf" — every tool call this account has
 * triggered, via the chat's own tool loop or an external MCP client,
 * successful or not. Backed by GET /ai/activity (self-scoped; admins get a
 * system-wide equivalent in the Audit Log page).
 */
export function ActivityPanel({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const query = useQuery({
    queryKey: ["ai", "activity"],
    queryFn: () => api.get<ToolCallRecord[]>("/ai/activity"),
    enabled: open,
    refetchInterval: open ? 5000 : false,
  })
  const records = query.data ?? []

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Activity className="h-4 w-4" /> Your AI &amp; MCP activity
          </DialogTitle>
          <DialogDescription>Every tool call made on your behalf — by the assistant or an MCP client using your keys — most recent first.</DialogDescription>
        </DialogHeader>
        <div className="max-h-[60vh] space-y-1.5 overflow-y-auto">
          {query.isLoading ? (
            <div className="space-y-1.5" aria-busy>
              <Skeleton className="h-12 w-full" />
              <Skeleton className="h-12 w-full" />
              <Skeleton className="h-12 w-full" />
            </div>
          ) : records.length === 0 ? (
            <p className="py-6 text-center text-sm text-[var(--text-muted)]">No tool calls yet — anything the assistant looks up or does on your behalf will show up here.</p>
          ) : (
            records.map((r) => (
              <details key={r.id} className="group rounded-md border border-[var(--border)] px-3 py-2 text-sm">
                <summary className="flex cursor-pointer list-none items-start gap-2.5 [&::-webkit-details-marker]:hidden">
                  {r.ok ? <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--status-ok)]" /> : <XCircle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--status-error)]" />}
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-mono text-xs">{toolLabel(r.tool)}</span>
                      <Badge variant={r.source === "mcp" ? "brand" : "outline"}>{r.source === "mcp" ? "MCP" : "Chat"}</Badge>
                      {r.username && <span className="text-xs text-[var(--text-muted)]">{r.username}</span>}
                    </div>
                    {r.error && <p className="mt-0.5 truncate text-xs text-[var(--status-error)]">{r.error}</p>}
                    <p className="mt-0.5 text-xs text-[var(--text-muted)]">{formatRelativeTime(r.createdAt)}</p>
                  </div>
                  {r.args && <ChevronDown className="mt-0.5 h-3.5 w-3.5 shrink-0 opacity-50 transition-transform group-open:rotate-180" />}
                </summary>
                {r.args && (
                  <pre className="mt-2 max-h-40 overflow-auto rounded-sm bg-[var(--bg-muted)] p-1.5 font-mono text-[11px] whitespace-pre-wrap break-all">
                    {formatJSON(r.args)}
                  </pre>
                )}
              </details>
            ))
          )}
        </div>
      </DialogContent>
    </Dialog>
  )
}
