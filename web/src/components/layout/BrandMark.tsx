import { cn } from "@/lib/utils"

/** PVECenter's mark. Used everywhere the wordmark badge appears (sidebar,
 * login, setup) so it only needs to be designed once. */
export function BrandMark({ size = "md", className }: { size?: "md" | "lg"; className?: string }) {
  return (
    <div
      className={cn(
        "flex shrink-0 items-center justify-center border border-brand-700 bg-brand-600 font-mono leading-none font-bold tracking-tight text-white select-none",
        size === "lg"
          ? "h-11 w-11 rounded-md text-base shadow-[inset_0_1px_0_rgba(255,255,255,0.2)]"
          : "h-7 w-7 rounded-sm text-[11px] shadow-[inset_0_1px_0_rgba(255,255,255,0.16)]",
        className,
      )}
      role="img"
      aria-label="PVECenter"
    >
      PVE
    </div>
  )
}
