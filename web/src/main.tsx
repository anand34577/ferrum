import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { StrictMode } from "react"
import { createRoot } from "react-dom/client"
import { BrowserRouter, HashRouter } from "react-router-dom"
import App from "./App.tsx"
import "./index.css"
import { AuthProvider } from "./lib/auth"
import { ThemeProvider } from "./lib/theme"
import { AppToaster } from "@/components/layout/AppToaster"
import { ConfirmProvider } from "@/components/ui/confirm-dialog"
import { TooltipProvider } from "@/components/ui/tooltip"
import { TipLayer } from "@/components/ui/tip-layer"

// `vite build --mode demo` makes the public demo: the same app with every
// API call answered from an in-memory fleet (src/demo), as static files. The
// condition is a build-time constant, so none of it ends up in a real build.
// The mock has to be in place before the first request; the hash keeps
// client-side routes working on a host that only serves files.
const demo = import.meta.env.MODE === "demo"
if (demo) (await import("./demo/demoApi")).installDemoApi()
const Router = demo ? HashRouter : BrowserRouter

const queryClient = new QueryClient({
  // Realtime-by-default: every query polls unless it opts out (pass
  // `refetchInterval: false`) or sets its own tighter interval — fleet state
  // changes on its own schedule, not the viewer's, so a screen left open
  // must never just go stale. Refetch-on-focus catches the common case (the
  // tab was backgrounded past its interval) immediately on return instead of
  // waiting out the rest of the interval.
  //
  // staleTime: without one, every component that mounts re-requests data that
  // arrived moments ago — navigating Overview → Inventory → Tasks re-fetched
  // the whole fleet inventory three times in as many seconds. Five seconds
  // is well under every polling interval, so nothing on screen gets staler.
  defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: true, refetchInterval: 20_000, staleTime: 5_000 } },
})

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <AuthProvider>
        {/* Theme sits inside AuthProvider: the preference is loaded from and
            saved to the signed-in user's account in the database. */}
        <ThemeProvider>
          <ConfirmProvider>
            <TooltipProvider delayDuration={300} skipDelayDuration={200}>
              <Router>
                <App />
              </Router>
            </TooltipProvider>
          </ConfirmProvider>
          <AppToaster />
          <TipLayer />
        </ThemeProvider>
      </AuthProvider>
    </QueryClientProvider>
  </StrictMode>,
)
