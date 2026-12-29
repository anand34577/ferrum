import { useCallback, useRef, useState } from "react"
import { toast } from "sonner"
import type { AIChatMessage } from "@/lib/api"
import { useAuth } from "@/lib/auth"

/** One completed tool call, kept alongside the assistant message it belongs
 * to so the evidence for an answer (what was checked, and what it returned)
 * survives after streaming ends — not just visible transiently while the
 * response is still typing out. */
export interface ToolCallEntry {
  // The provider's tool_call_id, when the SSE stream carried one — used to
  // correlate a result back to its call without guessing by name+order.
  id?: string
  name: string
  ok: boolean
  args?: unknown
  result?: string
}

export interface DisplayMessage extends AIChatMessage {
  id: string
  toolCalls?: ToolCallEntry[]
  /** The model's chain-of-thought, kept separate from `content` so it can
   * render as a collapsible "Thinking" block instead of part of the answer —
   * see internal/api/ai_chat.go's `pvecenter_reasoning` SSE envelope. */
  reasoning?: string
  /** Set when the request failed mid-stream (see ai_chat.go's
   * `pvecenter_error`) — kept on the message itself, not just a toast, so the
   * failure stays visible in the transcript after the fact. */
  error?: string
  /** When this message was sent (user) or finished streaming (assistant) —
   * ISO timestamp, rendered under the bubble. */
  createdAt?: string
  /** Token/speed accounting for an assistant reply — see ai_chat.go's
   * `pvecenter_usage` SSE envelope. */
  usage?: MessageUsage
}

/** Token accounting for one request/response — mirrors api.usageInfo
 * (internal/api/ai_chat.go's `pvecenter_usage` SSE envelope). Real numbers when
 * the provider reports them (any OpenAI-compatible runtime honoring
 * stream_options.include_usage), a rough ~4-chars/token estimate otherwise. */
export interface MessageUsage {
  promptTokens: number
  completionTokens: number
  elapsedMs: number
  tokensPerSecond?: number
  estimated?: boolean
}

/** OpenAI's `reasoning_effort` request field (o-series/gpt-5-class reasoning
 * models) — "" means omit it and let the provider use its own default. */
export type ReasoningEffort = "" | "minimal" | "low" | "medium" | "high"

export interface Conversation {
  id: string
  title: string
  modelId: string // an ai_provider_models row id (see lib/api.ts AIModel)
  reasoningEffort?: ReasoningEffort
  messages: DisplayMessage[]
  updatedAt: string
}

// Per-user key: history (including tool results about the infrastructure)
// must not be shown to the next person who signs in on a shared browser.
const LEGACY_STORAGE_KEY = "pvecenter.ai-assistant.conversations.v1"
const storageKey = (userId: string) => `${LEGACY_STORAGE_KEY}.${userId}`
const MAX_CONVERSATIONS = 50
// A long-running chat (lots of tool-call evidence attached to each answer)
// keeps growing forever otherwise — cap what's persisted per conversation so
// the blob doesn't creep toward the localStorage quota. Only trims what's
// saved for next time, not the live conversation still on screen.
const MAX_MESSAGES_PER_CONVERSATION = 200

function newId() {
  return Math.random().toString(36).slice(2) + Date.now().toString(36)
}

function load(key: string): Conversation[] {
  try {
    // One-time migration of the old unscoped key to whoever opens the
    // assistant first after upgrading, then it's gone for everyone else.
    const legacy = localStorage.getItem(LEGACY_STORAGE_KEY)
    if (legacy !== null) {
      if (localStorage.getItem(key) === null) localStorage.setItem(key, legacy)
      localStorage.removeItem(LEGACY_STORAGE_KEY)
    }
    const raw = localStorage.getItem(key)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    return Array.isArray(parsed) ? parsed : []
  } catch {
    return []
  }
}

let warnedAboutSaveFailure = false

function save(key: string, conversations: Conversation[]) {
  try {
    const trimmed = conversations.slice(0, MAX_CONVERSATIONS).map((c) =>
      c.messages.length > MAX_MESSAGES_PER_CONVERSATION
        ? { ...c, messages: c.messages.slice(-MAX_MESSAGES_PER_CONVERSATION) }
        : c,
    )
    localStorage.setItem(key, JSON.stringify(trimmed))
  } catch {
    // Private browsing / storage quota — the chat still works for this tab,
    // it just won't survive a reload. Once per session is enough to tell the
    // user without spamming a toast on every message while it stays over quota.
    if (!warnedAboutSaveFailure) {
      warnedAboutSaveFailure = true
      toast.error("Chat history is too large to save — older messages may not persist after you reload.")
    }
  }
}

/** Derives a short title from the first user message — same idea every
 * chat product uses so a conversation is recognizable in a sidebar list
 * without the user having to name it. */
function titleFrom(text: string): string {
  const trimmed = text.trim().replace(/\s+/g, " ")
  return trimmed.length > 48 ? trimmed.slice(0, 48) + "…" : trimmed || "New chat"
}

/**
 * Multi-conversation chat history for the AI Assistant, persisted to
 * localStorage — per-browser, not synced across devices or visible to
 * Claude/PVECenter's backend. This mirrors how every mainstream chat UI keeps
 * scratch conversation history: convenient, but not the system of record
 * (there's nothing here an admin or another device needs to see).
 */
export function useAIConversations(defaultModelId: string) {
  const { user } = useAuth()
  const key = storageKey(user?.id ?? "anonymous")
  const [conversations, setConversationsState] = useState<Conversation[]>(() => load(key))
  const [activeId, setActiveId] = useState<string | null>(() => conversations[0]?.id ?? null)

  // Writes go through a ref and hit localStorage synchronously, not via an
  // effect: a stream that finishes (or is aborted) after the page unmounted
  // still persists its partial answer — a setState then would be dropped.
  const convRef = useRef(conversations)
  const setConversations = useCallback(
    (update: (prev: Conversation[]) => Conversation[]) => {
      convRef.current = update(convRef.current)
      save(key, convRef.current)
      setConversationsState(convRef.current)
    },
    [key],
  )

  const active = conversations.find((c) => c.id === activeId) ?? null

  const createConversation = useCallback(
    (modelId = defaultModelId, reasoningEffort: ReasoningEffort = "") => {
      const conv: Conversation = { id: newId(), title: "New chat", modelId, reasoningEffort, messages: [], updatedAt: new Date().toISOString() }
      setConversations((prev) => [conv, ...prev])
      setActiveId(conv.id)
      return conv.id
    },
    [defaultModelId, setConversations],
  )

  const deleteConversation = useCallback(
    (id: string) => {
      setConversations((prev) => {
        const remaining = prev.filter((c) => c.id !== id)
        // Falling back to the next most-recent chat (list is sorted that
        // way) matches every mainstream chat UI — dropping to a blank
        // "no conversation selected" screen when others still exist is
        // just extra clicks for no reason.
        setActiveId((cur) => (cur === id ? (remaining[0]?.id ?? null) : cur))
        return remaining
      })
    },
    [setConversations],
  )

  /** Bulk counterpart to deleteConversation — for the sidebar's multi-select
   * mode, so clearing out a batch of old chats doesn't mean confirming and
   * clicking the trash icon once per conversation. */
  const deleteConversations = useCallback((ids: string[]) => {
    const doomed = new Set(ids)
    setConversations((prev) => {
      const remaining = prev.filter((c) => !doomed.has(c.id))
      setActiveId((cur) => (cur && doomed.has(cur) ? (remaining[0]?.id ?? null) : cur))
      return remaining
    })
  }, [setConversations])

  const updateConversation = useCallback((id: string, patch: Partial<Pick<Conversation, "title" | "modelId" | "reasoningEffort" | "messages">>) => {
    setConversations((prev) =>
      prev
        .map((c) => (c.id === id ? { ...c, ...patch, updatedAt: new Date().toISOString() } : c))
        // Most-recently-updated first, like every chat product's sidebar.
        .sort((a, b) => (a.id === id ? -1 : b.id === id ? 1 : 0)),
    )
  }, [setConversations])

  const setMessages = useCallback(
    (id: string, messages: DisplayMessage[]) => {
      const firstUser = messages.find((m) => m.role === "user")
      const conv = convRef.current.find((c) => c.id === id)
      const title = conv && conv.title !== "New chat" ? conv.title : firstUser ? titleFrom(firstUser.content) : "New chat"
      updateConversation(id, { messages, title })
    },
    [updateConversation],
  )

  return { conversations, active, activeId, setActiveId, createConversation, deleteConversation, deleteConversations, updateConversation, setMessages }
}
