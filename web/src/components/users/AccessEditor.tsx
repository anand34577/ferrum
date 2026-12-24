import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { ACCESS_LABELS, type AccessLevel, type UserAccess } from "@/lib/api"
import { useConnections } from "@/lib/fleet"

const DESCRIPTIONS: Record<AccessLevel, string> = {
  none: "Doesn't see the cluster at all.",
  viewer: "Sees everything except logs and certificates. Changes nothing.",
  operator: "Also starts and stops guests, opens consoles, makes, restores and deletes snapshots, runs backups and silences alerts.",
  manager: "Changes anything on the cluster, including deleting guests and opening a shell on its hosts.",
}
const LEVELS = Object.keys(ACCESS_LABELS) as AccessLevel[]

/** Sets what a non-administrator may do: one level for everything, and the
 * clusters where it is different. */
export function AccessEditor({ value, onChange }: { value: UserAccess; onChange: (next: UserAccess) => void }) {
  const { data: connections } = useConnections()

  function setConnection(id: string, level: string) {
    const next = { ...value.connections }
    if (level === "default") delete next[id]
    else next[id] = level as AccessLevel
    onChange({ ...value, connections: next })
  }

  return (
    <fieldset className="space-y-3 rounded-md border border-[var(--border)] p-3">
      <legend className="px-1 text-sm font-medium">Access</legend>
      <div className="max-w-sm space-y-1.5">
        <Label>All clusters and backup servers</Label>
        <Select value={value.default} onValueChange={(v) => onChange({ ...value, default: v as AccessLevel })}>
          <SelectTrigger><SelectValue /></SelectTrigger>
          <SelectContent>
            {LEVELS.map((l) => <SelectItem key={l} value={l}>{ACCESS_LABELS[l]}</SelectItem>)}
          </SelectContent>
        </Select>
        <p className="text-xs text-[var(--text-muted)]">{DESCRIPTIONS[value.default]} Also applies to ones added later.</p>
      </div>
      {(connections ?? []).length > 0 && (
        <div className="space-y-1.5">
          <p className="text-xs font-medium text-[var(--text-muted)]">Different for</p>
          <ul className="max-h-64 space-y-1.5 overflow-y-auto pr-1">
            {connections!.map((c) => {
              const level = value.connections[c.id]
              return (
                <li key={c.id} className="flex flex-wrap items-center gap-x-3 gap-y-1">
                  <span className="min-w-0 flex-1 basis-40 truncate text-sm">{c.name}</span>
                  <Select value={level ?? "default"} onValueChange={(v) => setConnection(c.id, v)}>
                    <SelectTrigger className="w-48" aria-label={`Access to ${c.name}`}><SelectValue /></SelectTrigger>
                    <SelectContent>
                      <SelectItem value="default">Same as above</SelectItem>
                      {LEVELS.map((l) => <SelectItem key={l} value={l}>{ACCESS_LABELS[l]}</SelectItem>)}
                    </SelectContent>
                  </Select>
                  {level && <span className="basis-full text-xs text-[var(--text-muted)]">{DESCRIPTIONS[level]}</span>}
                </li>
              )
            })}
          </ul>
        </div>
      )}
    </fieldset>
  )
}
