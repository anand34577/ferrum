import { type ClassValue, clsx } from "clsx"
import { twMerge } from "tailwind-merge"

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

const BYTE_UNITS = ["B", "KB", "MB", "GB", "TB", "PB"]

/** Which BYTE_UNITS index a value naturally falls into — the unit formatBytes
 * would pick on its own. Exposed so a chart axis can lock every tick to the
 * same unit (the axis's own max, not each tick's own magnitude) instead of
 * every tick picking its own — see formatBytesAtUnit. */
export function byteUnitIndex(bytes: number): number {
  if (!bytes) return 0
  return Math.min(BYTE_UNITS.length - 1, Math.max(0, Math.floor(Math.log(Math.abs(bytes)) / Math.log(1024))))
}

/** Up to 2 decimal places, trimmed when exact (18 GB, not 18.00 GB) — never
 * fewer than the precision the value actually needs, capped at 2. */
export function formatBytes(bytes: number): string {
  if (!bytes) return "0 B"
  const i = byteUnitIndex(bytes)
  return formatBytesAtUnit(bytes, i)
}

/** formatBytes, but forced to a specific unit (from byteUnitIndex) rather
 * than picking its own — so every tick on one chart axis reads in the same
 * unit as the axis's max value, instead of each tick switching units
 * independently (the "4.7 GB" next to "9.3 GB" next to "1.1 TB" problem). */
export function formatBytesAtUnit(bytes: number, unitIndex: number): string {
  const value = bytes / 1024 ** unitIndex
  // toFixed(2) then re-parse to drop trailing zeros (19.20 -> 19.2, 18.00 -> 18).
  return `${parseFloat(value.toFixed(2))} ${BYTE_UNITS[unitIndex]}`
}

/** Alert instance value/threshold as "value vs threshold" text. Every
 * user-defined rule (node_cpu, storage_usage, ...) is a 0-100 percent, but a
 * few built-in alerts reuse the same value/threshold columns for other
 * units — cert_expiry/connection_stale count days (lower is worse, not
 * higher), and storage_orphan_disk carries a raw byte size with no
 * meaningful threshold (always 0). Formatting every metric as a percentage
 * printed a disk's byte count as e.g. "67108864.0%". */
export function formatAlertValue(metric: string, value: number, threshold: number): string {
  if (metric === "node_offline") return "offline"
  if (metric === "backup_failed") return "failed"
  if (metric === "guest_stopped") return "stopped"
  if (metric === "cert_expiry" || metric === "connection_stale") {
    return `${value.toFixed(0)}d ≤ ${threshold.toFixed(0)}d`
  }
  if (metric === "storage_orphan_disk") {
    return formatBytes(value)
  }
  return `${value.toFixed(1)}% ≥ ${threshold.toFixed(1)}%`
}

/** What each alert metric is called on screen — user rules and built-in checks. */
export const ALERT_METRIC_LABELS: Record<string, string> = {
  node_cpu: "Node CPU",
  node_mem: "Node memory",
  node_disk: "Node disk",
  guest_cpu: "Guest CPU",
  guest_mem: "Guest memory",
  guest_stopped: "Guest stopped",
  storage_usage: "Storage usage",
  node_offline: "Node offline",
  backup_failed: "Backup failed",
  cert_expiry: "Certificate expiry",
  connection_stale: "Connection unreachable",
  storage_orphan_disk: "Orphaned volume",
}

export function formatUptime(seconds: number): string {
  if (!seconds) return "-"
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  if (days > 0) return `${days}d ${hours}h`
  if (hours > 0) return `${hours}h ${minutes}m`
  return `${minutes}m`
}

export function formatPercent(value: number): string {
  return `${Math.round(value * 100)}%`
}

/** Formats a bytes-per-second rate, e.g. 1.5 MB/s. */
export function formatRate(bytesPerSec: number): string {
  if (!bytesPerSec || bytesPerSec < 0) return "0 B/s"
  return `${formatBytes(bytesPerSec)}/s`
}

/** Adaptive precision percent for tooltips/charts: 12.3% (not 12% or 12.34%). */
export function formatPercentFine(pct: number): string {
  return `${pct.toFixed(1)}%`
}

/** Formats an RRD unix timestamp for chart axis ticks, with granularity
 * chosen by the visible time span (minutes → hours → days → months). */
export function formatRRDTick(unixSeconds: number, spanSeconds: number): string {
  const d = new Date(unixSeconds * 1000)
  if (spanSeconds <= 3 * 3600) return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
  if (spanSeconds <= 4 * 86400) return d.toLocaleString([], { weekday: "short", hour: "2-digit" })
  if (spanSeconds <= 400 * 86400) return d.toLocaleDateString([], { month: "short", day: "numeric" })
  return d.toLocaleDateString([], { month: "short", year: "2-digit" })
}

/** Full timestamp for chart tooltips. */
export function formatRRDTooltip(unixSeconds: number): string {
  return new Date(unixSeconds * 1000).toLocaleString([], {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  })
}

/** Coarse relative time for "last checked 2m ago"-style status lines. */
export function formatRelativeTime(iso: string): string {
  const then = new Date(iso).getTime()
  if (!Number.isFinite(then)) return "unknown"
  const secs = Math.max(0, Math.floor((Date.now() - then) / 1000))
  if (secs < 60) return `${secs}s ago`
  if (secs < 3600) return `${Math.floor(secs / 60)}m ago`
  if (secs < 86400) return `${Math.floor(secs / 3600)}h ago`
  return `${Math.floor(secs / 86400)}d ago`
}

/** Deep link to a guest: Inventory scoped to the guest's connection, with
 * the guest's detail dialog auto-opened on arrival (see InventoryPage's
 * focusGuest handling). Guests have no route of their own — the detail view
 * is a dialog over the tree — so this is the one shareable/bookmarkable URL
 * for "show me this VM", used by Task Center rows, alerts, topology, and
 * paste-into-an-incident-channel links. */
export function guestUrl(connId: string, vmid: number | string | undefined, name?: string): string {
  const params = new URLSearchParams({ conn: connId })
  if (vmid !== undefined && vmid !== null) params.set("focusGuest", String(vmid))
  else if (name) params.set("focusGuest", name)
  return `/inventory?${params.toString()}`
}

/** Where to go to act on an alert: the node's own page, the guest's detail
 * dialog, the storage view, or the connection list — chosen by what the
 * alert's metric measures. Every alert used to link to the same generic
 * place regardless of what it was about. */
export function alertUrl(alert: { metric: string; connectionId: string; resourceName: string }): string {
  const { metric, connectionId, resourceName } = alert
  if (metric.startsWith("node_")) return `/nodes/${connectionId}/${encodeURIComponent(resourceName)}`
  if (metric.startsWith("guest_")) return guestUrl(connectionId, undefined, resourceName)
  if (metric.startsWith("storage_")) return "/storage"
  if (metric === "connection_stale") return "/connections"
  if (metric === "backup_failed") return "/tasks"
  return "/alerts"
}

/** Time left until an ISO instant as "45m" / "3h 20m" / "2d 4h"; "" once past. */
export function formatTimeLeft(iso: string): string {
  const mins = Math.ceil((new Date(iso).getTime() - Date.now()) / 60_000)
  if (!Number.isFinite(mins) || mins <= 0) return ""
  if (mins < 60) return `${mins}m`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return mins % 60 ? `${hours}h ${mins % 60}m` : `${hours}h`
  const days = Math.floor(hours / 24)
  return hours % 24 ? `${days}d ${hours % 24}h` : `${days}d`
}

/** Badge tone for a guest/node running state — shared so "running"/"online"
 * vs "stopped"/"offline" doesn't drift between pages. */
export function guestStatusVariant(status?: string): "ok" | "warn" | "error" | "default" {
  if (status === "running" || status === "online") return "ok"
  if (status === "stopped" || status === "offline") return "error"
  return "default"
}

/** Guest power state as a dot color — running green, anything not running
 * (stopped/paused/unknown) red so a guest that's down reads as "attention"
 * everywhere, not as a neutral gray. */
export function guestDotStatus(status?: string): "ok" | "warn" | "error" {
  if (status === "running") return "ok"
  if (status === "stopped") return "error"
  return "warn"
}

/** Parses "key=value" lines (blank lines and "#" comments ignored) into a
 * raw config map — the shared escape hatch for forms that pass through
 * arbitrary PVE keys (extra guest hardware, datacenter options, ...)
 * without a dedicated field per possible key. */
export function parseExtraLines(text: string): Record<string, string> | undefined {
  const extra: Record<string, string> = {}
  for (const line of text.split("\n")) {
    const trimmed = line.trim()
    if (!trimmed || trimmed.startsWith("#")) continue
    const eq = trimmed.indexOf("=")
    if (eq <= 0) continue
    extra[trimmed.slice(0, eq).trim()] = trimmed.slice(eq + 1).trim()
  }
  return Object.keys(extra).length > 0 ? extra : undefined
}

/** Parses one PVE "property string" value — the comma-separated key=value
 * format PVE itself uses for a single hardware line: netN
 * ("name=eth0,bridge=vmbr0,ip=10.0.0.5/24,firewall=1"), diskN
 * ("local-lvm:vm-100-disk-0,size=32G,ssd=1"), and others. Unlike
 * parseExtraLines (one key=value per whole *line*, for the multi-key
 * "extra options" escape hatch), this is one key=value per comma *within* a
 * single line's value — the shared building block for turning any one of
 * those raw strings into editable fields instead of one text blob, the way
 * Proxmox's own UI does. A bare flag with no "=" is kept as an empty-value
 * key (PVE uses this for a disk's leading "storage:volume" segment) rather
 * than dropped, so round-tripping through stringifyPropertyString doesn't
 * silently lose it. */
export function parsePropertyString(value: string): Record<string, string> {
  const out: Record<string, string> = {}
  if (!value) return out
  for (const part of value.split(",")) {
    const eq = part.indexOf("=")
    if (eq === -1) {
      if (part.trim()) out[part.trim()] = ""
      continue
    }
    out[part.slice(0, eq).trim()] = part.slice(eq + 1).trim()
  }
  return out
}

/** Inverse of parsePropertyString. Keys with an empty value round-trip as a
 * bare flag (no "="); drop a key entirely by deleting it from the object
 * before calling this, not by setting it to "". */
export function stringifyPropertyString(fields: Record<string, string>): string {
  return Object.entries(fields)
    .filter(([, v]) => v !== undefined)
    .map(([k, v]) => (v === "" ? k : `${k}=${v}`))
    .join(",")
}

/** Config keys that hand the guest/host arbitrary code execution or bypass
 * normal isolation if set via the free-text "extra options" escape hatch —
 * `args`/`hookscript` run on the Proxmox host itself, the rest weaken the
 * guest's isolation from it. Used to warn before saving, not to block. */
export const DANGEROUS_EXTRA_KEYS = new Set(["args", "hookscript", "smbios1", "lxc.mount.entry", "lxc.cap.drop"])

/** Returns which keys of a parsed "extra options" map are in DANGEROUS_EXTRA_KEYS. */
export function dangerousExtraKeys(extra: Record<string, string> | undefined): string[] {
  if (!extra) return []
  return Object.keys(extra).filter((k) => DANGEROUS_EXTRA_KEYS.has(k.toLowerCase()))
}

