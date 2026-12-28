import { describe, expect, it } from "vitest"
import { guestPath, safeServiceLink, servicesCopy, type ServiceStatus } from "@/lib/services"

const base: ServiceStatus = { id: "app", name: "Application", health: "unknown", latencyMs: 0, updates: "unknown", actions: [] }

describe("application catalog", () => {
  it("uses the connection and VMID in the existing inventory deep-link", () => {
    expect(guestPath({ ...base, connectionId: "cluster & lab", guestId: 101 })).toBe("/inventory?conn=cluster+%26+lab&focusGuest=101")
    expect(guestPath(base)).toBeUndefined()
  })
  it("does not render executable or credential-bearing URLs", () => {
    expect(safeServiceLink("javascript:alert(1)")).toBeUndefined()
    expect(safeServiceLink("https://user:password@example.org")).toBeUndefined()
    expect(safeServiceLink("https://example.org/app")).toBe("https://example.org/app")
  })
  it("provides all service labels in both languages", () => {
    expect(Object.keys(servicesCopy.ru)).toEqual(Object.keys(servicesCopy.en))
    expect(servicesCopy.ru.title).toBe("Сервисы")
  })
})
