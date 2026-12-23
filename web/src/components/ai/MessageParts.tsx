import { AlertTriangle, BrainCircuit, Check, CheckCircle2, ChevronDown, Copy, Loader2, Wrench } from "lucide-react"
import { useEffect, useRef, useState } from "react"
import { toolLabel } from "@/components/ai/chatStream"
import { Button } from "@/components/ui/button"
import { useCopiedFlag } from "@/lib/useCopiedFlag"

/** A single tool-call's status, expandable to its arguments and result —
 * used both for the live in-progress list and for the ones persisted onto a
 * finished message, so "what did it check and what came back" is never a
 * dead end. Uses a native <details> element rather than a controlled-state
 * accordion: no JS needed to track which pill is open. */
export function ToolCallPill({ name, status, args, result }: { name: string; status: "running" | "ok" | "error"; args?: unknown; result?: string }) {
  const hasDetails = args !== undefined || !!result
  const body = (
    <summary className="flex cursor-pointer list-none items-center gap-1.5 px-2.5 py-1 marker:content-none [&::-webkit-details-marker]:hidden">
      {status === "running" ? (
        <Loader2 className="h-3 w-3 shrink-0 animate-spin text-brand-500" />
      ) : status === "ok" ? (
        <CheckCircle2 className="h-3 w-3 shrink-0 text-[var(--status-ok)]" />
      ) : (
        <AlertTriangle className="h-3 w-3 shrink-0 text-[var(--status-error)]" />
      )}
      <Wrench className="h-3 w-3 shrink-0 opacity-60" />
      <span className="flex-1 truncate">{toolLabel(name)}</span>
      {hasDetails && <ChevronDown className="h-3 w-3 shrink-0 opacity-50 transition-transform group-open:rotate-180" />}
    </summary>
  )
  if (!hasDetails) {
    return <div className="group w-fit animate-in rounded-xl border border-[var(--border)] bg-[var(--bg-surface)] fade-in text-xs text-[var(--text-muted)]">{body}</div>
  }
  return (
    <details className="group w-fit animate-in overflow-hidden rounded-xl border border-[var(--border)] bg-[var(--bg-surface)] fade-in text-xs text-[var(--text-muted)] open:w-full">
      {body}
      <div className="space-y-2 border-t border-[var(--border)] px-2.5 py-2">
        {args !== undefined && (
          <div>
            <div className="mb-0.5 font-medium text-[var(--text-muted)]">Arguments</div>
            <pre className="max-h-40 overflow-auto rounded-md bg-[var(--bg-muted)] p-1.5 font-mono text-[11px] whitespace-pre-wrap break-all">
              {JSON.stringify(args, null, 2)}
            </pre>
          </div>
        )}
        {result && (
          <div>
            <div className="mb-0.5 font-medium text-[var(--text-muted)]">Result</div>
            <pre className="max-h-40 overflow-auto rounded-md bg-[var(--bg-muted)] p-1.5 font-mono text-[11px] whitespace-pre-wrap break-all">{result}</pre>
          </div>
        )}
      </div>
    </details>
  )
}

/** A reasoning model's chain-of-thought, collapsible like ToolCallPill — open
 * by default while actively thinking (no answer text yet), auto-collapsing
 * the moment the real answer starts, but never fighting a manual toggle the
 * reader already made. Modeled on the "Thinking… / Show thinking" pattern
 * modern chat UIs use for reasoning models. */
export function ThinkingBlock({ text, active }: { text: string; active: boolean }) {
  const [open, setOpen] = useState(active)
  const userToggled = useRef(false)
  useEffect(() => {
    if (!active && !userToggled.current) setOpen(false)
  }, [active])

  return (
    <details
      open={open}
      onToggle={(e) => {
        userToggled.current = true
        setOpen((e.target as HTMLDetailsElement).open)
      }}
      className="group mb-1.5 w-fit max-w-full animate-in overflow-hidden rounded-xl border border-[var(--border)] bg-[var(--bg-surface)] fade-in text-xs text-[var(--text-muted)] open:w-full"
    >
      <summary className="flex cursor-pointer list-none items-center gap-1.5 px-2.5 py-1 marker:content-none [&::-webkit-details-marker]:hidden">
        {active ? (
          <Loader2 className="h-3 w-3 shrink-0 animate-spin text-brand-500" />
        ) : (
          <BrainCircuit className="h-3 w-3 shrink-0 opacity-60" />
        )}
        <span className="flex-1">{active ? "Thinking…" : "Thought process"}</span>
        <ChevronDown className="h-3 w-3 shrink-0 opacity-50 transition-transform group-open:rotate-180" />
      </summary>
      <div className="max-h-48 overflow-auto border-t border-[var(--border)] px-2.5 py-2 whitespace-pre-wrap italic">{text}</div>
    </details>
  )
}

export function ThinkingDots() {
  return (
    <span className="flex items-center gap-1 py-0.5" role="status" aria-label="Thinking">
      <span className="h-1.5 w-1.5 animate-bounce rounded-full bg-[var(--text-muted)] [animation-delay:-0.3s]" />
      <span className="h-1.5 w-1.5 animate-bounce rounded-full bg-[var(--text-muted)] [animation-delay:-0.15s]" />
      <span className="h-1.5 w-1.5 animate-bounce rounded-full bg-[var(--text-muted)]" />
    </span>
  )
}

export function CopyMessageButton({ content, onCopy }: { content: string; onCopy: (content: string) => void }) {
  const [copied, flashCopied] = useCopiedFlag()
  return (
    <Button
      size="sm"
      variant="ghost"
      className="h-6 px-2 text-xs"
      onClick={() => {
        onCopy(content)
        flashCopied()
      }}
    >
      {copied ? <Check className="h-3 w-3" /> : <Copy className="h-3 w-3" />} {copied ? "Copied" : "Copy"}
    </Button>
  )
}
