import { describe, expect, it } from "vitest"
import type { FleetOverviewConn } from "@/lib/api"
import { summarizeFleet, veOnly } from "@/lib/fleet"

function conn(over: Partial<FleetOverviewConn>): FleetOverviewConn {
  const none = { total: 0, running: 0, stopped: 0 }
  return {
    connectionId: "c", name: "c", type: "pve", host: "h", port: 1, online: true, checkedAt: "",
    nodes: { total: 1, online: 1, cores: 4 }, vms: none, lxcs: none, templates: 0, haGuests: 0,
    cpu: { cores: 4, usedCores: 1, pct: 25 }, memory: { total: 10, used: 5, pct: 50 },
    storage: { total: 10, used: 5, pct: 50, byType: {} }, alerts: { critical: 0, warning: 0 },
    ...over,
  }
}

describe("backup servers in the fleet summary", () => {
  const pbs = conn({ connectionId: "b", type: "pbs", nodes: { total: 0, online: 0, cores: 0 }, alerts: { critical: 1, warning: 0 } })

  it("aren't counted as Proxmox VE servers", () => {
    const t = summarizeFleet([conn({}), pbs])
    expect(t.serversTotal).toBe(1)
    expect(t.backupServers).toHaveLength(1)
    expect(t.connections.map((c) => c.connectionId)).toEqual(["c"])
  })

  it("still count when they have alerts or are down", () => {
    expect(summarizeFleet([conn({}), pbs]).alertsCritical).toBe(1)
    expect(summarizeFleet([conn({}), { ...pbs, online: false }]).offline.map((c) => c.connectionId)).toEqual(["b"])
  })

  it("treats a connection without a type as Proxmox VE", () => {
    expect(veOnly([{ type: undefined }, { type: "pbs" }, { type: "pve" }])).toHaveLength(2)
  })
})
