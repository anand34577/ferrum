import { Trash2 } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import type { Conversation } from "@/lib/useAIConversations"
import { cn, formatRelativeTime } from "@/lib/utils"

/** Shown above the conversation list while multi-select is active — the
 * running count plus the one bulk action, so clearing out old chats doesn't
 * mean confirming and clicking the trash icon once per conversation. */
export function SelectionBar({ count, total, onSelectAll, onDelete }: { count: number; total: number; onSelectAll: () => void; onDelete: () => void }) {
  return (
    <div className="flex items-center justify-between gap-2 px-1 text-xs text-[var(--text-muted)]">
      <span>{count} selected</span>
      <div className="flex items-center gap-1">
        <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" disabled={count === total} onClick={onSelectAll}>
          Select all
        </Button>
        <Button size="sm" variant="destructive" className="h-6 px-2 text-xs" disabled={count === 0} onClick={onDelete}>
          <Trash2 className="h-3 w-3" /> Delete
        </Button>
      </div>
    </div>
  )
}

/** The conversation-switcher list — shared by the desktop sidebar and the
 * mobile History dialog so they can never drift into two implementations. */
export function ConversationList({
  conversations,
  activeId,
  onSelect,
  onDelete,
  selectMode = false,
  selectedIds,
  onToggleSelect,
}: {
  conversations: Conversation[]
  activeId: string | null
  onSelect: (id: string) => void
  onDelete: (id: string, title: string) => void
  selectMode?: boolean
  selectedIds?: Set<string>
  onToggleSelect?: (id: string) => void
}) {
  if (conversations.length === 0) {
    return <p className="px-2 py-4 text-center text-xs text-[var(--text-muted)]">No conversations yet</p>
  }
  return (
    <>
      {conversations.map((c) => (
        // A plain wrapper (not one big <button>) so the per-row delete control
        // can be a real, keyboard-focusable button instead of an SVG with an
        // onClick — and so no interactive element ends up nested inside another.
        <div
          key={c.id}
          className={cn(
            "group relative flex w-full items-center gap-1 rounded-lg text-sm transition-colors",
            c.id === activeId ? "bg-[var(--bg-muted)] text-[var(--text)]" : "text-[var(--text-muted)] hover:bg-[var(--bg-surface-hover)]",
          )}
        >
          {c.id === activeId && <span className="absolute top-1.5 bottom-1.5 left-0 w-[3px] rounded-full bg-brand-500" aria-hidden />}
          {selectMode && (
            <span className="pl-3.5">
              <Checkbox
                checked={selectedIds?.has(c.id) ?? false}
                aria-label={`Select ${c.title}`}
                onCheckedChange={() => onToggleSelect?.(c.id)}
              />
            </span>
          )}
          <button
            type="button"
            onClick={() => (selectMode ? onToggleSelect?.(c.id) : onSelect(c.id))}
            aria-current={c.id === activeId ? "true" : undefined}
            className="min-w-0 flex-1 rounded-lg py-2 pr-2.5 pl-3.5 text-left"
          >
            <span className="block truncate">{c.title}</span>
            <span className="block text-[10px] text-[var(--text-muted)]">{formatRelativeTime(c.updatedAt)}</span>
          </button>
          {!selectMode && (
            <Button
              size="icon-sm"
              variant="ghost"
              className="mr-1.5 opacity-0 transition-opacity group-hover:opacity-100 focus-visible:opacity-100 hover:bg-[color-mix(in_oklab,var(--status-error)_12%,transparent)] hover:text-[var(--status-error)]"
              aria-label={`Delete ${c.title}`}
              onClick={() => onDelete(c.id, c.title)}
            >
              <Trash2 className="h-3 w-3" />
            </Button>
          )}
        </div>
      ))}
    </>
  )
}
