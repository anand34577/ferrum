import { render, screen } from "@testing-library/react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { afterEach, describe, expect, it, vi } from "vitest"
import { Button } from "@/components/ui/button"
import type { User } from "@/lib/api"
import { AuthProvider, ConnectionScope, isAllowed } from "@/lib/auth"

const sam: User = {
  id: "u", username: "sam", email: "", isAdmin: false, totpEnabled: false,
  access: { default: "viewer", connections: { prod: "operator", secret: "none" } },
}

describe("isAllowed", () => {
  it("uses the connection's own level before the default", () => {
    expect(isAllowed(sam, "operator", "prod")).toBe(true)
    expect(isAllowed(sam, "manager", "prod")).toBe(false)
    expect(isAllowed(sam, "viewer", "secret")).toBe(false)
    expect(isAllowed(sam, "viewer", "any other")).toBe(true)
    expect(isAllowed(sam, "operator", "any other")).toBe(false)
  })
  it("asks for the most anywhere without a connection", () => {
    expect(isAllowed(sam, "operator")).toBe(true)
    expect(isAllowed(sam, "manager")).toBe(false)
  })
  it("lets administrators do everything and nobody nothing", () => {
    expect(isAllowed({ ...sam, isAdmin: true }, "manager", "secret")).toBe(true)
    expect(isAllowed(null, "none")).toBe(false)
  })
})

describe("buttons in a ConnectionScope", () => {
  afterEach(() => vi.unstubAllGlobals())
  it("appear only where the user has the level", async () => {
    vi.stubGlobal("fetch", (url: string) =>
      Promise.resolve(new Response(JSON.stringify(url.includes("setup-status") ? { needsSetup: false } : sam), { headers: { "content-type": "application/json" } })),
    )
    render(
      <QueryClientProvider client={new QueryClient()}>
        <AuthProvider>
          {["prod", "lab"].map((id) => (
            <ConnectionScope key={id} id={id}>
              <Button needs="operator">Start on {id}</Button>
              <Button needs="manager">Delete on {id}</Button>
            </ConnectionScope>
          ))}
        </AuthProvider>
      </QueryClientProvider>,
    )
    await screen.findByRole("button", { name: "Start on prod" }, { timeout: 4000 })
    expect(screen.getAllByRole("button")).toHaveLength(1)
  })
})
