import { ListChecks, MessageSquarePlus, X } from "lucide-react"
import { useState } from "react"
import { ConversationList, SelectionBar } from "@/components/ai/ConversationList"
import { Button } from "@/components/ui/button"
import { useConfirm } from "@/components/ui/confirm-dialog"
import type { Conversation } from "@/lib/useAIConversations"
import { cn } from "@/lib/utils"

/** Everything about picking, starting and deleting conversations — used by
 * the desktop sidebar and, in a dialog, on phones. */
export function ConversationPanel({
  conversations,
  activeId,
  onNew,
  onSelect,
  onDelete,
  listClassName,
}: {
  conversations: Conversation[]
  activeId: string | null
  onNew: () => void
  onSelect: (id: string) => void
  onDelete: (ids: string[]) => void
  listClassName?: string
}) {
  const confirm = useConfirm()
  const [selectMode, setSelectMode] = useState(false)
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set())

  function toggleSelected(id: string) {
    setSelectedIds((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  function exitSelectMode() {
    setSelectMode(false)
    setSelectedIds(new Set())
  }

  async function deleteSelected() {
    const n = selectedIds.size
    if (n === 0) return
    if (
      await confirm({
        title: `Delete ${n} conversation${n === 1 ? "" : "s"}?`,
        description: "These conversations are only stored in this browser and can't be recovered.",
      })
    ) {
      onDelete([...selectedIds])
      exitSelectMode()
    }
  }

  async function handleDelete(id: string, title: string) {
    if (await confirm({ title: `Delete "${title}"?`, description: "This conversation is only stored in this browser and can't be recovered." })) {
      onDelete([id])
    }
  }

  return (
    <>
      <div className="flex items-center gap-1">
        <Button size="sm" variant="secondary" className="flex-1 justify-start" onClick={onNew}>
          <MessageSquarePlus className="h-3.5 w-3.5" /> New chat
        </Button>
        {conversations.length > 0 && (
          <Button
            size="sm"
            variant="ghost"
            data-tip={selectMode ? "Cancel selection" : "Select conversations"}
            aria-label={selectMode ? "Cancel selection" : "Select conversations"}
            onClick={() => (selectMode ? exitSelectMode() : setSelectMode(true))}
          >
            {selectMode ? <X className="h-3.5 w-3.5" /> : <ListChecks className="h-3.5 w-3.5" />}
          </Button>
        )}
      </div>
      {selectMode && (
        <SelectionBar
          count={selectedIds.size}
          total={conversations.length}
          onSelectAll={() => setSelectedIds(new Set(conversations.map((c) => c.id)))}
          onDelete={deleteSelected}
        />
      )}
      <div className={cn("space-y-1 overflow-y-auto", listClassName)}>
        <ConversationList
          conversations={conversations}
          activeId={activeId}
          onSelect={onSelect}
          onDelete={handleDelete}
          selectMode={selectMode}
          selectedIds={selectedIds}
          onToggleSelect={toggleSelected}
        />
      </div>
    </>
  )
}
