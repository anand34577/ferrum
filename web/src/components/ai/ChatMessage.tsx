import { AlertTriangle, Bot, RotateCcw, User as UserIcon } from "lucide-react"
import { toast } from "sonner"
import { formatTimestamp, formatUsage, type ToolActivity, type ToolApproval } from "@/components/ai/chatStream"
import { Markdown } from "@/components/ai/Markdown"
import { CopyMessageButton, ThinkingBlock, ThinkingDots, ToolCallPill } from "@/components/ai/MessageParts"
import { ToolApprovalCard } from "@/components/ai/ToolApprovalCard"
import { Button } from "@/components/ui/button"
import { copyText } from "@/lib/clipboard"
import type { DisplayMessage } from "@/lib/useAIConversations"
import { cn } from "@/lib/utils"

/** The state of an answer that is still being written. */
export interface LiveAnswer {
  reasoning: string | null
  toolActivity: ToolActivity[]
  approval: ToolApproval | null
  onApprovalAnswered: () => void
}

function copyMessage(content: string) {
  void copyText(content).then((ok) => (ok ? toast.success("Copied to clipboard") : toast.error("Could not copy to clipboard")))
}

/** One message with everything that belongs to it: reasoning, tool calls, a
 * pending question, the text, and what can be done with it. */
export function ChatMessage({
  message: m,
  live,
  onRegenerate,
}: {
  message: DisplayMessage & { streaming?: boolean }
  live: LiveAnswer // only looked at while m.streaming
  onRegenerate?: () => void
}) {
  return (
    <div
      data-mid={m.id}
      className={cn(
        "group flex scroll-mt-4 animate-in gap-3 fade-in slide-in-from-bottom-1 duration-300",
        m.role === "user" && "flex-row-reverse",
      )}
    >
      <div
        className={cn(
          "flex h-7 w-7 shrink-0 items-center justify-center rounded-md shadow-sm ring-1",
          m.role === "user"
            ? "bg-brand-600 text-white ring-brand-700/50"
            : "bg-gradient-to-br from-brand-500/20 to-brand-600/10 text-brand-500 ring-[var(--border)]",
        )}
      >
        {m.role === "user" ? <UserIcon className="h-3.5 w-3.5" /> : <Bot className="h-3.5 w-3.5" />}
      </div>
      <div className={cn("min-w-0 max-w-[75%]", m.role === "user" && "flex flex-col items-end")}>
        {/* The model's reasoning, if any — shown ahead of tool calls and
            the answer itself, same ordering it actually happens in.
            Whenever a model actually sends reasoning content there's
            one to show here, so there's no separate on/off toggle for
            it — the "Reasoning" picker above controls whether the model
            reasons at all, not whether it's displayed. */}
        {(m.streaming ? live.reasoning : m.reasoning) && (
          <ThinkingBlock text={(m.streaming ? live.reasoning : m.reasoning) ?? ""} active={!!m.streaming && !m.content} />
        )}
        {/* Live tool-call activity while this message is streaming, or —
            once it's committed — the same evidence kept alongside it so
            "what did it check" is never lost after the answer lands. */}
        {m.streaming && live.toolActivity.length > 0 && (
          <div className="mb-1.5 space-y-1">
            {live.toolActivity.map((t, idx) => (
              <ToolCallPill key={`${t.name}-${idx}`} name={t.name} status={t.status} args={t.args} result={t.result} />
            ))}
          </div>
        )}
        {m.streaming && live.approval && <ToolApprovalCard key={live.approval.approvalId} approval={live.approval} onAnswered={live.onApprovalAnswered} />}
        {!m.streaming && m.toolCalls && m.toolCalls.length > 0 && (
          <div className="mb-1.5 space-y-1">
            {m.toolCalls.map((t, idx) => (
              <ToolCallPill key={`${t.name}-${idx}`} name={t.name} status={t.ok ? "ok" : "error"} args={t.args} result={t.result} />
            ))}
          </div>
        )}
        {/* An assistant message with no text and no error (e.g. Stop hit
            before the model produced anything) has nothing to show beyond
            its tool pills above — skip the bubble instead of rendering an
            empty box. */}
        {(m.role !== "assistant" || m.content || m.error || (m.streaming && live.toolActivity.length === 0 && !live.reasoning)) && (
          <div
            className={cn(
              "rounded-xl border px-3.5 py-2.5 text-sm",
              m.role === "user"
                ? "border-brand-700 bg-brand-600 text-white shadow-sm"
                : m.error && !m.content
                  ? "border-[var(--status-error)]/40 bg-[var(--status-error)]/5 shadow-sm"
                  : "border-[var(--border)] bg-[var(--bg-surface)] shadow-sm",
            )}
          >
            {m.role === "assistant" ? (
              m.content ? (
                <>
                  <Markdown text={m.content} />
                  {m.streaming && <span className="ml-0.5 inline-block h-3.5 w-[2px] translate-y-0.5 animate-pulse bg-brand-500" aria-hidden />}
                </>
              ) : m.error ? (
                <span className="flex items-start gap-1.5 text-[var(--status-error)]">
                  <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                  {m.error}
                </span>
              ) : m.streaming && live.toolActivity.length === 0 && !live.reasoning ? (
                <ThinkingDots />
              ) : null
            ) : (
              <span className="whitespace-pre-wrap">{m.content}</span>
            )}
          </div>
        )}
        {m.role === "user" && m.createdAt && (
          <span className="mt-1 text-[10px] text-[var(--text-muted)]">{formatTimestamp(m.createdAt)}</span>
        )}
        {m.role === "assistant" && !m.streaming && (m.content || m.error) && (
          <div className="mt-1 flex items-center gap-2">
            {(m.createdAt || m.usage) && (
              <span className="text-[10px] text-[var(--text-muted)]">
                {m.createdAt && formatTimestamp(m.createdAt)}
                {m.createdAt && m.usage && " · "}
                {m.usage && formatUsage(m.usage)}
              </span>
            )}
            <div className={cn("flex items-center gap-2 transition-opacity", !m.error && "opacity-0 group-hover:opacity-100 focus-within:opacity-100")}>
              {m.content && <CopyMessageButton content={m.content} onCopy={copyMessage} />}
              {onRegenerate && (
                <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={onRegenerate}>
                  <RotateCcw className="h-3 w-3" /> {m.error ? "Retry" : "Regenerate"}
                </Button>
              )}
            </div>
          </div>
        )}
      </div>
    </div>
  )
}
