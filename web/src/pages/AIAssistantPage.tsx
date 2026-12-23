import { useQuery } from "@tanstack/react-query"
import {
  Activity,
  AlertTriangle,
  ArrowDown,
  Bot,
  BrainCircuit,
  History,
  ListChecks,
  MessageSquarePlus,
  RotateCcw,
  Send,
  Sparkles,
  Square,
  Terminal,
  User as UserIcon,
  X,
} from "lucide-react"
import { useEffect, useMemo, useRef, useState } from "react"
import { useNavigate } from "react-router-dom"
import { toast } from "sonner"
import { ActivityPanel } from "@/components/ai/ActivityPanel"
import { type ToolActivity, type ToolApproval, formatTimestamp, formatUsage, parseSSELine } from "@/components/ai/chatStream"
import { HELP_TEXT, SLASH_COMMANDS, type SlashCommand, SUGGESTIONS } from "@/components/ai/commands"
import { ConversationList, SelectionBar } from "@/components/ai/ConversationList"
import { Markdown } from "@/components/ai/Markdown"
import { CopyMessageButton, ThinkingBlock, ThinkingDots, ToolCallPill } from "@/components/ai/MessageParts"
import { ToolApprovalCard } from "@/components/ai/ToolApprovalCard"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { useConfirm } from "@/components/ui/confirm-dialog"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { EmptyState } from "@/components/ui/empty-state"
import { ErrorState } from "@/components/ui/error-state"
import { PageHeader } from "@/components/ui/page-header"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Switch } from "@/components/ui/switch"
import { api, notifyUnauthorized, type UsableAIProvider } from "@/lib/api"
import { useAuth } from "@/lib/auth"
import { type DisplayMessage, type MessageUsage, type ReasoningEffort, type ToolCallEntry, useAIConversations } from "@/lib/useAIConversations"
import { cn } from "@/lib/utils"
import { copyText } from "@/lib/clipboard"

function newId() {
  return Math.random().toString(36).slice(2)
}

/** One flattened, selectable entry combining a provider and one of its
 * models — the Select shows "Provider · Model label" and stores the model
 * row's ID, which is all /ai/chat needs (it resolves the provider via FK). */
interface FlatModel {
  modelRowId: string
  providerName: string
  label: string
  isDefault: boolean
}

function flattenModels(providers: UsableAIProvider[]): FlatModel[] {
  return providers.flatMap((p) => p.models.map((m) => ({ modelRowId: m.id, providerName: p.providerName, label: m.label, isDefault: m.isDefault })))
}

const READ_ONLY_KEY = "ferrum:ai-read-only"

export function AIAssistantPage() {
  const { user } = useAuth()
  const navigate = useNavigate()
  const confirm = useConfirm()
  const [activityOpen, setActivityOpen] = useState(false)
  const [historyOpen, setHistoryOpen] = useState(false)

  const providersQuery = useQuery({
    queryKey: ["ai", "providers"],
    queryFn: () => api.get<UsableAIProvider[]>("/ai/providers"),
  })
  // Memo inputs must be referentially stable: react-query's structural
  // sharing keeps `data` the same object between renders, whereas a
  // `data ?? []` fallback allocates a fresh array every render and would
  // defeat the memo.
  const flatModels = useMemo(() => flattenModels(providersQuery.data ?? []), [providersQuery.data])
  const defaultModelId = flatModels.find((m) => m.isDefault)?.modelRowId ?? flatModels[0]?.modelRowId ?? ""

  const { conversations, active, activeId, setActiveId, createConversation, deleteConversation, deleteConversations, updateConversation, setMessages } =
    useAIConversations(defaultModelId)
  // The model picker needs somewhere to live before any conversation exists
  // yet (fresh page load, no chat started) — otherwise onValueChange had
  // nothing to update and picking a model silently did nothing until the
  // first message created a conversation (which then reset to the default).
  const [pendingModelId, setPendingModelId] = useState(defaultModelId)
  // Same story as pendingModelId, for the reasoning-effort picker.
  const [pendingReasoningEffort, setPendingReasoningEffort] = useState<ReasoningEffort>("")

  const [input, setInput] = useState("")
  // Escape dismisses the slash-command popup without wiping what was typed —
  // it also lets someone send a literal message that starts with "/".
  const [slashDismissed, setSlashDismissed] = useState(false)
  const [streamingText, setStreamingText] = useState<string | null>(null)
  const [streamingReasoning, setStreamingReasoning] = useState<string | null>(null)
  const [toolActivity, setToolActivity] = useState<ToolActivity[]>([])
  const [approval, setApproval] = useState<ToolApproval | null>(null)
  // Remembered per browser: someone who only ever wants answers shouldn't
  // have to say so each time.
  const [readOnly, setReadOnly] = useState(() => {
    try {
      return localStorage.getItem(READ_ONLY_KEY) === "1"
    } catch {
      return false
    }
  })
  function toggleReadOnly(next: boolean) {
    setReadOnly(next)
    try {
      localStorage.setItem(READ_ONLY_KEY, next ? "1" : "0")
    } catch {
      // storage blocked — the choice still applies to this visit
    }
  }
  const [streaming, setStreaming] = useState(false)
  // Which conversation the in-flight completion belongs to — only one
  // completion can run at a time app-wide (see send/regenerate's `streaming`
  // guard), but switching conversations mid-stream must not let the live
  // bubble (or its tokens, once they land) render under whatever
  // conversation happens to be active when they arrive.
  const [streamingConvId, setStreamingConvId] = useState<string | null>(null)
  const [slashIndex, setSlashIndex] = useState(0)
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
      deleteConversations([...selectedIds])
      exitSelectMode()
    }
  }
  const scrollRef = useRef<HTMLDivElement>(null)
  const abortRef = useRef<AbortController | null>(null)
  // ChatGPT/Claude-style "stick to bottom": auto-follow new tokens only
  // while the reader is already at (or near) the bottom. Scroll away to
  // reread something mid-stream and it stays put instead of yanking back
  // down on every token; send a new message and it resumes following.
  //
  // The ref is what the per-token follow effect reads (it has to be current
  // synchronously, before the next render); the state mirrors it purely so
  // the "Jump to latest" affordance can render.
  const stickToBottomRef = useRef(true)
  const [atBottom, setAtBottom] = useState(true)
  const [newBelow, setNewBelow] = useState(false)
  // A fast/local provider can emit dozens of SSE lines per second — pushing
  // each straight into state meant a React re-render (and the auto-follow
  // effect's forced scrollTop write) on every single token, which starved
  // the browser of idle time to process the user's own scroll-wheel input
  // and made "scroll up mid-response" feel frozen. Coalesced to at most one
  // flush per animation frame instead.
  const flushRafRef = useRef<number | null>(null)

  const modelId = active?.modelId || pendingModelId || defaultModelId
  const reasoningEffort: ReasoningEffort = active?.reasoningEffort ?? pendingReasoningEffort
  const selectedModel = flatModels.find((m) => m.modelRowId === modelId)
  const committedMessages = active?.messages ?? []
  // Gated on streamingConvId matching activeId, not just `streaming` — the
  // completion itself is global (only one runs at a time), but its live
  // bubble must only appear in the transcript it actually belongs to.
  const isStreamingHere = streaming && streamingConvId === activeId
  const displayMessages: (DisplayMessage & { streaming?: boolean })[] = isStreamingHere
    ? [...committedMessages, { id: "__streaming__", role: "assistant", content: streamingText ?? "", reasoning: streamingReasoning ?? undefined, streaming: true }]
    : committedMessages

  const slashMatches = useMemo(() => {
    if (slashDismissed || !input.startsWith("/") || input.includes(" ") || input.includes("\n")) return []
    return SLASH_COMMANDS.filter((c) => c.cmd.startsWith(input.toLowerCase()))
  }, [input, slashDismissed])

  useEffect(() => setSlashIndex(0), [slashMatches.length])

  // Anything within this many pixels of the bottom still counts as "at the
  // bottom": sub-pixel rounding, an image or code block that just changed
  // height, and a fast scroll's inertia all land a little short of an exact
  // match, and none of them mean the reader has taken the viewport over.
  const BOTTOM_THRESHOLD = 120

  /** Return to the latest content and hand scrolling back to auto-follow. */
  function follow(behavior: ScrollBehavior = "auto") {
    const el = scrollRef.current
    stickToBottomRef.current = true
    setAtBottom(true)
    setNewBelow(false)
    el?.scrollTo({ top: el.scrollHeight, behavior })
  }

  // Switching conversations should land at that conversation's latest
  // message immediately, not smooth-scroll from wherever the previous one
  // happened to be — and resume auto-follow for it. The rAF re-run is
  // because the incoming messages have not been laid out on this tick, so
  // scrollHeight is still the outgoing conversation's.
  useEffect(() => {
    follow()
    const raf = requestAnimationFrame(() => follow())
    return () => cancelAnimationFrame(raf)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeId])

  // Auto-follow. Assigning scrollTop, rather than starting a smooth scrollTo
  // per token, is what keeps this incremental: each render the content grew
  // a little and the viewport moves by that same little amount, instead of
  // restarting an animation towards a target that has already moved again.
  // While the reader is detached this touches nothing — the growing content
  // only raises the "there is more below" flag.
  useEffect(() => {
    const el = scrollRef.current
    if (!el) return
    if (stickToBottomRef.current) el.scrollTop = el.scrollHeight
    else setNewBelow(true)
    // Live-stream deps only count when the stream belongs to this transcript;
    // another conversation's tokens must not raise "new messages below" here.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [displayMessages.length, isStreamingHere && streamingText, isStreamingHere && streamingReasoning, isStreamingHere && toolActivity.length, isStreamingHere && approval])

  // Leaving the page mid-stream must abort the in-flight chat request — the
  // SSE reader would otherwise keep pulling tokens for a page that no longer
  // exists. Aborting lands in the same AbortError path as the Stop button
  // (see runCompletion's catch), so the finally block still runs its usual
  // cleanup and partial-commit handling.
  useEffect(
    () => () => {
      abortRef.current?.abort()
    },
    [],
  )

  function handleScroll() {
    const el = scrollRef.current
    if (!el) return
    const near = el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_THRESHOLD
    stickToBottomRef.current = near
    setAtBottom(near)
    if (near) setNewBelow(false)
  }

  async function runCompletion(convId: string, history: DisplayMessage[], useModelId: string, useReasoningEffort: ReasoningEffort) {
    setStreaming(true)
    setStreamingConvId(convId)
    setStreamingText("")
    setStreamingReasoning(null)
    setToolActivity([])
    const controller = new AbortController()
    abortRef.current = controller
    let assistantText = ""
    let reasoningText = ""
    let usage: MessageUsage | undefined
    let midStreamError: string | null = null
    let aborted = false
    // Mirrors the toolActivity state updates below, but as a plain array so
    // the finished tool calls can be attached to the committed message —
    // toolActivity itself is cleared once streaming ends (it's "what's
    // happening right now"), so without this the evidence for an answer
    // would vanish the moment the response finished.
    const toolLog: ToolCallEntry[] = []

    function scheduleFlush() {
      if (flushRafRef.current != null) return
      flushRafRef.current = requestAnimationFrame(() => {
        flushRafRef.current = null
        setStreamingText(assistantText)
        if (reasoningText) setStreamingReasoning(reasoningText)
      })
    }

    try {
      const res = await fetch("/api/v1/ai/chat", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        signal: controller.signal,
        body: JSON.stringify({
          modelId: useModelId || undefined,
          reasoningEffort: useReasoningEffort || undefined,
          readOnly: readOnly || undefined,
          messages: history.map(({ role, content }) => ({ role, content })),
        }),
      })
      if (!res.ok || !res.body) {
        // Raw fetch() bypasses lib/api's request(), so 401s need routing
        // through the same handler it uses — an expired session should land
        // on the login page, not surface as a chat error bubble.
        if (res.status === 401) notifyUnauthorized()
        const data = await res.json().catch(() => undefined)
        throw new Error(data?.error ?? `Request failed (${res.status})`)
      }

      const reader = res.body.getReader()
      const decoder = new TextDecoder()
      let buffer = ""
      for (;;) {
        const { done, value } = await reader.read()
        if (done) break
        buffer += decoder.decode(value, { stream: true })
        const lines = buffer.split("\n")
        buffer = lines.pop() ?? ""
        for (const line of lines) {
          const evt = parseSSELine(line)
          if (evt.delta) {
            assistantText += evt.delta
            scheduleFlush()
          } else if (evt.reasoning) {
            reasoningText += evt.reasoning
            scheduleFlush()
          } else if (evt.toolCall) {
            const { id, name, args } = evt.toolCall
            setToolActivity((prev) => [...prev, { id, name, args, status: "running" }])
            toolLog.push({ id, name, args, ok: true })
          } else if (evt.approval) {
            setApproval(evt.approval)
          } else if (evt.toolResult) {
            setApproval(null)
            const { id, name, ok, result } = evt.toolResult
            // Prefer matching by the provider's own tool_call_id — falling
            // back to "most recent running call with this name" only when
            // the provider didn't echo one back. Name-only matching can
            // attach a result to the wrong pill when the model calls the
            // same tool twice in parallel before either result arrives.
            setToolActivity((prev) => {
              const idx = id
                ? prev.findIndex((t) => t.id === id)
                : (() => {
                  // Search newest-first, then map back to a real index.
                  const fromEnd = [...prev].reverse().findIndex((t) => t.name === name && t.status === "running")
                  return fromEnd === -1 ? -1 : prev.length - 1 - fromEnd
                })()
              if (idx === -1) return prev
              const next = [...prev]
              next[idx] = { ...next[idx], status: ok ? "ok" : "error", result }
              return next
            })
            let logIdx = id ? toolLog.findIndex((t) => t.id === id) : -1
            if (logIdx === -1 && !id) {
              const fromEnd = [...toolLog].reverse().findIndex((t) => t.name === name && t.result === undefined)
              logIdx = fromEnd === -1 ? -1 : toolLog.length - 1 - fromEnd
            }
            if (logIdx !== -1) {
              toolLog[logIdx] = { ...toolLog[logIdx], ok, result }
            }
          } else if (evt.usage) {
            usage = evt.usage
          } else if (evt.error) {
            midStreamError = evt.error
          }
        }
      }
      if (midStreamError) throw new Error(midStreamError)
    } catch (err) {
      if (err instanceof Error && err.name === "AbortError") {
        aborted = true
      } else {
        const message = err instanceof Error ? err.message : "The AI provider didn't respond"
        midStreamError = midStreamError ?? message
        // Still toast — a transient failure with a real answer already on
        // screen elsewhere in the transcript is easy to miss as an inline
        // bubble alone, so both together beats picking one.
        toast.error(message)
      }
    } finally {
      if (flushRafRef.current != null) {
        cancelAnimationFrame(flushRafRef.current)
        flushRafRef.current = null
      }
      setStreaming(false)
      setStreamingConvId(null)
      setStreamingText(null)
      setStreamingReasoning(null)
      setToolActivity([])
      setApproval(null)
      abortRef.current = null
      // Commit whatever came back — including a partial answer if the user
      // hit Stop midway, same as every mainstream chat product. Tool calls
      // are attached even when there's no final text yet (e.g. aborted
      // mid-loop) so the evidence of what was checked isn't lost. An error
      // (not a plain user-initiated Stop) is kept on the message itself so
      // it stays visible in the transcript, not just a toast that's gone in
      // a few seconds.
      if (assistantText || toolLog.length > 0 || (midStreamError && !aborted)) {
        setMessages(convId, [
          ...history,
          {
            id: newId(),
            role: "assistant",
            content: assistantText,
            reasoning: reasoningText || undefined,
            toolCalls: toolLog.length > 0 ? toolLog : undefined,
            error: !aborted ? (midStreamError ?? undefined) : undefined,
            createdAt: new Date().toISOString(),
            usage,
          },
        ])
      }
    }
  }

  async function send(overrideText?: string) {
    const text = (overrideText ?? input).trim()
    if (!text || streaming) return
    setInput("")
    follow()

    const convId = activeId ?? createConversation(modelId, reasoningEffort)
    const userMsg: DisplayMessage = { id: newId(), role: "user", content: text, createdAt: new Date().toISOString() }
    const history = [...committedMessages, userMsg]
    setMessages(convId, history)
    // Park the message just sent near the top of the viewport so the answer
    // has room to render beneath it instead of both hugging the bottom edge.
    // A thread too short to scroll that far simply stays bottom-anchored,
    // which is the right result there anyway.
    requestAnimationFrame(() =>
      scrollRef.current?.querySelector(`[data-mid="${userMsg.id}"]`)?.scrollIntoView({ block: "start" }),
    )
    await runCompletion(convId, history, modelId, reasoningEffort)
  }

  function runSlashCommand(command: SlashCommand) {
    setInput("")
    follow()
    if (!command.prompt) {
      // Purely local — answer immediately without involving the provider.
      const convId = activeId ?? createConversation(modelId, reasoningEffort)
      const userMsg: DisplayMessage = { id: newId(), role: "user", content: command.cmd }
      const helpMsg: DisplayMessage = { id: newId(), role: "assistant", content: HELP_TEXT }
      setMessages(convId, [...committedMessages, userMsg, helpMsg])
      return
    }
    send(command.prompt)
  }

  function stop() {
    abortRef.current?.abort()
  }

  async function regenerate() {
    if (!active || streaming) return
    const lastUserIdx = [...committedMessages].reverse().findIndex((m) => m.role === "user")
    if (lastUserIdx === -1) return
    const cutoff = committedMessages.length - lastUserIdx
    const history = committedMessages.slice(0, cutoff)
    follow()
    setMessages(active.id, history)
    await runCompletion(active.id, history, modelId, reasoningEffort)
  }

  async function handleDelete(id: string, title: string) {
    if (await confirm({ title: `Delete "${title}"?`, description: "This conversation is only stored in this browser and can't be recovered." })) {
      deleteConversation(id)
    }
  }

  function copyMessage(content: string) {
    void copyText(content).then((ok) => (ok ? toast.success("Copied to clipboard") : toast.error("Could not copy to clipboard")))
  }

  const lastMessageIsAssistant = committedMessages.at(-1)?.role === "assistant"

  if (providersQuery.isError) {
    return (
      <div className="space-y-4">
        <PageHeader title="AI Assistant" description="Specialized for Proxmox VE fleet management through Ferrum." icon={Sparkles} />
        <ErrorState title="Couldn't load AI providers" onRetry={providersQuery.refetch} />
      </div>
    )
  }

  if (providersQuery.isLoading) {
    return (
      <div className="space-y-4" aria-busy>
        <PageHeader title="AI Assistant" description="Specialized for Proxmox VE fleet management through Ferrum." icon={Sparkles} />
        <Skeleton className="h-96 w-full" />
      </div>
    )
  }

  if (flatModels.length === 0) {
    return (
      <div className="space-y-4">
        <PageHeader title="AI Assistant" description="Specialized for Proxmox VE fleet management through Ferrum." icon={Sparkles} />
        <EmptyState
          icon={Bot}
          title="No AI model configured"
          description={
            user?.isAdmin
              ? "Add an OpenAI-compatible provider and at least one model (OpenAI, Ollama, LM Studio, LocalAI, ...) in Settings to enable the assistant."
              : "Ask an admin to configure an AI provider and model in Settings to enable the assistant."
          }
          action={user?.isAdmin ? <Button onClick={() => navigate("/settings")}>Go to Settings</Button> : undefined}
        />
      </div>
    )
  }

  return (
    <div className="flex h-full flex-col space-y-4">
      <PageHeader
        title="AI Assistant"
        description="Specialized for Proxmox VE fleet management — not a general-purpose chatbot."
        icon={Sparkles}
        actions={
          <Button size="sm" variant="secondary" onClick={() => setActivityOpen(true)}>
            <Activity className="h-3.5 w-3.5" /> Activity
          </Button>
        }
      />
      <ActivityPanel open={activityOpen} onOpenChange={setActivityOpen} />

      <div className="flex min-h-0 flex-1 gap-4 overflow-hidden">
        {/* Conversation history sidebar — desktop only; mobile reaches the
            same list through the History button in the chat panel's header. */}
        <div className="hidden w-60 shrink-0 flex-col gap-2 lg:flex">
          <div className="flex items-center gap-1">
            <Button size="sm" variant="secondary" className="flex-1 justify-start" onClick={() => createConversation(modelId, reasoningEffort)}>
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
          <div className="flex-1 space-y-1 overflow-y-auto">
            <ConversationList
              conversations={conversations}
              activeId={activeId}
              onSelect={setActiveId}
              onDelete={handleDelete}
              selectMode={selectMode}
              selectedIds={selectedIds}
              onToggleSelect={toggleSelected}
            />
          </div>
        </div>

        {/* Mobile conversation history — the sidebar above is hidden below
            lg, so this is the only way to switch or delete a conversation
            on a narrow viewport. */}
        <Dialog open={historyOpen} onOpenChange={(open) => { setHistoryOpen(open); if (!open) exitSelectMode() }}>
          <DialogContent className="max-w-sm">
            <DialogHeader>
              <DialogTitle>Conversations</DialogTitle>
              <DialogDescription>Stored in this browser only — they don&apos;t sync to other devices or accounts.</DialogDescription>
            </DialogHeader>
            <div className="flex items-center gap-1">
              <Button size="sm" variant="secondary" className="flex-1 justify-start" onClick={() => { createConversation(modelId, reasoningEffort); setHistoryOpen(false) }}>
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
            <div className="max-h-[60vh] space-y-1 overflow-y-auto">
              <ConversationList
                conversations={conversations}
                activeId={activeId}
                onSelect={(id) => { setActiveId(id); setHistoryOpen(false) }}
                onDelete={handleDelete}
                selectMode={selectMode}
                selectedIds={selectedIds}
                onToggleSelect={toggleSelected}
              />
            </div>
          </DialogContent>
        </Dialog>

        {/* Chat panel */}
        <Card className="flex flex-1 flex-col overflow-hidden">
          <div className="flex items-center justify-between gap-2 border-b border-[var(--border)] bg-[var(--bg-elevated)]/60 px-4 py-2.5 backdrop-blur-sm">
            <Select
              value={modelId}
              onValueChange={(v) => (active ? updateConversation(active.id, { modelId: v }) : setPendingModelId(v))}
            >
              <SelectTrigger
                aria-label="AI model"
                className="w-auto max-w-[60%] min-w-0 gap-2 overflow-hidden sm:max-w-xs"
                data-tip={selectedModel ? `${selectedModel.providerName} · ${selectedModel.label}` : undefined}
              >
                <SelectValue className="min-w-0 flex-1 truncate text-left" />
              </SelectTrigger>
              <SelectContent>
                {flatModels.map((m) => (
                  <SelectItem key={m.modelRowId} value={m.modelRowId}>
                    <span className="block max-w-[16rem] truncate">{m.providerName} · {m.label}</span>
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <div className="flex shrink-0 items-center gap-2">
              {user?.isAdmin && (
                <label className="flex items-center gap-2 text-xs text-[var(--text-muted)]" data-tip={readOnly ? "The assistant can only look things up" : "The assistant can propose changes, and asks before each one"}>
                  Read-only
                  <Switch checked={readOnly} onCheckedChange={toggleReadOnly} aria-label="Read-only: the assistant can't change anything" />
                </label>
              )}
              <Select
                value={reasoningEffort || "off"}
                onValueChange={(v) => {
                  const val = (v === "off" ? "" : v) as ReasoningEffort
                  if (active) updateConversation(active.id, { reasoningEffort: val })
                  else setPendingReasoningEffort(val)
                }}
              >
                <SelectTrigger
                  aria-label="Reasoning effort"
                  className="hidden w-auto gap-1.5 sm:flex"
                  data-tip="Reasoning effort — passed through as the OpenAI-compatible `reasoning_effort` field; ignored by providers/models that don't support it. When on, the model's reasoning is always shown inline as it thinks."
                >
                  {/* SelectTrigger's own wrapper span isn't a flex container,
                      and Tailwind's preflight makes <svg> block-level by
                      default — without wrapping these two in their own flex
                      row, the icon rendered on its own line above the text
                      instead of beside it. */}
                  <span className="flex min-w-0 items-center gap-1.5">
                    <BrainCircuit className="h-3.5 w-3.5 shrink-0 opacity-60" />
                    <SelectValue />
                  </span>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="off">Reasoning off</SelectItem>
                  <SelectItem value="minimal">Minimal reasoning</SelectItem>
                  <SelectItem value="low">Low reasoning</SelectItem>
                  <SelectItem value="medium">Medium reasoning</SelectItem>
                  <SelectItem value="high">High reasoning</SelectItem>
                </SelectContent>
              </Select>
              <Button size="sm" variant="ghost" className="lg:hidden" onClick={() => setHistoryOpen(true)}>
                <History className="h-3.5 w-3.5" /> History
              </Button>
              <Button size="sm" variant="ghost" className="lg:hidden" onClick={() => createConversation(modelId, reasoningEffort)}>
                <MessageSquarePlus className="h-3.5 w-3.5" /> New
              </Button>
            </div>
          </div>

          {/* Slim top-of-panel progress bar — a lighter-weight "something is
              happening" cue than the per-message ThinkingDots/spinners alone,
              visible even while scrolled away from the bottom of a long reply. */}
          <div className="relative h-0.5 shrink-0 overflow-hidden bg-transparent">
            {isStreamingHere && (
              <div className="absolute inset-0 bg-[var(--bg-muted)]">
                <div className="absolute inset-0 -translate-x-full animate-shimmer bg-gradient-to-r from-transparent via-brand-500 to-transparent" />
              </div>
            )}
          </div>

          <CardContent className="relative flex-1 overflow-hidden p-0">
            <div ref={scrollRef} onScroll={handleScroll} className="h-full space-y-5 overflow-y-auto p-4">
              {displayMessages.length === 0 ? (
                <div className="flex h-full animate-in flex-col items-center justify-center gap-4 fade-in text-center duration-500">
                  <div className="flex h-12 w-12 items-center justify-center rounded-md bg-gradient-to-br from-brand-500/20 to-brand-600/5 text-brand-500 shadow-sm ring-1 ring-[var(--border)]">
                    <Sparkles className="h-6 w-6" />
                  </div>
                  <p className="max-w-sm text-sm text-[var(--text-muted)]">
                    Ask about your Proxmox fleet — nodes, guests, storage, alerts, backups. Type <code className="rounded-sm bg-[var(--bg-muted)] px-1 py-0.5 text-xs">/</code> for quick commands.
                  </p>
                  <div className="flex max-w-md flex-wrap justify-center gap-1.5">
                    {SUGGESTIONS.map((s) => (
                      <button
                        key={s}
                        type="button"
                        onClick={() => setInput(s)}
                        className="rounded-md border border-[var(--border)] bg-[var(--bg-surface)] px-3.5 py-1.5 text-xs text-[var(--text-muted)] shadow-sm transition-all hover:-translate-y-0.5 hover:border-brand-500/50 hover:text-[var(--text)] hover:shadow-md"
                      >
                        {s}
                      </button>
                    ))}
                  </div>
                </div>
              ) : (
                displayMessages.map((m, i) => (
                  <div
                    key={m.id}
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
                      {(m.streaming ? streamingReasoning : m.reasoning) && (
                        <ThinkingBlock text={(m.streaming ? streamingReasoning : m.reasoning) ?? ""} active={!!m.streaming && !m.content} />
                      )}
                      {/* Live tool-call activity while this message is streaming, or —
                          once it's committed — the same evidence kept alongside it so
                          "what did it check" is never lost after the answer lands. */}
                      {m.streaming && toolActivity.length > 0 && (
                        <div className="mb-1.5 space-y-1">
                          {toolActivity.map((t, idx) => (
                            <ToolCallPill key={`${t.name}-${idx}`} name={t.name} status={t.status} args={t.args} result={t.result} />
                          ))}
                        </div>
                      )}
                      {m.streaming && approval && <ToolApprovalCard key={approval.approvalId} approval={approval} onAnswered={() => setApproval(null)} />}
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
                      {(m.role !== "assistant" || m.content || m.error || (m.streaming && toolActivity.length === 0 && !streamingReasoning)) && (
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
                            ) : m.streaming && toolActivity.length === 0 && !streamingReasoning ? (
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
                            {i === displayMessages.length - 1 && lastMessageIsAssistant && !streaming && (
                              <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={regenerate}>
                                <RotateCcw className="h-3 w-3" /> {m.error ? "Retry" : "Regenerate"}
                              </Button>
                            )}
                          </div>
                        </div>
                      )}
                    </div>
                  </div>
                ))
              )}
            </div>

            {/* Only once the reader has taken the viewport over. It both says
                "there is more below" and is the way back to auto-follow, so
                taking control is never a dead end. */}
            {!atBottom && displayMessages.length > 0 && (
              <button
                type="button"
                onClick={() => follow("smooth")}
                className="absolute bottom-3 left-1/2 flex -translate-x-1/2 items-center gap-1.5 border border-[var(--border)] bg-[var(--bg-elevated)] py-1.5 pr-3 pl-2.5 text-xs text-[var(--text-muted)] shadow-md transition-colors hover:border-[var(--border-strong)] hover:text-[var(--text)] focus-visible:ring-2 focus-visible:ring-[var(--ring)] focus-visible:outline-none"
              >
                <ArrowDown className="h-3.5 w-3.5" aria-hidden />
                {newBelow ? "New messages" : "Jump to latest"}
                {newBelow && <span className="h-1.5 w-1.5 bg-brand-500" aria-hidden />}
              </button>
            )}
          </CardContent>

          <div className="relative border-t border-[var(--border)] p-3">
            {slashMatches.length > 0 && (
              <div className="absolute inset-x-3 bottom-full mb-1.5 overflow-hidden rounded-md border border-[var(--border)] bg-[var(--bg-elevated)] shadow-lg">
                {slashMatches.map((c, idx) => (
                  <button
                    key={c.cmd}
                    type="button"
                    onMouseEnter={() => setSlashIndex(idx)}
                    onClick={() => runSlashCommand(c)}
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
                value={input}
                aria-label="Message the AI assistant"
                onChange={(e) => {
                  setInput(e.target.value)
                  setSlashDismissed(false)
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
                      runSlashCommand(slashMatches[slashIndex])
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
                    send()
                  }
                }}
                placeholder="Ask about your fleet, or type / for commands… (Shift+Enter for a new line)"
                rows={1}
                className="max-h-32 flex-1 resize-none bg-transparent py-1.5 text-sm outline-none"
              />
              {isStreamingHere ? (
                <Button variant="secondary" className="shrink-0" size="icon" onClick={stop} data-tip="Stop generating" aria-label="Stop generating">
                  <Square className="h-3.5 w-3.5" />
                </Button>
              ) : (
                <Button
                  className="shrink-0"
                  size="icon"
                  onClick={() => send()}
                  disabled={!input.trim() || streaming}
                  data-tip={streaming ? "Another conversation is still answering" : "Send"}
                  aria-label="Send message"
                >
                  <Send className="h-3.5 w-3.5" />
                </Button>
              )}
            </div>
          </div>
        </Card>
      </div>
    </div>
  )
}
