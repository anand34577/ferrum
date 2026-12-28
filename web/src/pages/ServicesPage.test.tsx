import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { MemoryRouter } from "react-router-dom"
import { afterEach, describe, expect, it, vi } from "vitest"
import { ConfirmProvider } from "@/components/ui/confirm-dialog"
import { AuthProvider } from "@/lib/auth"
import { ServicesPage } from "./ServicesPage"

const service = { id: "app", name: "Example app", connectionId: "cluster", guestId: 101, health: "healthy", installed: "1.0", latest: "1.1", updates: "update", actions: ["update"], latencyMs: 1 }

function mount(isAdmin: boolean) {
  const request = vi.fn((url: string, init?: RequestInit) => {
    const data = url.includes("setup-status") ? { needsSetup: false } : url.includes("/auth/me") ? { id: "u", isAdmin, access: { default: "viewer", connections: {} } } : init?.method === "POST" ? { status: "accepted" } : [{ ...service, actions: isAdmin ? service.actions : [] }]
    return Promise.resolve(new Response(JSON.stringify(data), { headers: { "content-type": "application/json" } }))
  })
  vi.stubGlobal("fetch", request)
  localStorage.setItem("ferrum:services-language", "en")
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><AuthProvider><MemoryRouter><ConfirmProvider><ServicesPage /></ConfirmProvider></MemoryRouter></AuthProvider></QueryClientProvider>)
  return request
}

describe("Services page", () => {
  afterEach(() => { vi.unstubAllGlobals(); localStorage.removeItem("ferrum:services-language") })
  it("displays versions, navigates to the guest, and confirms an update before posting", async () => {
    const request = mount(true)
    const user = userEvent.setup()
    expect(await screen.findByText("Update available")).toBeInTheDocument()
    expect(screen.getByText("1.0")).toBeInTheDocument()
    expect(screen.getByText("1.1")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Open guest #101" })).toHaveAttribute("href", "/inventory?conn=cluster&focusGuest=101")
    await user.click(await screen.findByRole("button", { name: "Install update" }))
    expect(request.mock.calls.some(([, init]) => init?.method === "POST")).toBe(false)
    await user.click(await screen.findByRole("button", { name: "Confirm" }))
    await waitFor(() => expect(request.mock.calls.some(([url, init]) => url.endsWith("/services/app/actions/update") && init?.method === "POST")).toBe(true))
  })
  it("does not render lifecycle actions for a viewer and switches to Russian", async () => {
    mount(false)
    const user = userEvent.setup()
    await screen.findByText("Update available")
    expect(screen.queryByRole("button", { name: "Install update" })).not.toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "English / Русский" }))
    expect(screen.getByRole("heading", { name: "Сервисы" })).toBeInTheDocument()
    expect(screen.getByText("Есть обновление")).toBeInTheDocument()
  })
})
