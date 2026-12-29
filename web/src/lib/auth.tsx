import { useQuery, useQueryClient } from "@tanstack/react-query"
import { createContext, type ReactNode, useContext, useEffect, useMemo } from "react"
import { type AccessLevel, api, ApiError, onUnauthorized, type User } from "./api"

interface AuthState {
  user: User | null
  needsSetup: boolean
  loading: boolean
  refresh: () => void
  /** Clears local auth state deterministically — does not wait for (or
   * depend on) a subsequent /auth/me round trip. See the comment above
   * signOut's body for why that matters. */
  signOut: () => void
}

const AuthContext = createContext<AuthState | null>(null)

export function AuthProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient()

  const setupQuery = useQuery({
    queryKey: ["auth", "setup-status"],
    queryFn: () => api.get<{ needsSetup: boolean }>("/auth/setup-status"),
  })

  const meQuery = useQuery({
    queryKey: ["auth", "me"],
    queryFn: () => api.get<User>("/auth/me"),
    enabled: setupQuery.data?.needsSetup === false,
    retry: false,
    throwOnError: (err) => !(err instanceof ApiError && err.status === 401),
  })

  // signOut is the one place that actually clears local auth state — both
  // the explicit "Sign out" button and the 401 handler below funnel through
  // it, so there's exactly one code path to get right instead of two that
  // can drift.
  //
  // React Query keeps a query's last-good `data` around through a *failed*
  // refetch (only a new *successful* fetch, or removing the query from the
  // cache, replaces it) — invalidateQueries()'s "revalidate in the
  // background" model assumes the stale data is still fine to show while
  // that happens. That assumption is wrong for auth: after logout, the
  // stale "signed in as X" is never fine to keep showing, so this pins
  // ["auth","me"] to null directly instead of waiting for a refetch to 401
  // and hoping the cache update lands before the next render.
  function signOut() {
    // Only drop non-auth data here — clearing ["auth","setup-status"] too
    // (queryClient.clear() did) forces AuthProvider's own setup-status query
    // to refetch, which flips `loading` back to true while it's in flight.
    // That stranded the user on a loading (or failed-refetch) screen instead
    // of jumping straight to the Login page below.
    queryClient.removeQueries({ predicate: (query) => query.queryKey[0] !== "auth" })
    queryClient.setQueryData(["auth", "me"], null)
  }

  // A 401 on any API call while we believed we were logged in means the
  // session expired (or was revoked) mid-use — same cleanup as an explicit
  // sign-out. A 401 with no cached user is the normal signed-out state (the
  // initial /auth/me probe); reacting to that would loop forever.
  useEffect(
    () =>
      onUnauthorized(() => {
        if (queryClient.getQueryData<User>(["auth", "me"])) {
          signOut()
        }
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [queryClient],
  )

  // Memoized so unrelated re-renders of the provider don't re-render every
  // useAuth consumer (the refresh/signOut closures are stable across renders).
  const value = useMemo<AuthState>(
    () => ({
      user: meQuery.data ?? null,
      needsSetup: setupQuery.data?.needsSetup ?? false,
      loading: setupQuery.isLoading || (setupQuery.data?.needsSetup === false && meQuery.isLoading),
      refresh: () => {
        queryClient.invalidateQueries({ queryKey: ["auth"] })
      },
      signOut,
    }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [meQuery.data, meQuery.isLoading, setupQuery.data?.needsSetup, setupQuery.isLoading, queryClient],
  )

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

const RANK: Record<AccessLevel, number> = { none: 0, viewer: 1, operator: 2, manager: 3 }

/** What a user may do on one connection — or, without an id, the most they
 * may do anywhere. The API decides for real (internal/auth/access.go); this
 * is for not showing controls that could only fail. */
// eslint-disable-next-line react/only-export-components
export function isAllowed(user: User | null | undefined, needs: AccessLevel, connId?: string): boolean {
  if (!user) return false
  if (user.isAdmin) return true
  const access = user.access ?? { default: "viewer", connections: {} }
  const levels = connId === undefined ? [access.default, ...Object.values(access.connections)] : [access.connections[connId] ?? access.default]
  return levels.some((level) => RANK[level] >= RANK[needs])
}

const ScopeContext = createContext<string | undefined>(undefined)

/** Says which connection the controls inside belong to, so a button can just
 * state the level it needs. */
export function ConnectionScope({ id, children }: { id: string; children: ReactNode }) {
  return <ScopeContext.Provider value={id}>{children}</ScopeContext.Provider>
}

/** Whether the signed-in user has a level on `connId`, on the surrounding
 * ConnectionScope, or — with neither — on any connection. False rather than
 * a throw without a provider, so shared UI components can call it anywhere. */
// eslint-disable-next-line react/only-export-components
export function useAllowed(needs: AccessLevel, connId?: string): boolean {
  const scope = useContext(ScopeContext)
  return isAllowed(useContext(AuthContext)?.user, needs, connId ?? scope)
}

/** Renders its children for users with the given level. */
export function Allowed({ needs, connId, children }: { needs: AccessLevel; connId?: string; children: ReactNode }) {
  return useAllowed(needs, connId) ? <>{children}</> : null
}

/** For PVECenter's own settings: connections, users, alert rules, webhooks. */
// eslint-disable-next-line react/only-export-components
export function useIsAdmin(): boolean {
  return useContext(AuthContext)?.user?.isAdmin ?? false
}

/** Renders its children for administrators only. */
export function AdminOnly({ children }: { children: ReactNode }) {
  return useIsAdmin() ? <>{children}</> : null
}

// Provider and its consumer hook live in one file on purpose (React's context
// pattern); splitting the hook out would churn every consumer file for no
// runtime gain.
// eslint-disable-next-line react/only-export-components
export function useAuth() {
  const ctx = useContext(AuthContext)
  if (!ctx) throw new Error("useAuth must be used within AuthProvider")
  return ctx
}
