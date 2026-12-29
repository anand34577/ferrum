import type { MessageUsage } from "@/lib/useAIConversations"

export interface ToolActivity {
  // The provider's tool_call_id when the SSE envelope carried one — undefined
  // for a provider/runtime that doesn't echo it back, in which case matching
  // falls back to name+status the way it always has.
  id?: string
  name: string
  status: "running" | "ok" | "error"
  args?: unknown
  result?: string
}

const TOOL_LABELS: Record<string, string> = {
  list_connections: "Checking connections",
  list_nodes: "Checking nodes",
  get_node_status: "Checking node status",
  list_guests: "Listing guests",
  get_guest_status: "Checking guest status",
  guest_power_action: "Running power action",
  list_alerts: "Checking alerts",
  cluster_status: "Checking cluster status",
  list_storage: "Checking storage",
  list_pools: "Checking pools",
}

export function toolLabel(name: string) {
  return TOOL_LABELS[name] ?? actionLabel(name)
}

/** "delete_guest" → "Delete guest" */
export function actionLabel(name: string) {
  const words = name.replace(/_/g, " ")
  return words.charAt(0).toUpperCase() + words.slice(1)
}

/** A change the assistant wants to make, waiting for the user's answer —
 * mirrors api.toolApproval (internal/api/ai_approval.go). */
export interface ToolApproval {
  approvalId: string
  id?: string
  name: string
  args?: Record<string, unknown>
  expiresInSeconds: number
}

/** Pretty-prints a raw JSON string for display, falling back to the raw
 * text if it doesn't parse (defensive only — the server always sends valid
 * JSON or omits the field entirely). */
export function formatJSON(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

/** Parses one server-sent event line: either an OpenAI-shaped content delta,
 * or one of PVECenter's own envelopes reporting tool-call progress / a mid-
 * stream error (see internal/api/ai_chat.go). */
export function parseSSELine(line: string): {
  delta?: string
  reasoning?: string
  toolCall?: { id?: string; name: string; args?: unknown }
  toolResult?: { id?: string; name: string; ok: boolean; result?: string }
  approval?: ToolApproval
  usage?: MessageUsage
  error?: string
  done?: boolean
} {
  if (!line.startsWith("data:")) return {}
  const payload = line.slice(5).trim()
  if (payload === "[DONE]") return { done: true }
  try {
    const parsed = JSON.parse(payload)
    if (parsed.pvecenter_error) return { error: parsed.pvecenter_error }
    if (typeof parsed.pvecenter_reasoning === "string") return { reasoning: parsed.pvecenter_reasoning }
    if (parsed.pvecenter_tool_call) return { toolCall: { id: parsed.pvecenter_tool_call.id, name: parsed.pvecenter_tool_call.name, args: parsed.pvecenter_tool_call.args } }
    if (parsed.pvecenter_tool_result)
      return { toolResult: { id: parsed.pvecenter_tool_result.id, name: parsed.pvecenter_tool_result.name, ok: !!parsed.pvecenter_tool_result.ok, result: parsed.pvecenter_tool_result.result } }
    if (parsed.pvecenter_tool_approval) return { approval: parsed.pvecenter_tool_approval }
    if (parsed.pvecenter_usage) return { usage: parsed.pvecenter_usage }
    return { delta: parsed.choices?.[0]?.delta?.content ?? undefined }
  } catch {
    return {}
  }
}

/** "128 tok · 42 tok/s" — the assistant-message metadata line's token half.
 * "~" prefix when the numbers are PVECenter's own estimate, not the provider's. */
export function formatUsage(u: MessageUsage): string {
  const prefix = u.estimated ? "~" : ""
  const parts = [`${prefix}${u.completionTokens} tok`]
  if (u.tokensPerSecond && u.tokensPerSecond > 0) parts.push(`${u.tokensPerSecond.toFixed(1)} tok/s`)
  return parts.join(" · ")
}

export function formatTimestamp(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ""
  return d.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" })
}
