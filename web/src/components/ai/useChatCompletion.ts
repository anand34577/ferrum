import { useEffect, useRef, useState } from "react"
import { toast } from "sonner"
import { parseSSELine, type ToolActivity, type ToolApproval } from "@/components/ai/chatStream"
import { notifyUnauthorized } from "@/lib/api"
import type { DisplayMessage, MessageUsage, ReasoningEffort, ToolCallEntry } from "@/lib/useAIConversations"

export function newId() {
  return Math.random().toString(36).slice(2)
}

/** Runs one AI completion at a time: posts the conversation, follows the
 * event stream, and hands the finished message to `commit`. What it returns
 * is the answer in progress, for the live bubble. */
export function useChatCompletion(commit: (convId: string, messages: DisplayMessage[]) => void) {
  const [streamingText, setStreamingText] = useState<string | null>(null)
  const [streamingReasoning, setStreamingReasoning] = useState<string | null>(null)
  const [toolActivity, setToolActivity] = useState<ToolActivity[]>([])
  const [approval, setApproval] = useState<ToolApproval | null>(null)
  const [streaming, setStreaming] = useState(false)
  // Which conversation the in-flight completion belongs to — only one
  // completion can run at a time app-wide (see send/regenerate's `streaming`
  // guard), but switching conversations mid-stream must not let the live
  // bubble (or its tokens, once they land) render under whatever
  // conversation happens to be active when they arrive.
  const [streamingConvId, setStreamingConvId] = useState<string | null>(null)
  const abortRef = useRef<AbortController | null>(null)
  // A fast/local provider can emit dozens of SSE lines per second — pushing
  // each straight into state meant a React re-render (and the auto-follow
  // effect's forced scrollTop write) on every single token, which starved
  // the browser of idle time to process the user's own scroll-wheel input
  // and made "scroll up mid-response" feel frozen. Coalesced to at most one
  // flush per animation frame instead.
  const flushRafRef = useRef<number | null>(null)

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

  async function run(convId: string, history: DisplayMessage[], useModelId: string, useReasoningEffort: ReasoningEffort, readOnly: boolean) {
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
        commit(convId, [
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

  function stop() {
    abortRef.current?.abort()
  }

  return { streaming, streamingConvId, streamingText, streamingReasoning, toolActivity, approval, clearApproval: () => setApproval(null), run, stop }
}
