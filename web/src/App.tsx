import { Suspense, useEffect, type ReactNode, type ReactElement } from "react"
import { Compass } from "lucide-react"
import { Link, Navigate, Route, Routes, useLocation, useNavigate } from "react-router-dom"
import { useQuery } from "@tanstack/react-query"
import { toast } from "sonner"
import { AppShell } from "@/components/layout/AppShell"
import { PageTransition } from "@/components/layout/PageTransition"
import { Button } from "@/components/ui/button"
import { EmptyState } from "@/components/ui/empty-state"
import { ErrorBoundary } from "@/components/ui/error-boundary"
import { PageHeader } from "@/components/ui/page-header"
import { CardSkeleton } from "@/components/ui/skeleton"
import { type AccessLevel, api, onErrorCode } from "@/lib/api"
import { isAllowed, useAuth } from "@/lib/auth"
import { pages } from "@/lib/routes"
import { SetupPage } from "@/pages/SetupPage"
import { LoginPage } from "@/pages/LoginPage"
import { ConsolePage } from "@/pages/ConsolePage"

const {
  "/": OverviewPage,
  "/dashboard": DashboardPage,
  "/inventory": InventoryPage,
  "/services": ServicesPage,
  "/nodes": NodeDetailPage,
  "/topology": TopologyPage,
  "/storage": StoragePage,
  "/pbs": PBSPage,
  "/pools": PoolsPage,
  "/backups": BackupsPage,
  "/ha": HAPage,
  "/cluster": ClusterPage,
  "/firewall": FirewallPage,
  "/alerts": AlertsPage,
  "/tasks": TasksPage,
  "/ai-assistant": AIAssistantPage,
  "/bulk-operations": BulkOperationsPage,
  "/webhooks": WebhooksPage,
  "/connections": ConnectionsPage,
  "/users": UsersPage,
  "/audit": AuditPage,
  "/settings": SettingsPage,
  "/profile": ProfilePage,
} = pages

function PageFallback() {
  return (
    <div className="space-y-3" aria-busy>
      <CardSkeleton />
      <div className="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3">
        {Array.from({ length: 3 }).map((_, i) => (
          <CardSkeleton key={i} />
        ))}
      </div>
    </div>
  )
}

// Suspense sits INSIDE the animated route element so the skeleton fallback
// fades in with the page rather than popping in ahead of it.
function route(element: ReactElement, needs?: "admin" | AccessLevel): ReactNode {
  return (
    <PageTransition>
      {needs ? (
        <Require level={needs}>
          <Suspense fallback={<PageFallback />}>{element}</Suspense>
        </Require>
      ) : (
        <Suspense fallback={<PageFallback />}>{element}</Suspense>
      )}
    </PageTransition>
  )
}

/** Route-level guard mirroring the API: people without the right level are
 * redirected instead of landing on pages whose data calls are refused. */
function Require({ level, children }: { level: "admin" | AccessLevel; children: ReactNode }) {
  const { user } = useAuth()
  const ok = level === "admin" ? user?.isAdmin : isAllowed(user, level)
  return ok ? <>{children}</> : <Navigate to="/" replace />
}

// Which account's landing page has been used since this page was loaded or
// they signed in. Module state, not a ref: HomeRoute unmounts on every
// navigation, and that is exactly what this has to survive.
let landedFor: string | null = null

/** The "/" route: Fleet Overview — except on arrival, when it sends the
 * account to its chosen landing page (or the org-wide default). Only on
 * arrival: "Fleet Overview" in the sidebar is this same path, and redirecting
 * every visit made that page unreachable for anyone with a landing page set.
 * Shares the ["auth","preferences"] query with ThemeProvider, so this costs
 * no extra request. */
function HomeRoute() {
  const { user } = useAuth()
  const query = useQuery({
    queryKey: ["auth", "preferences"],
    queryFn: () => api.get<{ landingPage?: string }>("/auth/me/preferences"),
    staleTime: 60_000,
  })
  const landing = query.data?.landingPage
  const arriving = landedFor !== user?.id
  useEffect(() => {
    if (query.isFetched) landedFor = user?.id ?? null
  }, [query.isFetched, user?.id])
  if (arriving && query.isLoading) return <PageFallback />
  if (arriving && landing && landing !== "/") return <Navigate to={landing} replace />
  return <OverviewPage />
}

function NotFoundPage() {
  const { pathname } = useLocation()
  return (
    <div className="space-y-4">
      <PageHeader title="Page not found" icon={Compass} />
      <EmptyState
        icon={Compass}
        title={`Nothing in Ferrum lives at ${pathname}`}
        description="The link may be old or mistyped."
        action={
          <Link to="/">
            <Button>Go to Fleet Overview</Button>
          </Link>
        }
      />
    </div>
  )
}

/** A blocked-by-2FA-policy response (see requireTOTPEnrolled server-side)
 * sends the admin straight to Profile & Security to enroll, instead of a
 * wall of per-page error states across the app. */
function useEnforceTOTPEnrollment() {
  const navigate = useNavigate()
  const location = useLocation()
  useEffect(
    () =>
      onErrorCode((code) => {
        if (code === "totp_required" && location.pathname !== "/profile") {
          toast.error("Your administrator requires two-factor authentication — enable it below to continue.")
          navigate("/profile")
        }
      }),
    [navigate, location.pathname],
  )
}

export default function App() {
  const { user, needsSetup, loading } = useAuth()
  const location = useLocation()
  useEnforceTOTPEnrollment()
  const signedOut = !loading && !user
  useEffect(() => {
    // Anywhere else counts as having arrived, too: opening /inventory and
    // then clicking Fleet Overview must show Fleet Overview.
    if (signedOut) landedFor = null
    else if (user && location.pathname !== "/") landedFor = user.id
  }, [signedOut, user, location.pathname])

  if (loading) {
    return (
      <div className="flex h-full items-center justify-center p-8" aria-busy>
        <div className="w-full max-w-3xl space-y-3">
          <CardSkeleton />
          <CardSkeleton />
        </div>
      </div>
    )
  }

  if (needsSetup) return <SetupPage />
  if (!user) return <LoginPage />

  // The console is a fullscreen, chrome-free view — it must not be wrapped
  // in the sidebar/topbar AppShell like every other authenticated route.
  if (location.pathname === "/console") return <ConsolePage />

  return (
    <AppShell>
      {/* Keyed by path: navigating away from a broken page clears the
          boundary, instead of trapping the user on the fallback forever. */}
      <ErrorBoundary key={location.pathname}>
        <Routes location={location} key={location.pathname}>
          <Route path="/" element={route(<HomeRoute />)} />
          <Route path="/dashboard" element={route(<DashboardPage />)} />
          <Route path="/inventory" element={route(<InventoryPage />)} />
          <Route path="/services" element={route(<ServicesPage />)} />
          <Route path="/nodes/:connId/:node" element={route(<NodeDetailPage />)} />
          <Route path="/topology" element={route(<TopologyPage />)} />
          <Route path="/storage" element={route(<StoragePage />)} />
          <Route path="/pbs" element={route(<PBSPage />)} />
          <Route path="/pools" element={route(<PoolsPage />)} />
          <Route path="/backups" element={route(<BackupsPage />)} />
          <Route path="/ha" element={route(<HAPage />)} />
          <Route path="/cluster" element={route(<ClusterPage />, "manager")} />
          <Route path="/firewall" element={route(<FirewallPage />)} />
          <Route path="/alerts" element={route(<AlertsPage />)} />
          <Route path="/tasks" element={route(<TasksPage />)} />
          <Route path="/ai-assistant" element={route(<AIAssistantPage />)} />
          <Route path="/bulk-operations" element={route(<BulkOperationsPage />, "operator")} />
          <Route path="/webhooks" element={route(<WebhooksPage />, "admin")} />
          <Route path="/connections" element={route(<ConnectionsPage />, "admin")} />
          <Route path="/users" element={route(<UsersPage />, "admin")} />
          <Route path="/audit" element={route(<AuditPage />, "admin")} />
          <Route path="/settings" element={route(<SettingsPage />, "admin")} />
          <Route path="/profile" element={route(<ProfilePage />)} />
          <Route path="*" element={route(<NotFoundPage />)} />
        </Routes>
      </ErrorBoundary>
    </AppShell>
  )
}
