import { useQuery } from "@tanstack/react-query"
import {
  Background,
  BackgroundVariant,
  Controls,
  getNodesBounds,
  getViewportForBounds,
  Handle,
  MiniMap,
  Panel,
  Position,
  ReactFlow,
  useNodesInitialized,
  useNodesState,
  useReactFlow,
  type Edge,
  type Node,
  type NodeChange,
  type NodeProps,
} from "@xyflow/react"
import "@xyflow/react/dist/style.css"
import { toSvg } from "html-to-image"
import { Boxes, Check, Download, KeyRound, Lock, Magnet, MoreHorizontal, Pencil, Server, ServerCog, Waypoints } from "lucide-react"
import { useEffect, useMemo, useRef, useState } from "react"
import { useNavigate } from "react-router-dom"
import { toast } from "sonner"
import { api, type ClusterResource, type Connection, type ConnectionInventory } from "@/lib/api"
import { useTheme } from "@/lib/theme"
import { cn, formatBytes, formatPercentFine, guestUrl } from "@/lib/utils"
import { Button } from "@/components/ui/button"
import { ErrorState } from "@/components/ui/error-state"
import { Meter } from "@/components/ui/meter"
import { PageHeader } from "@/components/ui/page-header"
import { StatusDot } from "@/components/ui/status-dot"
import { TypeChip } from "@/components/ui/type-chip"

const STATUS_COLOR: Record<string, string> = {
  online: "var(--status-ok)",
  running: "var(--status-ok)",
  offline: "var(--status-error)",
  stopped: "var(--status-error)",
}

// Past this many guests on one node, stop minting a live-metered card (with
// its own polled CPU/mem/disk bars) per guest — a host with a few hundred
// guests would otherwise mount a few hundred of them, re-rendered on every
// 20s inventory poll. The rest collapse into one lightweight summary card.
const GUEST_NODE_CAP = 40
const DEFAULT_ROOT_NAME = "Proxmox Servers"
const ROOT_NAME_KEY = "pvecenter-topology-root-name"
const POSITIONS_KEY = "pvecenter-topology-positions"
const SNAP_KEY = "pvecenter-topology-snap"
const SNAP_GRID: [number, number] = [16, 16] // matches the dot-grid background's `gap`, so a snapped card lands on a visible dot

type PositionMap = Record<string, { x: number; y: number }>

function loadPositions(): PositionMap {
  try {
    return JSON.parse(localStorage.getItem(POSITIONS_KEY) ?? "{}") as PositionMap
  } catch {
    return {}
  }
}

/** Tiny horizontal load bar used across all topology cards. */
function LoadBar({ pct }: { pct: number }) {
  return <Meter value={pct} size="xs" label="Load" className="min-w-10 flex-1" />
}

function RootNameEditor({
  initial,
  onSave,
  onCancel,
}: {
  initial: string
  onSave: (val: string) => void
  onCancel: () => void
}) {
  const [draft, setDraft] = useState(initial)
  return (
    <span className="flex items-center gap-1">
      <input
        autoFocus
        value={draft}
        className="nodrag w-40 rounded-sm border border-brand-400/60 bg-[var(--bg-surface)] px-1.5 py-0.5 font-display text-sm font-semibold text-[var(--text)] outline-none"
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => {
          e.stopPropagation()
          if (e.key === "Enter") onSave(draft.trim() || DEFAULT_ROOT_NAME)
          if (e.key === "Escape") onCancel()
        }}
        aria-label="Root node name"
      />
      <button
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => onSave(draft.trim() || DEFAULT_ROOT_NAME)}
        className="text-[var(--status-ok)]"
        aria-label="Save name"
      >
        <Check className="h-3.5 w-3.5" />
      </button>
    </span>
  )
}

/** The central hub everything hangs from — double-click the title to rename
 * it (persisted locally). */
function RootNode({ data }: NodeProps<Node<{ label: string; connections: number; nodes: number; guests: number; editing: boolean; onStartEdit: () => void; onRename: (name: string) => void }>>) {
  return (
    <div className="flex min-w-52 flex-col items-center gap-0.5 rounded-xl bg-[var(--bg-elevated)] px-5 py-3 text-center shadow-lg ring-2 ring-brand-500/60">
      <div onDoubleClick={data.onStartEdit} className="flex cursor-text items-center gap-1.5" data-tip="Double-click to rename">
        <Waypoints className="h-4 w-4 shrink-0 text-brand-400" />
        {data.editing ? (
          <RootNameEditor
            key={data.label}
            initial={data.label}
            onSave={data.onRename}
            onCancel={() => data.onRename(data.label)}
          />
        ) : (
          <>
            <span className="font-display text-sm font-semibold text-[var(--text)]">{data.label}</span>
            <Pencil className="h-3 w-3 text-[var(--text-muted)]" />
          </>
        )}
      </div>
      <p className="font-mono text-[10px] text-[var(--text-muted)] tabular">
        {data.connections} connection{data.connections === 1 ? "" : "s"} · {data.nodes} node{data.nodes === 1 ? "" : "s"} · {data.guests} guest{data.guests === 1 ? "" : "s"}
      </p>
      <Handle type="source" position={Position.Right} className="!h-1.5 !w-1.5 !border-0 !bg-brand-400" />
    </div>
  )
}

interface ConnInfo {
  host: string
  port: number
  auth: string
  verifyTls: boolean
}

/** Proxmox cluster/server entry point — carries its connection string. */
function ConnectionNode({ data }: NodeProps<Node<{ label: string; type?: string; online: boolean; address?: string; auth?: string; verifyTls?: boolean; nodes?: number; guests?: number }>>) {
  return (
    <div
      className={cn(
        "flex min-w-56 flex-col gap-1 rounded-lg px-4 py-3 shadow-sm bg-[var(--bg-surface)]",
        data.online ? "ring-1 ring-brand-500/40" : "ring-1 ring-[var(--status-error)]/50",
      )}
    >
      <div className="flex items-center gap-2">
        <ServerCog className="h-4 w-4 shrink-0 text-brand-500" />
        <p className="truncate font-display text-sm font-semibold leading-tight">{data.label}</p>
        <span className="ml-auto shrink-0" role="img" aria-label={data.online ? "Online" : "Offline"} data-tip={data.online ? "Online" : "Offline"}>
          <StatusDot status={data.online ? "ok" : "error"} />
        </span>
      </div>
      {data.address && (
        <p className="truncate font-mono text-[11px]" data-tip={`https://${data.address}`}>
          https://{data.address}
        </p>
      )}
      <div className="flex items-center gap-3 text-[10px] text-[var(--text-muted)]">
        {data.auth && (
          <span className="flex min-w-0 items-center gap-1" data-tip={data.auth}>
            <KeyRound className="h-3 w-3 shrink-0" />
            <span className="truncate font-mono">{data.auth}</span>
          </span>
        )}
        {data.verifyTls === false && (
          <span className="flex shrink-0 items-center gap-1 text-[var(--status-warn)]" data-tip="TLS certificate verification is disabled for this connection">
            <Lock className="h-3 w-3" /> no TLS verify
          </span>
        )}
        {(data.nodes !== undefined || data.guests !== undefined) && (
          <span className="ml-auto shrink-0 tabular">
            {data.type === "pbs" ? "Backup Server" : `${data.nodes ?? 0} nodes · ${data.guests ?? 0} guests`}
          </span>
        )}
      </div>
      <Handle type="target" position={Position.Left} className="!h-1.5 !w-1.5 !border-0 !bg-[var(--border-strong)]" />
      <Handle type="source" position={Position.Right} className="!h-1.5 !w-1.5 !border-0 !bg-[var(--border-strong)]" />
    </div>
  )
}

/** PVE host: live CPU, RAM and root-disk load. */
function PveNode({ data }: NodeProps<Node<{ label: string; status: string; cpu: number; mem: number; maxmem: number; disk: number; maxdisk: number; connId?: string; nodeName?: string }>>) {
  const memPct = data.maxmem ? (data.mem / data.maxmem) * 100 : 0
  const diskPct = data.maxdisk ? (data.disk / data.maxdisk) * 100 : 0
  return (
    <div className="w-52 rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-3 py-2 shadow-sm">
      <div className="flex items-center gap-1.5">
        <Server className="h-3.5 w-3.5 shrink-0" style={{ color: STATUS_COLOR[data.status] ?? "var(--text-muted)" }} />
        <span className="truncate text-xs font-semibold" data-tip={data.label}>{data.label}</span>
        <span className="ml-auto shrink-0" role="img" aria-label={`Node ${data.status}`} data-tip={data.status}>
          <StatusDot status={data.status === "online" ? "ok" : data.status === "offline" ? "error" : "warn"} />
        </span>
      </div>
      <div className="mt-1.5 space-y-1">
        <div className="flex items-center gap-1.5 text-[9px] text-[var(--text-muted)]">
          <span className="w-7 shrink-0">CPU</span>
          <LoadBar pct={data.cpu * 100} />
          <span className="w-9 shrink-0 text-right tabular">{formatPercentFine(data.cpu * 100)}</span>
        </div>
        <div className="flex items-center gap-1.5 text-[9px] text-[var(--text-muted)]">
          <span className="w-7 shrink-0">RAM</span>
          <LoadBar pct={memPct} />
          <span className="w-14 shrink-0 text-right tabular">{formatBytes(data.mem)}</span>
        </div>
        {data.maxdisk > 0 && (
          <div className="flex items-center gap-1.5 text-[9px] text-[var(--text-muted)]">
            <span className="w-7 shrink-0">Disk</span>
            <LoadBar pct={diskPct} />
            <span className="w-14 shrink-0 text-right tabular">{formatBytes(data.disk)}</span>
          </div>
        )}
      </div>
      <Handle type="target" position={Position.Left} className="!h-1.5 !w-1.5 !border-0 !bg-[var(--border-strong)]" />
      <Handle type="source" position={Position.Right} className="!h-1.5 !w-1.5 !border-0 !bg-[var(--border-strong)]" />
    </div>
  )
}

/** VM / container: type chip, status dot, and live CPU / RAM / disk load. */
function GuestNode({ data }: NodeProps<Node<{ label: string; vmid: number; status: string; type: string; cpu: number; mem: number; maxmem: number; disk: number; maxdisk: number }>>) {
  const memPct = data.maxmem ? (data.mem / data.maxmem) * 100 : 0
  const diskPct = data.maxdisk ? (data.disk / data.maxdisk) * 100 : 0
  return (
    <div
      className="w-44 cursor-pointer rounded-md border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-1.5 shadow-sm transition-colors hover:border-[var(--border-strong)] hover:bg-[var(--bg-surface-hover)]"
      data-tip="Open in Inventory"
    >
      <div className="flex items-center gap-1.5">
        <TypeChip type={data.type} size="sm" />
        <span className="truncate text-xs font-medium" data-tip={data.label}>{data.label}</span>
        <span className="ml-auto flex shrink-0 items-center gap-1">
          <span className="font-mono text-[9px] text-[var(--text-faint)] tabular">#{data.vmid}</span>
          <StatusDot status={data.status === "running" ? "ok" : "error"} />
        </span>
      </div>
      <div className="mt-1 space-y-0.5">
        <div className="flex items-center gap-1.5 text-[9px] text-[var(--text-muted)]">
          <span className="w-6 shrink-0">CPU</span>
          <LoadBar pct={data.cpu * 100} />
          <span className="w-9 shrink-0 text-right tabular">{formatPercentFine(data.cpu * 100)}</span>
        </div>
        <div className="flex items-center gap-1.5 text-[9px] text-[var(--text-muted)]">
          <span className="w-6 shrink-0">RAM</span>
          <LoadBar pct={memPct} />
          <span className="w-9 shrink-0 text-right tabular">{memPct.toFixed(0)}%</span>
        </div>
        {data.maxdisk > 0 && (
          <div className="flex items-center gap-1.5 text-[9px] text-[var(--text-muted)]">
            <span className="w-6 shrink-0">Disk</span>
            <LoadBar pct={diskPct} />
            <span className="w-9 shrink-0 text-right tabular">{formatBytes(data.disk)}</span>
          </div>
        )}
      </div>
      <Handle type="target" position={Position.Left} className="!h-1.5 !w-1.5 !border-0 !bg-[var(--border-strong)]" />
    </div>
  )
}

/** Stand-in for every guest past GUEST_NODE_CAP on one host — no live
 * meters, no per-item polling, just a count. Click routes through the same
 * onNodeClick as a PVE node card (see ReactFlow's onNodeClick below). */
function OverflowGuestsNode({ data }: NodeProps<Node<{ count: number }>>) {
  return (
    <div className="nodrag flex w-44 cursor-pointer items-center gap-2 rounded-md border border-dashed border-[var(--border-strong)] bg-[var(--bg-surface)] px-2.5 py-2 text-xs text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-muted)]">
      <MoreHorizontal className="h-3.5 w-3.5 shrink-0" />
      <span>+{data.count} more guest{data.count === 1 ? "" : "s"} — view in Inventory</span>
      <Handle type="target" position={Position.Left} className="!h-1.5 !w-1.5 !border-0 !bg-[var(--border-strong)]" />
    </div>
  )
}

const nodeTypes = { root: RootNode, connection: ConnectionNode, pveNode: PveNode, guest: GuestNode, overflow: OverflowGuestsNode }

type FlowNode = Node<Record<string, unknown>>

/** html-to-image's `backgroundColor` option only paints the *cloned source
 * element's* own box — which keeps its on-screen size unless every one of
 * its own CSS rules is beaten by an inline override, something we can't
 * fully guarantee across React Flow's own stylesheet. The visible symptom
 * was a background that only covered the original on-screen viewport size,
 * with the diagram's full (larger, padded) canvas beyond that left
 * transparent — rendering as white and making nodes there look like they'd
 * overflowed. Painting an explicit full-canvas <rect> as the first child of
 * the exported SVG sidesteps that entirely: it always covers exactly
 * `width`×`height`, independent of how the library sized the cloned node. */
function injectSvgBackground(dataUrl: string, width: number, height: number, color: string): string {
  const svgText = decodeURIComponent(dataUrl.slice(dataUrl.indexOf(",") + 1))
  const doc = new DOMParser().parseFromString(svgText, "image/svg+xml")
  const svg = doc.documentElement
  const rect = doc.createElementNS("http://www.w3.org/2000/svg", "rect")
  rect.setAttribute("x", "0")
  rect.setAttribute("y", "0")
  rect.setAttribute("width", String(width))
  rect.setAttribute("height", String(height))
  rect.setAttribute("fill", color)
  svg.insertBefore(rect, svg.firstChild)
  const serialized = new XMLSerializer().serializeToString(doc)
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(serialized)}`
}

/** Exports the current diagram as a standalone SVG, sized and framed to fit
 * every node regardless of the on-screen pan/zoom — not a screenshot of
 * whatever's currently in the viewport. Rendered via html-to-image's toSvg
 * (embeds the node cards' real HTML/CSS as an SVG foreignObject), the
 * approach React Flow's own docs use for image export, since a hand-rolled
 * DOM→SVG serializer would just be reimplementing it worse. Must render as
 * a child of <ReactFlow> — useReactFlow() only resolves inside that tree. */
function ExportSvgButton() {
  const { getNodes } = useReactFlow()
  const [exporting, setExporting] = useState(false)

  async function exportSvg() {
    const nodes = getNodes()
    if (nodes.length === 0) return
    const viewportEl = document.querySelector<HTMLElement>(".react-flow__viewport")
    if (!viewportEl) return

    const bounds = getNodesBounds(nodes)
    const padding = 60
    const width = Math.ceil(bounds.width) + padding * 2
    const height = Math.ceil(bounds.height) + padding * 2
    const transform = getViewportForBounds(bounds, width, height, 0.1, 2, padding / Math.max(width, height))

    const bg = getComputedStyle(document.documentElement).getPropertyValue("--bg").trim() || "#ffffff"
    try {
      setExporting(true)
      const rawDataUrl = await toSvg(viewportEl, {
        backgroundColor: bg,
        width,
        height,
        style: {
          width: `${width}px`,
          height: `${height}px`,
          transform: `translate(${transform.x}px, ${transform.y}px) scale(${transform.zoom})`,
        },
      })
      const dataUrl = injectSvgBackground(rawDataUrl, width, height, bg)
      const a = document.createElement("a")
      a.href = dataUrl
      a.download = `pvecenter-topology-${new Date().toISOString().slice(0, 10)}.svg`
      a.click()
    } catch {
      toast.error("Couldn't export the topology as SVG")
    } finally {
      setExporting(false)
    }
  }

  return (
    <Button type="button" size="sm" variant="outline" onClick={() => void exportSvg()} loading={exporting}>
      {!exporting && <Download className="h-3.5 w-3.5" />} Export SVG
    </Button>
  )
}

/** Frames the whole diagram once every card of the loaded fleet is on the
 * canvas and measured. ReactFlow's own `fitView` runs at mount, when there is
 * only the hub card, so the page opened on a corner of the graph. Once only:
 * later polls must not take the view away from someone who has panned. */
function FitOnFirstLoad({ expected }: { expected: number }) {
  const { fitView, getNodes } = useReactFlow()
  const measured = useNodesInitialized()
  const done = useRef(false)
  useEffect(() => {
    if (done.current || expected === 0 || !measured) return
    const nodes = getNodes()
    if (nodes.length < expected || nodes.some((n) => !n.measured?.width)) return
    done.current = true
    void fitView({ padding: 0.08, maxZoom: 1 })
  }, [measured, expected, fitView, getNodes])
  return null
}

/** MiniMap colors can't use CSS variables — @xyflow applies them as SVG
 * presentation attributes, where var() is invalid — so the live token values
 * are resolved once per theme instead of duplicating them as hardcoded
 * literals (which previously had to be hand-kept in sync with index.css). */
function minimapColors(dark: boolean): { node: Record<string, string>; fallback: string; mask: string } {
  const style = getComputedStyle(document.documentElement)
  const token = (name: string) => style.getPropertyValue(name).trim()
  return {
    node: { root: token("--chart-1"), connection: token("--chart-3"), pveNode: token("--chart-2"), guest: token("--border-strong") },
    fallback: token("--border-strong"),
    mask: dark ? "rgba(18, 20, 23, 0.65)" : "rgba(238, 240, 243, 0.65)",
  }
}

export function TopologyPage() {
  const navigate = useNavigate()
  const { effectiveTheme } = useTheme()
  const [rootName, setRootName] = useState(() => localStorage.getItem(ROOT_NAME_KEY) ?? DEFAULT_ROOT_NAME)
  const [editingRoot, setEditingRoot] = useState(false)
  // Dragged positions, persisted across reloads. State (not a ref) so the
  // graph rebuild sees them and React's compiler can reason about renders.
  const [savedPositions, setSavedPositions] = useState<PositionMap>(() => loadPositions())
  const [snapEnabled, setSnapEnabled] = useState(() => localStorage.getItem(SNAP_KEY) === "1")

  const { data, isLoading, isError, refetch } = useQuery({
    queryKey: ["inventory"],
    queryFn: () => api.get<ConnectionInventory[]>("/inventory/"),
    refetchInterval: 20_000,
  })
  const { data: connections } = useQuery({
    queryKey: ["connections"],
    queryFn: () => api.get<Connection[]>("/connections/"),
  })
  const infoByConn = useMemo(
    () =>
      new Map(
        (connections ?? []).map((c) => [
          c.id,
          { host: c.host, port: c.port, auth: c.authType === "token" ? c.tokenId ?? "" : c.username ?? "", verifyTls: c.verifyTls } satisfies ConnInfo,
        ]),
      ),
    [connections],
  )

  const { graphNodes, edges } = useMemo(
    () => buildGraph(data ?? [], infoByConn, rootName, editingRoot, setEditingRoot, renameRoot(setRootName), savedPositions),
    [data, infoByConn, rootName, editingRoot, savedPositions],
  )

  const [nodes, setNodes, onNodesChange] = useNodesState<FlowNode>([])
  // Re-sync the graph on every inventory poll. Cards that were moved are
  // already in graphNodes at their saved place; only one being dragged right
  // now is ahead of it. Everything else follows the layout, which changes
  // when guests come and go.
  useEffect(() => {
    if (!data) return
    setNodes((current) => {
      const dragging = new Map(current.filter((n) => n.dragging).map((n) => [n.id, n]))
      return graphNodes.map((n) => {
        const held = dragging.get(n.id)
        return held ? { ...n, position: held.position, dragging: true } : n
      })
    })
  }, [data, graphNodes, setNodes])

  // savedPositions otherwise only grows — a deleted guest's dragged position
  // stays in localStorage forever. Once a real (non-empty, non-error) fetch
  // comes back, drop anything not in the current graph.
  useEffect(() => {
    if (isLoading || isError || graphNodes.length === 0) return
    setSavedPositions((prev) => {
      const liveIds = new Set(graphNodes.map((n) => n.id))
      const stale = Object.keys(prev).filter((id) => id !== "root" && !liveIds.has(id))
      if (stale.length === 0) return prev
      const next = { ...prev }
      for (const id of stale) delete next[id]
      try {
        localStorage.setItem(POSITIONS_KEY, JSON.stringify(next))
      } catch {
        // storage blocked — harmless, just means this prune doesn't stick
      }
      return next
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [graphNodes, isLoading, isError])

  function handleNodesChange(changes: NodeChange<FlowNode>[]) {
    onNodesChange(changes)
    // Persist manual drags so layout survives reloads and polls.
    const drops = changes.filter(
      (c): c is NodeChange<FlowNode> & { type: "position"; id: string; position: { x: number; y: number } } =>
        c.type === "position" && c.dragging === false && !!c.position,
    )
    if (drops.length === 0) return
    const next: PositionMap = { ...savedPositions }
    for (const d of drops) next[d.id] = d.position
    setSavedPositions(next)
    try {
      localStorage.setItem(POSITIONS_KEY, JSON.stringify(next))
    } catch {
      // storage blocked — dragging still works, it just won't persist
    }
  }

  const hasGraph = nodes.length > 0
  const mmColors = useMemo(() => minimapColors(effectiveTheme === "dark"), [effectiveTheme])

  return (
    <div className="flex h-[calc(100vh-8rem)] flex-col gap-4">
      <PageHeader
        title="Topology"
        description="Drag cards to arrange your estate — the diagram flows from your Proxmox Servers hub through every cluster, host, VM, and container. Double-click the hub name to rename it."
        icon={Waypoints}
      />

      <div className="min-h-0 flex-1 overflow-hidden rounded-lg border border-[var(--border)]">
        <ReactFlow
          nodes={nodes}
          edges={edges}
          nodeTypes={nodeTypes}
          onNodesChange={handleNodesChange}
          nodesDraggable
          nodesConnectable={false}
          elementsSelectable
          minZoom={0.1}
          proOptions={{ hideAttribution: true }}
          snapToGrid={snapEnabled}
          snapGrid={SNAP_GRID}
          onNodeClick={(_, node) => {
            if (node.type === "pveNode" && node.data.connId && node.data.nodeName) {
              navigate(`/nodes/${node.data.connId}/${node.data.nodeName}`)
            } else if (node.type === "guest" && node.data.connId) {
              // The most numerous card on the page used to be a dead end —
              // a click now opens that guest in Inventory (detail dialog
              // auto-opened via guestUrl's focusGuest param).
              navigate(guestUrl(node.data.connId as string, node.data.vmid as number | undefined, node.data.label as string))
            } else if (node.type === "overflow" && node.data.connId) {
              navigate(`/inventory?conn=${encodeURIComponent(node.data.connId as string)}`)
            } else if (node.type === "connection" && node.data.type === "pbs") {
              navigate("/pbs")
            }
          }}
        >
          <FitOnFirstLoad expected={data ? graphNodes.length : 0} />
          <Background variant={BackgroundVariant.Dots} gap={16} size={1} color="var(--border)" />
          <Controls showInteractive={false} />
          <MiniMap
            pannable
            zoomable
            className="!bg-[var(--bg-muted)]"
            nodeColor={(n) => mmColors.node[(n.type as string) ?? ""] ?? mmColors.fallback}
            maskColor={mmColors.mask}
          />
          <Panel position="top-right" className="!m-2 flex items-center gap-2">
            <Button
              type="button"
              size="sm"
              variant={snapEnabled ? "default" : "outline"}
              data-tip={snapEnabled ? "Snap to grid: on" : "Snap to grid: off"}
              onClick={() => {
                const next = !snapEnabled
                setSnapEnabled(next)
                try {
                  localStorage.setItem(SNAP_KEY, next ? "1" : "0")
                } catch {
                  // storage blocked — the toggle still works for this session
                }
              }}
            >
              <Magnet className="h-3.5 w-3.5" /> Snap
            </Button>
            <ExportSvgButton />
          </Panel>
          {isError && (
            <Panel position="top-center">
              <ErrorState title="Couldn't load your fleet topology" onRetry={refetch} />
            </Panel>
          )}
          {!isError && isLoading && !hasGraph && (
            <Panel
              position="top-center"
              className="!m-2 rounded-md border border-[var(--border)] bg-[var(--bg-elevated)] px-3 py-2 text-sm text-[var(--text-muted)] shadow-xs"
              aria-busy
            >
              Mapping your fleet…
            </Panel>
          )}
          {!isError && !isLoading && !hasGraph && (
            <Panel
              position="top-center"
              className="!m-2 rounded-md border border-[var(--border)] bg-[var(--bg-elevated)] px-3 py-2 text-sm text-[var(--text-muted)] shadow-xs"
            >
              No connections configured yet — add one under Connections.
            </Panel>
          )}
          {hasGraph && (
            <Panel position="top-left" className="!m-2 hidden items-center gap-2 rounded-md lg:flex border border-[var(--border)] bg-[var(--bg-elevated)] px-2.5 py-1.5 text-[11px] text-[var(--text-muted)] shadow-xs">
              <Boxes className="h-3.5 w-3.5" />
              Drag any card to rearrange · positions are remembered
            </Panel>
          )}
        </ReactFlow>
      </div>
    </div>
  )
}

function renameRoot(setter: (name: string) => void) {
  return (name: string) => {
    setter(name)
    try {
      localStorage.setItem(ROOT_NAME_KEY, name)
    } catch {
      // non-fatal — the name just resets next load
    }
  }
}

function buildGraph(
  connections: ConnectionInventory[],
  infoByConn: Map<string, ConnInfo>,
  rootName: string,
  editingRoot: boolean,
  setEditingRoot: (v: boolean) => void,
  onRename: (name: string) => void,
  savedPositions: PositionMap,
): { graphNodes: FlowNode[]; edges: Edge[] } {
  const nodes: FlowNode[] = []
  const edges: Edge[] = []

  const totals = connections.reduce(
    (acc, conn) => {
      const res = conn.resources ?? []
      return {
        nodes: acc.nodes + res.filter((r) => r.type === "node").length,
        guests: acc.guests + res.filter((r) => r.type === "qemu" || r.type === "lxc").length,
      }
    },
    { nodes: 0, guests: 0 },
  )

  nodes.push({
    id: "root",
    type: "root",
    position: savedPositions["root"] ?? { x: -80, y: 140 },
    data: { label: rootName, connections: connections.length, nodes: totals.nodes, guests: totals.guests, editing: editingRoot, onStartEdit: () => setEditingRoot(true), onRename },
    draggable: true,
  })

  // Each host claims as much height as its own guests need and the next one
  // starts below it, so a busy host never covers its neighbours. Guests wrap
  // into columns: forty in one strip made the whole diagram unreadable.
  let nextY = 0
  connections.forEach((conn) => {
    const connY = nextY
    const connNodeId = `conn-${conn.connectionId}`
    const info = infoByConn.get(conn.connectionId)
    const connString = info ? `${info.host}:${info.port}` : undefined
    const pveNodes = (conn.resources ?? []).filter((r) => r.type === "node")
    const guests = (conn.resources ?? []).filter((r) => r.type === "qemu" || r.type === "lxc")

    nodes.push({
      id: connNodeId,
      type: "connection",
      position: savedPositions[connNodeId] ?? { x: 300, y: connY + 40 },
      data: {
        label: conn.name,
        type: conn.type,
        online: conn.online,
        address: connString,
        auth: info?.auth,
        verifyTls: info?.verifyTls,
        nodes: pveNodes.length,
        guests: guests.length,
      },
    })
    edges.push({
      id: `e-root-${connNodeId}`,
      source: "root",
      target: connNodeId,
      animated: conn.online,
      style: { stroke: conn.online ? "var(--status-ok)" : "var(--status-error)", strokeWidth: 2 },
    })

    pveNodes.forEach((pn: ClusterResource) => {
      const nodeId = `node-${conn.connectionId}-${pn.node}`
      const allNodeGuests = guests.filter((g) => g.node === pn.node)
      const overflowCount = Math.max(0, allNodeGuests.length - GUEST_NODE_CAP)
      const nodeGuests = overflowCount > 0 ? allNodeGuests.slice(0, GUEST_NODE_CAP) : allNodeGuests
      const slots = nodeGuests.length + (overflowCount > 0 ? 1 : 0) // the "+n more" card takes one
      const rows = Math.min(slots, Math.max(6, Math.ceil(Math.sqrt(slots * 2))))
      const height = Math.max(118, rows * 84)
      const top = nextY
      nextY += height + 20
      const nodeY = top + (height - 118) / 2
      const guestTop = top + (height - rows * 84) / 2
      const slotPosition = (i: number) => ({ x: 1010 + Math.floor(i / rows) * 200, y: guestTop + (i % rows) * 84 })
      nodes.push({
        id: nodeId,
        type: "pveNode",
        position: savedPositions[nodeId] ?? { x: 700, y: nodeY },
        data: {
          label: pn.node,
          status: pn.status ?? "unknown",
          cpu: pn.cpu ?? 0,
          mem: pn.mem ?? 0,
          maxmem: pn.maxmem ?? 0,
          disk: pn.disk ?? 0,
          maxdisk: pn.maxdisk ?? 0,
          connId: conn.connectionId,
          nodeName: pn.node,
        },
      })
      edges.push({
        id: `e-${connNodeId}-${nodeId}`,
        source: connNodeId,
        target: nodeId,
        animated: conn.online && pn.status === "online",
        label: connString,
        labelShowBg: true,
        labelBgPadding: [4, 2],
        labelBgBorderRadius: 4,
        labelBgStyle: { fill: "var(--bg-surface)", stroke: "var(--border)", strokeWidth: 0.5 },
        labelStyle: { fill: "var(--text-muted)", fontSize: 9, fontFamily: "var(--font-mono)" },
        style: {
          stroke: pn.status === "online" ? "var(--status-ok)" : "var(--status-error)",
          strokeWidth: 1.5,
        },
      })

      nodeGuests.forEach((g, guestIdx) => {
        const guestId = `guest-${conn.connectionId}-${g.id}`
        nodes.push({
          id: guestId,
          type: "guest",
          position: savedPositions[guestId] ?? slotPosition(guestIdx),
          data: {
            label: g.name ?? `#${g.vmid}`,
            connId: conn.connectionId,
            vmid: g.vmid ?? 0,
            status: g.status ?? "unknown",
            type: g.type,
            cpu: g.cpu ?? 0,
            mem: g.mem ?? 0,
            maxmem: g.maxmem ?? 0,
            disk: g.disk ?? 0,
            maxdisk: g.maxdisk ?? 0,
          },
        })
        edges.push({
          id: `e-${nodeId}-${guestId}`,
          source: nodeId,
          target: guestId,
          style: { stroke: "var(--text-muted)", strokeWidth: 1.5 },
        })
      })

      if (overflowCount > 0) {
        const overflowId = `overflow-${conn.connectionId}-${pn.node}`
        nodes.push({
          id: overflowId,
          type: "overflow",
          position: savedPositions[overflowId] ?? slotPosition(nodeGuests.length),
          data: { count: overflowCount, connId: conn.connectionId, nodeName: pn.node },
        })
        edges.push({
          id: `e-${nodeId}-${overflowId}`,
          source: nodeId,
          target: overflowId,
          style: { stroke: "var(--text-faint)", strokeWidth: 1, strokeDasharray: "3 3" },
        })
      }
    })
    // At least the height of the connection's own card, plus a gap that sets
    // one cluster apart from the next.
    nextY = Math.max(nextY, connY + 120) + 40
    const own = nodes.find((n) => n.id === connNodeId)
    if (own && !savedPositions[connNodeId]) own.position = { x: 300, y: connY + (nextY - connY - 40) / 2 - 45 }
  })
  if (!savedPositions["root"]) nodes[0].position = { x: -80, y: Math.max(0, nextY / 2 - 40) }

  return { graphNodes: nodes, edges }
}
