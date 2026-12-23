import { useMutation, useQueryClient } from "@tanstack/react-query"
import { KeyRound } from "lucide-react"
import { useState } from "react"
import { toast } from "sonner"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Checkbox } from "@/components/ui/checkbox"
import { FormError } from "@/components/ui/form-error"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { api, ApiError } from "@/lib/api"

const EMPTY = { current: "", next: "", repeat: "", revokeApiKeys: false }

/** Change your own password. Signs out every other device; this one stays. */
export function PasswordCard() {
  const queryClient = useQueryClient()
  const [form, setForm] = useState(EMPTY)

  const change = useMutation({
    mutationFn: () =>
      api.post("/auth/me/password", { currentPassword: form.current, newPassword: form.next, revokeApiKeys: form.revokeApiKeys }),
    onSuccess: () => {
      toast.success("Password changed. Your other devices have been signed out.")
      setForm(EMPTY)
      void queryClient.invalidateQueries({ queryKey: ["auth", "sessions"] })
      void queryClient.invalidateQueries({ queryKey: ["auth", "apikeys"] })
    },
    // Failure surfaces inline below, next to the fields being corrected.
  })

  const mismatch = form.repeat !== "" && form.repeat !== form.next
  const ready = form.current !== "" && form.next.length >= 8 && form.repeat === form.next

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <KeyRound className="h-4 w-4" /> Password
        </CardTitle>
        <CardDescription>Changing it signs you out everywhere except here. If you use single sign-on, change your password there instead.</CardDescription>
      </CardHeader>
      <CardContent>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault()
            if (ready && !change.isPending) change.mutate()
          }}
        >
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
            <div className="space-y-1.5">
              <Label htmlFor="current-password">Current password</Label>
              <Input id="current-password" type="password" autoComplete="current-password" value={form.current} onChange={(e) => setForm({ ...form, current: e.target.value })} />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="new-password">New password</Label>
              <Input
                id="new-password"
                type="password"
                autoComplete="new-password"
                aria-describedby="new-password-hint"
                value={form.next}
                onChange={(e) => setForm({ ...form, next: e.target.value })}
              />
              <p id="new-password-hint" className="text-xs text-[var(--text-muted)]">At least 8 characters.</p>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="repeat-password">Repeat new password</Label>
              <Input
                id="repeat-password"
                type="password"
                autoComplete="new-password"
                aria-invalid={mismatch}
                aria-describedby={mismatch ? "repeat-password-error" : undefined}
                value={form.repeat}
                onChange={(e) => setForm({ ...form, repeat: e.target.value })}
              />
              {mismatch && <p id="repeat-password-error" className="text-xs text-[var(--status-error)]">The two passwords don't match.</p>}
            </div>
          </div>
          <label className="flex items-center gap-2 text-sm">
            <Checkbox checked={form.revokeApiKeys} onCheckedChange={(v) => setForm({ ...form, revokeApiKeys: v === true })} />
            Also revoke all my API keys (do this if someone else may have had access)
          </label>
          <FormError message={change.error instanceof ApiError ? change.error.message : change.error ? "Couldn't change the password — try again." : null} />
          <Button type="submit" size="sm" loading={change.isPending} disabled={!ready}>
            Change password
          </Button>
        </form>
      </CardContent>
    </Card>
  )
}
