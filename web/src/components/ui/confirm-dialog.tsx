import { AlertTriangle } from "lucide-react"
import { createContext, type ReactNode, useCallback, useContext, useRef, useState } from "react"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"

export interface ConfirmOptions {
  title: string
  description?: ReactNode
  /** Label for the confirming action. Default "Confirm". */
  confirmLabel?: string
  cancelLabel?: string
  /** Renders the confirm button in the destructive style. Default true —
   * most confirms in this app guard irreversible actions. */
  destructive?: boolean
  /** Text the user has to type before the confirm button works — for actions
   * whose reach is easy to misjudge, such as stopping a large selection. */
  requireText?: string
}

type ConfirmFn = (options: ConfirmOptions) => Promise<boolean>

const ConfirmContext = createContext<ConfirmFn | null>(null)

/** App-wide replacement for `window.confirm`: `if (await confirm({ title: "Delete connection?" })) …`.
 * Focus lands on Cancel (the safe choice), Escape/overlay click also cancel.
 * `destructive` defaults to true (red icon, destructive button) since most
 * confirms here guard real data loss — pass `destructive: false` for a
 * confirm that doesn't lose anything, so it doesn't read as more alarming
 * than it is. */
export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false)
  const [options, setOptions] = useState<ConfirmOptions | null>(null)
  const [typed, setTyped] = useState("")
  const resolveRef = useRef<((ok: boolean) => void) | null>(null)

  const confirm = useCallback<ConfirmFn>((opts) => {
    setOptions(opts)
    setTyped("")
    setOpen(true)
    return new Promise<boolean>((resolve) => {
      resolveRef.current?.(false) // an interrupted previous confirm counts as cancelled
      resolveRef.current = resolve
    })
  }, [])

  const settle = useCallback((ok: boolean) => {
    setOpen(false)
    resolveRef.current?.(ok)
    resolveRef.current = null
  }, [])

  const destructive = options?.destructive ?? true

  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      <Dialog open={open} onOpenChange={(next) => !next && settle(false)}>
        <DialogContent className="max-w-md">
          <div className="flex gap-3.5">
            {destructive && (
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-[color-mix(in_oklab,var(--status-error)_12%,transparent)]">
                <AlertTriangle className="h-4.5 w-4.5 text-[var(--status-error)]" aria-hidden />
              </div>
            )}
            <div className="min-w-0 flex-1">
              <DialogTitle>{options?.title}</DialogTitle>
              {options?.description && <DialogDescription className="mt-1">{options.description}</DialogDescription>}
              {options?.requireText && (
                <div className="mt-3 space-y-1.5">
                  <Label htmlFor="confirm-text">
                    Type <span className="font-mono font-semibold">{options.requireText}</span> to continue
                  </Label>
                  <Input id="confirm-text" value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" className="w-40" />
                </div>
              )}
            </div>
          </div>
          <DialogFooter className="mt-5">
            <Button variant="secondary" autoFocus onClick={() => settle(false)}>
              {options?.cancelLabel ?? "Cancel"}
            </Button>
            <Button
              variant={destructive ? "destructive" : "default"}
              disabled={!!options?.requireText && typed.trim() !== options.requireText}
              onClick={() => settle(true)}
              data-testid="confirm-accept"
            >
              {options?.confirmLabel ?? "Confirm"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </ConfirmContext.Provider>
  )
}

// Provider and its consumer hook live in one file on purpose (React's context
// pattern); splitting the hook out would churn every caller for no runtime gain.
// eslint-disable-next-line react/only-export-components
export function useConfirm(): ConfirmFn {
  const ctx = useContext(ConfirmContext)
  if (!ctx) throw new Error("useConfirm must be used within ConfirmProvider")
  return ctx
}
