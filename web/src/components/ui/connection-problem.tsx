import { useId, useState } from "react"
import { cn } from "@/lib/utils"

/** Says why a host can't be reached in plain words, with the original error
 * one click away for whoever has to fix it. */
export function ConnectionProblem({ message, detail, className }: { message: string; detail?: string; className?: string }) {
  const [open, setOpen] = useState(false)
  const id = useId()
  const hasDetail = !!detail && detail !== message
  return (
    <div className={cn("min-w-0 text-xs", className)}>
      <p className="text-[var(--text-muted)]">
        {message}{" "}
        {hasDetail && (
          <button
            type="button"
            className="inline-flex min-h-6 items-center underline underline-offset-2 hover:text-[var(--text)]"
            aria-expanded={open}
            aria-controls={id}
            onClick={() => setOpen((o) => !o)}
          >
            {open ? "Hide technical details" : "Technical details"}
          </button>
        )}
      </p>
      {hasDetail && open && (
        <p id={id} className="mt-1 break-words rounded-md bg-[var(--bg-muted)] px-2 py-1.5 font-mono">
          {detail}
        </p>
      )}
    </div>
  )
}
