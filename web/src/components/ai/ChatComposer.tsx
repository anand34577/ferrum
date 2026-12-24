import { Send, Square, Terminal } from "lucide-react"
import { useMemo, useState } from "react"
import { SLASH_COMMANDS, type SlashCommand } from "@/components/ai/commands"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

/** The message box, with the "/" command menu above it. */
export function ChatComposer({
  answering,
  busy,
  draft,
  onDraftChange,
  onSend,
  onCommand,
  onStop,
}: {
  /** The answer being written belongs to the conversation on screen. */
  answering: boolean
  /** Some conversation is being answered; only one can be at a time. */
  busy: boolean
  draft: string
  onDraftChange: (text: string) => void
  onSend: () => void
  onCommand: (command: SlashCommand) => void
  onStop: () => void
}) {
  // Escape dismisses the slash-command popup without wiping what was typed —
  // it also lets someone send a literal message that starts with "/".
  const [slashDismissed, setSlashDismissed] = useState(false)
  const [slashIndex, setSlashIndex] = useState(0)
  const slashMatches = useMemo(() => {
    if (slashDismissed || !draft.startsWith("/") || draft.includes(" ") || draft.includes("\n")) return []
    return SLASH_COMMANDS.filter((c) => c.cmd.startsWith(draft.toLowerCase()))
  }, [draft, slashDismissed])

  return (
    <div className="relative border-t border-[var(--border)] p-3">
      {slashMatches.length > 0 && (
        <div className="absolute inset-x-3 bottom-full mb-1.5 overflow-hidden rounded-md border border-[var(--border)] bg-[var(--bg-elevated)] shadow-lg">
          {slashMatches.map((c, idx) => (
            <button
              key={c.cmd}
              type="button"
              onMouseEnter={() => setSlashIndex(idx)}
              onClick={() => onCommand(c)}
              className={cn(
                "flex w-full items-center gap-2.5 px-3 py-2 text-left text-sm transition-colors",
                idx === slashIndex ? "bg-[var(--bg-muted)]" : "hover:bg-[var(--bg-surface-hover)]",
              )}
            >
              <Terminal className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
              <span className="font-mono text-xs text-brand-500">{c.cmd}</span>
              <span className="truncate text-xs text-[var(--text-muted)]">{c.label}</span>
            </button>
          ))}
        </div>
      )}
      <div className="flex items-end gap-2 rounded-xl border border-[var(--border)] bg-[var(--bg-surface)] p-1.5 pl-3.5 shadow-sm transition-colors focus-within:border-brand-500/60 focus-within:ring-2 focus-within:ring-[var(--ring)]">
        <textarea
          value={draft}
          aria-label="Message the AI assistant"
          onChange={(e) => {
            onDraftChange(e.target.value)
            setSlashDismissed(false)
              setSlashIndex(0)
          }}
          onKeyDown={(e) => {
            if (slashMatches.length > 0) {
              if (e.key === "ArrowDown") {
                e.preventDefault()
                setSlashIndex((i) => (i + 1) % slashMatches.length)
                return
              }
              if (e.key === "ArrowUp") {
                e.preventDefault()
                setSlashIndex((i) => (i - 1 + slashMatches.length) % slashMatches.length)
                return
              }
              if (e.key === "Tab" || e.key === "Enter") {
                e.preventDefault()
                onCommand(slashMatches[slashIndex])
                return
              }
              if (e.key === "Escape") {
                e.preventDefault()
                setSlashDismissed(true)
                return
              }
            }
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault()
              onSend()
            }
          }}
          placeholder="Ask about your fleet, or type / for commands… (Shift+Enter for a new line)"
          rows={1}
          className="max-h-32 flex-1 resize-none bg-transparent py-1.5 text-sm outline-none"
        />
        {answering ? (
          <Button variant="secondary" className="shrink-0" size="icon" onClick={onStop} data-tip="Stop generating" aria-label="Stop generating">
            <Square className="h-3.5 w-3.5" />
          </Button>
        ) : (
          <Button
            className="shrink-0"
            size="icon"
            onClick={onSend}
            disabled={!draft.trim() || busy}
            data-tip={busy ? "Another conversation is still answering" : "Send"}
            aria-label="Send message"
          >
            <Send className="h-3.5 w-3.5" />
          </Button>
        )}
      </div>
    </div>
  )
}
