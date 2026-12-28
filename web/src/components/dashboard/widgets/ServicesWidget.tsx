import { Link } from "react-router-dom"
import { Badge } from "@/components/ui/badge"
import { serviceLanguage, servicesCopy, useServices, type ServiceStatus } from "@/lib/services"

export function ServiceBadges({ row, language = serviceLanguage() }: { row: ServiceStatus; language?: "en" | "ru" }) {
  const t = servicesCopy[language]
  return (
    <div className="flex flex-wrap gap-1">
      <Badge dot variant={row.health === "healthy" ? "ok" : row.health === "unhealthy" ? "error" : "default"}>{t[row.health]}</Badge>
      <Badge variant={row.updates === "ok" ? "ok" : ["update", "different"].includes(row.updates) ? "warn" : row.updates === "error" ? "error" : "default"}>
        {row.updates === "error" ? t.errorState : t[row.updates]}
      </Badge>
    </div>
  )
}

export function ServicesWidget() {
  const query = useServices()
  const t = servicesCopy[serviceLanguage()]
  if (query.isError) return <p className="text-sm text-[var(--status-error)]">{t.error}</p>
  if (query.isLoading) return <p className="text-sm text-[var(--text-muted)]">{t.loading}</p>
  const rows = query.data ?? []
  return <div className="flex h-full flex-col gap-2">
    {rows.length === 0 && <p className="text-sm text-[var(--text-muted)]">{t.empty}</p>}
    <div className="min-h-0 flex-1 space-y-2 overflow-auto">
      {rows.map(row => <div key={row.id} className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--border)] pb-2">
        <div className="min-w-0"><span className="text-sm font-medium">{row.name}</span><div className="text-xs text-[var(--text-muted)]">{row.installed ?? "—"}</div></div>
        <ServiceBadges row={row} />
      </div>)}
    </div>
    <Link to="/services" className="text-sm text-brand-600 dark:text-brand-400 hover:underline">{t.view}</Link>
  </div>
}
