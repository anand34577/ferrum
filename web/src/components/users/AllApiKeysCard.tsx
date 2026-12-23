import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import type { ColumnDef } from "@tanstack/react-table"
import { KeyRound, Trash2 } from "lucide-react"
import { useMemo } from "react"
import { toast } from "sonner"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { useConfirm } from "@/components/ui/confirm-dialog"
import { DataTable } from "@/components/ui/data-table"
import { ErrorState } from "@/components/ui/error-state"
import { Hint } from "@/components/ui/tooltip"
import { api, ApiError } from "@/lib/api"
import { formatRelativeTime } from "@/lib/utils"

// Mirrors auth.OwnedAPIKey (internal/auth/apikeys.go).
interface OwnedAPIKey {
  id: string
  name: string
  keyPrefix: string
  scope: "api" | "mcp"
  lastUsedAt?: string
  expiresAt?: string
  createdAt: string
  userId: string
  username: string
}

/** Every active API key on the instance, so an administrator can see what has
 * access and cut it off — including keys of people who can't do it themselves
 * any more. */
export function AllApiKeysCard() {
  const queryClient = useQueryClient()
  const confirm = useConfirm()
  const query = useQuery({ queryKey: ["admin", "apikeys"], queryFn: () => api.get<OwnedAPIKey[]>("/admin/apikeys") })

  const revoke = useMutation({
    mutationFn: (id: string) => api.delete(`/admin/apikeys/${id}`),
    onSuccess: () => {
      toast.success("API key revoked")
      void queryClient.invalidateQueries({ queryKey: ["admin", "apikeys"] })
    },
    onError: (err) => toast.error(err instanceof ApiError ? err.message : "Failed to revoke the key"),
  })

  async function ask(key: OwnedAPIKey) {
    const ok = await confirm({
      title: `Revoke "${key.name}"?`,
      description: `This key belongs to ${key.username}. Whatever uses it stops working immediately. This cannot be undone.`,
      confirmLabel: "Revoke key",
    })
    if (ok) revoke.mutate(key.id)
  }

  const columns = useMemo<ColumnDef<OwnedAPIKey>[]>(
    () => [
      { accessorKey: "username", header: "User" },
      {
        accessorKey: "name",
        header: "Key",
        cell: (c) => (
          <div>
            <p className="font-medium">{c.row.original.name}</p>
            <p className="font-mono text-xs text-[var(--text-muted)]">{c.row.original.keyPrefix}…</p>
          </div>
        ),
      },
      {
        accessorKey: "scope",
        header: "For",
        cell: (c) => <Badge variant={c.getValue<string>() === "mcp" ? "brand" : "outline"}>{c.getValue<string>() === "mcp" ? "MCP" : "API"}</Badge>,
      },
      {
        accessorKey: "lastUsedAt",
        header: "Last used",
        meta: { hideBelowMd: true },
        cell: (c) => <span className="text-xs text-[var(--text-muted)]">{c.getValue<string | undefined>() ? formatRelativeTime(c.getValue<string>()) : "never"}</span>,
      },
      {
        accessorKey: "expiresAt",
        header: "Expires",
        meta: { hideBelowMd: true },
        cell: (c) => <span className="text-xs text-[var(--text-muted)]">{c.getValue<string | undefined>() ? new Date(c.getValue<string>()).toLocaleDateString() : "never"}</span>,
      },
      {
        id: "actions",
        header: "",
        cell: (c) => (
          <Hint label="Revoke key">
            <Button size="icon" variant="ghost-danger" aria-label={`Revoke ${c.row.original.name} (${c.row.original.username})`} onClick={() => void ask(c.row.original)}>
              <Trash2 className="h-4 w-4" />
            </Button>
          </Hint>
        ),
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  )

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <KeyRound className="h-4 w-4" /> API keys
        </CardTitle>
        <CardDescription>Every active key on this instance. A key can do whatever its owner can.</CardDescription>
      </CardHeader>
      <CardContent>
        {query.isError ? (
          <ErrorState title="Couldn't load API keys" onRetry={query.refetch} />
        ) : (
          <DataTable
            storageKey="users-apikeys"
            columns={columns}
            data={query.data ?? []}
            loading={query.isLoading}
            searchPlaceholder="Search keys..."
            emptyMessage="Nobody has created an API key."
            pageSize={5}
          />
        )}
      </CardContent>
    </Card>
  )
}
