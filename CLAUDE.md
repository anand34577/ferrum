# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

PVECenter is a fleet dashboard for Proxmox VE (PVE) and Proxmox Backup Server (PBS): one Go binary (module `pvecenter`) serving a REST API, console WebSocket proxy, MCP endpoint and the embedded React frontend on a single port.

## Commands

The Go build embeds `web/dist` (`web/embed.go`), which is gitignored. On a fresh clone `go build`, `go vet` and `go test ./...` fail until it exists. Either build the frontend, or, when only running Go tests, create a placeholder `web/dist/index.html`.

```bash
# Frontend (run in web/)
npm ci
npm run build                      # tsc -b && vite build -> web/dist
npm run dev                        # Vite dev server, proxies /api and /ws to localhost:8080
npm run lint                       # oxlint
npm test                           # vitest run
npx vitest run src/lib/fleet.test.ts      # one file
npx vitest run -t "name of test"          # by name

# Backend (run in repo root)
go build ./cmd/pvecenter
go run ./cmd/pvecenter -config config.example.yaml -dev    # -dev = readable debug logs
go vet ./...
go test ./...                      # CI adds -race
go test ./internal/api -run TestEveryConnectionRouteIsGuarded
```

- `PVECENTER_API=http://localhost:9090 npm run dev` points the dev proxy at another backend.
- Set `PVECENTER_TEST_POSTGRES_DSN` (a `postgres://` URL) to run the database tests against Postgres instead of SQLite. CI runs both.
- `scripts/build.sh [os/arch ...|all]` or `scripts/build.ps1` makes release archives in `dist/`. Pushing a `vX.Y.Z` tag triggers the release workflow.
- `npm run build:demo` writes to `docs/demo`, the published GitHub Pages demo. Those files are committed build output: never edit them by hand.

CI also runs `govulncheck`, `npm audit --audit-level=high`, the demo build, and a syntax check of the shell scripts.

## Backend architecture

`cmd/pvecenter/main.go` wires everything together. `internal/api/server.go` holds the `Server` struct, the entire route table (`Router()`) and the middleware; handlers live in the other `internal/api` files, grouped by area.

**Reaching Proxmox.** `internal/connections.Resolver` turns a stored connection row into an authenticated `pve.Client` or `pbs.Client`, caching logins. There must be only one resolver: background jobs take `srv.Connections()`, because a private one would not hear about edited or deleted connections and would keep using the old host. Fleet-wide pages read through `fleetCache` (`internal/api/fleet_cache.go`, 5s TTL, shared between users); mutating requests under `/connections/{id}` invalidate it.

**Background loops** started in `main.go`: the alert evaluator and the hourly lifecycle sweep (`internal/poller`), the webhook dispatcher (`internal/notify`) and the digest scheduler (`internal/digest`). Every alert goes through `raiseAlert` in `internal/poller/raise.go`. State changes are published on the in-process, best-effort `internal/events` bus, which feeds the browser's SSE stream (`/api/v1/events`) and outgoing webhooks.

**Settings** are stored in the database and edited in the admin UI, then applied to the running server (see `BootstrapSettings` and the `apply*Row` functions). `config.yaml` / `PVECENTER_*` only cover deployment basics; its `oidc` block is a first-boot seed that is ignored afterwards.

**Errors.** Use `s.writeError`: it passes upstream Proxmox 4xx messages through, hides 5xx details, and keeps an upstream 401 from reaching the browser as a 401, which the frontend treats as a signed-out session.

### Access control

Administrators can do everything. Everyone else has a level per connection: none, viewer, operator or manager (`internal/auth/access.go`). It is enforced in several places:

- `/connections/{id}/...` routes go through the `connectionAccess` middleware (`internal/api/connection_access.go`). GET needs viewer and changes need manager, unless the route is listed in `operatorChanges`. A new mutating route is therefore manager-only by default. Sensitive GETs (logs, certificates, exports) need an explicit `requireManager`.
- Endpoints that span connections must filter by hand, with `user.CanSee(id)` or, in SQL, `visibleClause`. A hidden connection must not be mentioned anywhere and is answered with 404, not 403.
- MCP tools get their client only through `mcp.Server.clientFor`, stating the level they need.

`connection_access_test.go` walks the real route table and checks the exact set of operator routes. Fleet-wide endpoints and `authz_matrix_test.go` use hand-written lists, so add new routes there.

### AI Assistant and MCP

Both use the same tool catalog in `internal/mcp`. The assistant (`internal/api/ai_chat.go`) asks the user before running any tool not listed in `lookOnlyTools` (`internal/mcp/tools.go`). When adding a tool, register its definition and handler, then classify it: `lookOnlyTools` if it only reads (also `readOnlyTools` in `tools_actions_test.go`), `operatorTools` if operators may use it. Anything unlisted counts as changing things and needs manager.

### Database

SQLite (default) and Postgres are both supported, without an ORM:

- Every schema change needs a goose migration with the same number in both `internal/store/migrations/sqlite` and `internal/store/migrations/postgres`.
- Write queries with `?` placeholders through `store.DB` / `store.Tx`, which rewrite them for Postgres. Don't use `--` comments or the JSONB `?` operators in queries.
- SQLite runs with a single open connection, so issuing another query while `rows` is still open, or using `db` inside an open transaction, deadlocks.
- Tests open databases with `storetest.Open(t)`, which is what makes them run on both. API tests use `newTestEnv` in `internal/api/api_test.go`.

Stored credentials are encrypted with `internal/secrets`. The key is the configured `secret` or, if unset, a generated `<db path>.secret` file; losing it makes them unreadable.

## Frontend architecture

React 19, TypeScript, Vite, Tailwind v4, TanStack Query and Radix-based components in `web/src/components/ui`. `@/` maps to `web/src`.

- `lib/api.ts` is the fetch wrapper plus hand-written TypeScript copies of the Go response types. Update them together with the Go structs. Code using raw `fetch` must call `notifyUnauthorized()` on a 401.
- Queries poll every 20s by default (`main.tsx`); pass `refetchInterval: false` to opt out.
- A new page needs an entry in `lib/routes.ts` (lazy loading and preloading) and a `<Route>` in `App.tsx`, with the level it requires.
- Hide controls the user can't use with `Allowed` / `useAllowed`, `ConnectionScope` and `AdminOnly` from `lib/auth.tsx`. The API still makes the real decision.
- A new dashboard widget needs its type in `lib/dashboardTypes.ts` and its component in `components/dashboard/widgetRegistry.tsx`.
- The server's Content-Security-Policy forbids inline scripts and external origins, so assets such as fonts must be bundled.
- `src/demo/demoApi.ts` replaces `window.fetch` in the demo build. Endpoints it doesn't model get a generic 200, so add a handler there when a page depends on new data.
