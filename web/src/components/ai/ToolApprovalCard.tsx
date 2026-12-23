import { useMutation } from "@tanstack/react-query"
import { ShieldQuestion } from "lucide-react"
import { actionLabel, type ToolApproval } from "@/components/ai/chatStream"
import { Button } from "@/components/ui/button"
import { FormError } from "@/components/ui/form-error"
import { api, ApiError } from "@/lib/api"
import { useScopedInventory } from "@/lib/fleet"

/** Asks before the assistant changes anything. It shows what the server is
 * going to run, not the model's own description of it — the two can differ,
 * which is the reason for asking. */
export function ToolApprovalCard({ approval, onAnswered }: { approval: ToolApproval; onAnswered: () => void }) {
  const answer = useMutation({
    mutationFn: (approve: boolean) => api.post(`/ai/approvals/${approval.approvalId}`, { approve }),
    onSuccess: onAnswered,
    // Failure shows below; the question stays until it is answered or ends.
  })
  // An id says nothing to the person deciding, so name what it stands for.
  const { connections } = useScopedInventory()
  const conn = connections.find((c) => c.connectionId === approval.args?.connectionId)
  const guest = conn?.resources?.find((r) => r.vmid !== undefined && r.vmid === Number(approval.args?.vmid))
  const args = Object.entries(approval.args ?? {}).map(([key, value]): [string, string] => {
    if (key === "connectionId") return ["connection", conn?.name ?? String(value)]
    if (key === "vmid") return [key, guest?.name ? `${value} (${guest.name})` : String(value)]
    return [key, typeof value === "string" ? value : JSON.stringify(value)]
  })

  return (
    <div role="alert" className="my-1.5 max-w-xl rounded-xl border border-[var(--status-warn)] bg-[color-mix(in_oklab,var(--status-warn)_8%,var(--bg-surface))] p-3.5 text-sm">
      <p className="flex items-center gap-2 font-medium">
        <ShieldQuestion className="h-4 w-4 shrink-0 text-[var(--status-warn)]" aria-hidden />
        Allow this change? {actionLabel(approval.name)}
      </p>
      {args.length > 0 && (
        <dl className="mt-2 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs">
          {args.map(([key, value]) => (
            <div key={key} className="contents">
              <dt className="text-[var(--text-muted)]">{key}</dt>
              <dd className="break-words font-mono">{value}</dd>
            </div>
          ))}
        </dl>
      )}
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <Button size="sm" disabled={answer.isPending} onClick={() => answer.mutate(true)}>
          Allow
        </Button>
        <Button size="sm" variant="secondary" disabled={answer.isPending} onClick={() => answer.mutate(false)}>
          Don't allow
        </Button>
        <span className="text-xs text-[var(--text-muted)]">Nothing runs without your answer. The question closes after {Math.round(approval.expiresInSeconds / 60)} minutes.</span>
      </div>
      {answer.error && (
        <div className="mt-2">
          <FormError message={answer.error instanceof ApiError ? answer.error.message : "Couldn't send your answer — try again."} />
        </div>
      )}
    </div>
  )
}
