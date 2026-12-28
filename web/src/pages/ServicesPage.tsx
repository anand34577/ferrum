import { useMutation, useQueryClient } from "@tanstack/react-query"
import { ExternalLink, RefreshCw, Server } from "lucide-react"
import { useState } from "react"
import { Link } from "react-router-dom"
import { toast } from "sonner"
import { ServiceBadges } from "@/components/dashboard/widgets/ServicesWidget"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { useConfirm } from "@/components/ui/confirm-dialog"
import { api, ApiError } from "@/lib/api"
import { guestPath, safeServiceLink, saveServiceLanguage, serviceLanguage, servicesCopy, useServices, type ServiceAction, type ServiceStatus } from "@/lib/services"

export function ServicesPage() {
  const [language, setLanguage] = useState(serviceLanguage)
  const t = servicesCopy[language]
  const query = useServices()
  const client = useQueryClient()
  const confirm = useConfirm()
  const label = (action: ServiceAction) => action === "update" ? t.install : t[action]
  const action = useMutation({
    mutationFn: ({ id, action }: { id: string; action: ServiceAction }) => api.post("/services/" + encodeURIComponent(id) + "/actions/" + encodeURIComponent(action), {}),
    onSuccess: () => { toast.success(t.accepted); void client.invalidateQueries({ queryKey: ["services"] }) },
    onError: (error) => toast.error(error instanceof ApiError && error.status === 409 ? t.busy : t.errorState),
  })
  const run = async (row: ServiceStatus, name: ServiceAction) => {
    if (!await confirm({ title: label(name) + " · " + row.name, description: t.warning, confirmLabel: t.confirm, cancelLabel: t.cancel, destructive: ["stop", "restart", "update"].includes(name) })) return
    action.mutate({ id: row.id, action: name })
  }
  const rows = query.data ?? []
  const busy = action.isPending || rows.some(row => row.operation?.outcome === "running")
  const format = (date?: string) => date ? new Date(date).toLocaleString(language === "ru" ? "ru-RU" : "en-US") : t.noTime

  return <div className="space-y-5">
    <div className="flex flex-wrap items-start justify-between gap-3">
      <div><h1 className="text-2xl font-semibold">{t.title}</h1><p className="text-sm text-[var(--text-muted)]">{t.description}</p></div>
      <div className="flex items-center gap-2">
        <Button size="sm" variant="secondary" onClick={() => { const next = language === "ru" ? "en" : "ru"; saveServiceLanguage(next); setLanguage(next) }} aria-label="English / Русский">{language === "ru" ? "EN" : "RU"}</Button>
        <Button size="sm" variant="secondary" disabled={query.isFetching} onClick={() => void query.refetch()}><RefreshCw className="h-4 w-4" />{t.refresh}</Button>
      </div>
    </div>
    {query.isError ? <p role="alert" className="text-[var(--status-error)]">{t.error}</p> : query.isLoading ? <p>{t.loading}</p> : rows.length === 0 ? <p className="text-[var(--text-muted)]">{t.empty}</p> :
      <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
        {rows.map(row => {
          const guest = guestPath(row)
          const link = safeServiceLink(row.link)
          return <Card key={row.id} className="min-w-0">
            <CardHeader><CardTitle className="break-all">{row.name}</CardTitle><ServiceBadges row={row} language={language} /></CardHeader>
            <CardContent className="space-y-3">
              <dl className="grid grid-cols-2 gap-3 text-sm">
                <div><dt className="text-xs text-[var(--text-muted)]">{t.installed}</dt><dd className="break-all font-mono">{row.installed ?? "—"}</dd></div>
                <div><dt className="text-xs text-[var(--text-muted)]">{t.latest}</dt><dd className="break-all font-mono">{row.latest ?? "—"}</dd></div>
                <div><dt className="text-xs text-[var(--text-muted)]">{t.healthCheck}</dt><dd>{format(row.checkedAt)}{row.checkedAt && <span className="block text-xs">{row.latencyMs} ms</span>}</dd></div>
                <div><dt className="text-xs text-[var(--text-muted)]">{t.versionCheck}</dt><dd>{format(row.versionsCheckedAt)}</dd></div>
              </dl>
              <div className="flex flex-wrap gap-3 text-sm text-brand-600 dark:text-brand-400">
                {link && <a className="inline-flex items-center gap-1 hover:underline" href={link} target="_blank" rel="noopener noreferrer"><ExternalLink className="h-4 w-4" />{t.open}</a>}
                {guest && <Link className="inline-flex items-center gap-1 hover:underline" to={guest}><Server className="h-4 w-4" />{t.guest} #{row.guestId}</Link>}
              </div>
              {row.actions.length > 0 && <div className="flex flex-wrap gap-2 border-t border-[var(--border)] pt-3">
                {row.actions.map(name => <Button key={name} adminOnly size="sm" variant="secondary" disabled={busy} onClick={() => void run(row, name)}>{label(name)}</Button>)}
              </div>}
              {row.operation && <div role="status" className="text-xs text-[var(--text-muted)]">{label(row.operation.action)}: {t[row.operation.outcome]} · {format(row.operation.finishedAt ?? row.operation.startedAt)}</div>}
            </CardContent>
          </Card>
        })}
      </div>
    }
  </div>
}
