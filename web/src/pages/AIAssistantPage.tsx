import { useQuery } from "@tanstack/react-query"
import {
  Activity,
  ArrowDown,
  Bot,
  BrainCircuit,
  History,
  MessageSquarePlus,
  Sparkles,
} from "lucide-react"
import { useEffect, useMemo, useRef, useState } from "react"
import { useNavigate } from "react-router-dom"
import { ActivityPanel } from "@/components/ai/ActivityPanel"
import { ChatComposer } from "@/components/ai/ChatComposer"
import { ChatMessage } from "@/components/ai/ChatMessage"
import { HELP_TEXT, type SlashCommand, SUGGESTIONS } from "@/components/ai/commands"
import { ConversationPanel } from "@/components/ai/ConversationPanel"
import { newId, useChatCompletion } from "@/components/ai/useChatCompletion"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { EmptyState } from "@/components/ui/empty-state"
import { ErrorState } from "@/components/ui/error-state"
import { PageHeader } from "@/components/ui/page-header"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Switch } from "@/components/ui/switch"
import { api, type UsableAIProvider } from "@/lib/api"
import { isAllowed, useAuth } from "@/lib/auth"
import { type DisplayMessage, type ReasoningEffort, useAIConversations } from "@/lib/useAIConversations"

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

const READ_ONLY_KEY = "pvecenter:ai-read-only"

export function AIAssistantPage() {
  const { user } = useAuth()
  const navigate = useNavigate()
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

  const { conversations, active, activeId, setActiveId, createConversation, deleteConversations, updateConversation, setMessages } =
    useAIConversations(defaultModelId)
  // The model picker needs somewhere to live before any conversation exists
  // yet (fresh page load, no chat started) — otherwise onValueChange had
  // nothing to update and picking a model silently did nothing until the
  // first message created a conversation (which then reset to the default).
  const [pendingModelId, setPendingModelId] = useState(defaultModelId)
  // Same story as pendingModelId, for the reasoning-effort picker.
  const [pendingReasoningEffort, setPendingReasoningEffort] = useState<ReasoningEffort>("")

  const [input, setInput] = useState("")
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
  const chat = useChatCompletion(setMessages)
  const { streaming, streamingText, streamingReasoning, toolActivity, approval } = chat
  const scrollRef = useRef<HTMLDivElement>(null)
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
  const modelId = active?.modelId || pendingModelId || defaultModelId
  const reasoningEffort: ReasoningEffort = active?.reasoningEffort ?? pendingReasoningEffort
  const selectedModel = flatModels.find((m) => m.modelRowId === modelId)
  const committedMessages = active?.messages ?? []
  // Gated on streamingConvId matching activeId, not just `streaming` — the
  // completion itself is global (only one runs at a time), but its live
  // bubble must only appear in the transcript it actually belongs to.
  const isStreamingHere = streaming && chat.streamingConvId === activeId
  const displayMessages: (DisplayMessage & { streaming?: boolean })[] = isStreamingHere
    ? [...committedMessages, { id: "__streaming__", role: "assistant", content: streamingText ?? "", reasoning: streamingReasoning ?? undefined, streaming: true }]
    : committedMessages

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

  function handleScroll() {
    const el = scrollRef.current
    if (!el) return
    const near = el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_THRESHOLD
    stickToBottomRef.current = near
    setAtBottom(near)
    if (near) setNewBelow(false)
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
    await chat.run(convId, history, modelId, reasoningEffort, readOnly)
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

  async function regenerate() {
    if (!active || streaming) return
    const lastUserIdx = [...committedMessages].reverse().findIndex((m) => m.role === "user")
    if (lastUserIdx === -1) return
    const cutoff = committedMessages.length - lastUserIdx
    const history = committedMessages.slice(0, cutoff)
    follow()
    setMessages(active.id, history)
    await chat.run(active.id, history, modelId, reasoningEffort, readOnly)
  }

  const lastMessageIsAssistant = committedMessages.at(-1)?.role === "assistant"

  if (providersQuery.isError) {
    return (
      <div className="space-y-4">
        <PageHeader title="AI Assistant" description="Specialized for Proxmox VE fleet management through PVECenter." icon={Sparkles} />
        <ErrorState title="Couldn't load AI providers" onRetry={providersQuery.refetch} />
      </div>
    )
  }

  if (providersQuery.isLoading) {
    return (
      <div className="space-y-4" aria-busy>
        <PageHeader title="AI Assistant" description="Specialized for Proxmox VE fleet management through PVECenter." icon={Sparkles} />
        <Skeleton className="h-96 w-full" />
      </div>
    )
  }

  if (flatModels.length === 0) {
    return (
      <div className="space-y-4">
        <PageHeader title="AI Assistant" description="Specialized for Proxmox VE fleet management through PVECenter." icon={Sparkles} />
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
        {/* Desktop only; phones reach the same panel through the History
            button in the chat's header. */}
        <div className="hidden w-60 shrink-0 flex-col gap-2 lg:flex">
          <ConversationPanel
            conversations={conversations}
            activeId={activeId}
            onNew={() => createConversation(modelId, reasoningEffort)}
            onSelect={setActiveId}
            onDelete={deleteConversations}
            listClassName="flex-1"
          />
        </div>
        <Dialog open={historyOpen} onOpenChange={setHistoryOpen}>
          <DialogContent className="max-w-sm">
            <DialogHeader>
              <DialogTitle>Conversations</DialogTitle>
              <DialogDescription>Stored in this browser only — they don&apos;t sync to other devices or accounts.</DialogDescription>
            </DialogHeader>
            <ConversationPanel
              conversations={conversations}
              activeId={activeId}
              onNew={() => { createConversation(modelId, reasoningEffort); setHistoryOpen(false) }}
              onSelect={(id) => { setActiveId(id); setHistoryOpen(false) }}
              onDelete={deleteConversations}
              listClassName="max-h-[60vh]"
            />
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
              {isAllowed(user, "operator") && (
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
                  <ChatMessage
                    key={m.id}
                    message={m}
                    live={{ reasoning: streamingReasoning, toolActivity, approval, onApprovalAnswered: chat.clearApproval }}
                    onRegenerate={i === displayMessages.length - 1 && lastMessageIsAssistant && !streaming ? () => void regenerate() : undefined}
                  />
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

          <ChatComposer
            answering={isStreamingHere}
            busy={streaming}
            draft={input}
            onDraftChange={setInput}
            onSend={() => void send()}
            onCommand={runSlashCommand}
            onStop={chat.stop}
          />
        </Card>
      </div>
    </div>
  )
}
