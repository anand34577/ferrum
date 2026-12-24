import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { afterEach, describe, expect, it, vi } from "vitest"
import { Button } from "@/components/ui/button"
import { ConfirmProvider, useConfirm } from "@/components/ui/confirm-dialog"
import { AuthProvider } from "@/lib/auth"

function signedInAs(isAdmin: boolean) {
  vi.stubGlobal("fetch", (url: string) =>
    Promise.resolve(
      new Response(JSON.stringify(url.includes("setup-status") ? { needsSetup: false } : { id: "u", username: "u", isAdmin }), {
        headers: { "content-type": "application/json" },
      }),
    ),
  )
}

describe("adminOnly buttons", () => {
  afterEach(() => vi.unstubAllGlobals())

  for (const isAdmin of [true, false]) {
    it(`${isAdmin ? "show" : "are left out"} for ${isAdmin ? "an administrator" : "everyone else"}`, async () => {
      signedInAs(isAdmin)
      render(
        <QueryClientProvider client={new QueryClient()}>
          <AuthProvider>
            <Button>Look</Button>
            <Button adminOnly>Delete</Button>
          </AuthProvider>
        </QueryClientProvider>,
      )
      if (isAdmin) await screen.findByRole("button", { name: "Delete" }, { timeout: 4000 })
      else {
        await waitFor(() => expect(screen.getByRole("button", { name: "Look" })).toBeTruthy())
        await new Promise((r) => setTimeout(r, 50))
        expect(screen.queryByRole("button", { name: "Delete" })).toBeNull()
      }
    })
  }
})

function Ask({ onAnswer }: { onAnswer: (ok: boolean) => void }) {
  const confirm = useConfirm()
  return <button onClick={() => void confirm({ title: "Reboot 21 guests?", confirmLabel: "Reboot", requireText: "21" }).then(onAnswer)}>ask</button>
}

describe("typed confirmation", () => {
  it("only accepts the exact number", async () => {
    const answers: boolean[] = []
    render(
      <ConfirmProvider>
        <Ask onAnswer={(ok) => answers.push(ok)} />
      </ConfirmProvider>,
    )
    await userEvent.click(screen.getByText("ask"))
    const accept = screen.getByRole("button", { name: "Reboot" }) as HTMLButtonElement
    expect(accept.disabled).toBe(true)
    await userEvent.type(screen.getByRole("textbox"), "2")
    expect(accept.disabled).toBe(true)
    await userEvent.type(screen.getByRole("textbox"), "1")
    await userEvent.click(accept)
    await waitFor(() => expect(answers).toEqual([true]))
  })
})
