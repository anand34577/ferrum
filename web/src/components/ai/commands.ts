export interface SlashCommand {
  cmd: string
  label: string
  prompt?: string // omitted for purely-local commands like /help
}

export const SLASH_COMMANDS: SlashCommand[] = [
  { cmd: "/health", label: "Overall fleet health summary", prompt: "Give me an overall health summary of the fleet — anything that needs attention right now?" },
  { cmd: "/nodes", label: "Status of every node", prompt: "Show me the current status of every node across all connections — CPU, memory, and uptime." },
  { cmd: "/guests", label: "List all VMs and containers", prompt: "List all VMs and containers with their current status and which node they're on." },
  { cmd: "/alerts", label: "Active alerts", prompt: "What alerts are currently active, and how severe are they?" },
  { cmd: "/storage", label: "Storage usage", prompt: "Show storage usage across all storage pools." },
  { cmd: "/pools", label: "Resource pools", prompt: "List all resource pools and their members." },
  { cmd: "/help", label: "List available commands" },
]

export const SUGGESTIONS = [
  "What's the overall health of my fleet right now?",
  "List every VM and container that's currently stopped.",
  "Are there any active alerts I should know about?",
]

export const HELP_TEXT = `I'm specialized for **Proxmox VE / PVECenter fleet management** — nodes, guests, storage, alerts, backups, HA, and cluster configuration. I can look up your real infrastructure data using tools, and (for admins) make changes — always asking you first.

**Available commands:**
${SLASH_COMMANDS.filter((c) => c.prompt).map((c) => `- \`${c.cmd}\` — ${c.label}`).join("\n")}

Type a command, or just ask a question about your fleet in plain language.`
