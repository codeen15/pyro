# Pyro

Pyro is an API client (REST, WebSocket, Socket.IO, Postman import) and load-testing
tool (stress, spike, soak, concurrency) with WASM plugins. A single Go binary runs the
engine and serves a React web UI on localhost. **Current phase: 19 (plugin trust and updates) done; next: pick from the roadmap's deferred items**
(see `docs/roadmap.md`). Product context: `PRODUCT.md`; visual system: `DESIGN.md`.

## Layout
- `cmd/pyro`: CLI (cobra): `serve` (`--team` for the team server), `init`, `import`, `export`, `run`, `load`, `agent`, `mock`, `docs`, `plugin`, `admin`, `version`
- `pkg/engine/...`: the engine, a library with no dependency on server/CLI/UI. `model/` is the shared data model;
  `engine.go` is the send pipeline (pre-processors → resolve → auth → execute → post-processors), `session.go` opens WS/SIO sessions, `socket.go` runs socket steps (connect/send/ping/close) on named connections (`Conns`); `vars/`, `auth/`, `check/` (assertions,
  extractors incl. boundary/XPath), `process/` (timers, set-variables and counter processors), `script/` (goja + pm.* shim, vendored chai), `runner/`, `report/` (run reports with masking and comparison; JUnit, JSON, CSV,
  Excel via excelize, printable run HTML, load HTML),
  `load/` (plans, executors, VUs, thresholds, script steps (`scripting.go`, goja with `pyro.*`), segments and workers for distributed runs), `metrics/` (HDR histograms,
  deltas), `agent/` (distributed load agents; the hub takes per-agent tokens through `Authenticate`, claims by id with `ClaimIDs`/`Release`, drops one with `Disconnect`), `output/` (InfluxDB, Prometheus, NDJSON/CSV live outputs), `plugin/` (wazero host; `sign.go` minisign, `source.go` sources, `catalog.go` multi-source catalogue, `indexsig.go`/`trust.go` signed index, rollback record and revocations, `check.go` update checks), `importer/{postman,openapi,har,curl,jmeter,auto}/`, `exporter/postman/`, `docs/` (HTML API reference), `mock/` (mock server from examples),
  `protocol/{httpdriver,wsdriver,sioclient}/`.
- `internal/store`: workspace persistence (YAML files, path safety, atomic writes, `Import`)
- `internal/db`: opens SQLite or PostgreSQL behind the Bun ORM; `db.Migrate` runs each store's schema steps.
  `internal/db/dbtest` gives tests a fresh database (PostgreSQL when `PYRO_TEST_POSTGRES_URL` is set).
- `internal/history`: request history, saved run reports (`reports.go`), saved load runs and cookie jars (`~/.pyro/pyro.db` locally; the team server's database)
- `internal/server`: the project REST API `/api/v1` (chi), token auth, embedded SPA. In team mode one `Server` per project,
  acting for a `Principal`. `roles.go` gives every route a minimum role (`TestEveryRouteHasARole` enforces it);
  `changes.go` adds ETags/If-Match conflicts, `tree` change events and the `OnChange` activity hook.
- `internal/team`: the team server: accounts, argon2id passwords, JWT sign-in (`jwt.go`: 15-min HS256 access tokens + hashed
  refresh tokens; HttpOnly cookies for browsers, `Authorization: Bearer` for API clients), LDAP (`ldap.go`), OpenID Connect (`oidc.go`),
  personal access tokens, password resets and the admin API (`accounts.go`, `admin.go`), CSRF, workspaces, members, invites, activity and projects.
  Tests use an in-process LDAP server (gldap) and a fake OIDC provider (`oidc_test.go`)
  (SQLite, `<data>/pyro.db`). It proxies `/api/v1/projects/{id}/*` to that project's `internal/server.Server`, and
  project folders live in `<data>/projects/<id>/`.
  Load agents: the registry (`agents.go`, `agents_store.go`, token encryption in `agentcrypto.go`) with a 15 s status prober and `/agent/v1/connect`; admin API in `admin_agents.go`.
- `internal/version`: build metadata (set via ldflags)
- `web/`: React + TS + Vite UI; `web/embed.go` embeds `web/dist`; `web/src/routes.ts` maps the open page (`useApp().selected`) to and from the URL
- `plugins/sdk/go`: Go plugin SDK (separate module); `plugins/examples/{tcp,hmac}`: example Go plugins (separate modules); `plugins/examples/redis-js`: a JavaScript example (no build);
  `plugins/runtime/js`: the JS plugin runtime (goja on wasip1, separate module; `make jsrt` builds the committed `pkg/engine/plugin/jsrt.wasm.gz`, CI checks it is current; its go.mod pins the Go version for a deterministic build, so bump it with the root go.mod)
- `docs/`: design docs (index below)
- `scripts/dist`: release builder (`make dist`); `.github/workflows`: CI, tag-triggered draft releases and the Docker image (`docker.yml`, GHCR)
- `Dockerfile`: team server image (distroless nonroot, data on `/data`; `agent` as the command runs a load agent); `scripts/docker-smoke.sh` checks it
- `deploy/`: deployment kit (Compose that pulls or builds, `.env.example`, systemd units; server and agent; `plugin-registry/` is the signed plugin catalogue repo template)
- `web/e2e`: Playwright tests against the real binary (`e2e/server.mjs` starts a mock API and `pyro serve`)

## Commands
```sh
make build        # UI build + Go binary → bin/pyro
make test         # go vet, go test ./..., UI typecheck
make dev-api      # engine on :7878, no token
make dev-ui       # Vite on :5173, proxies /api
./bin/pyro serve --open
./bin/pyro init <dir> --sample
make jsrt         # rebuild pkg/engine/plugin/jsrt.wasm.gz after changing plugins/runtime/js (commit the result)
make dist         # release archives + SHA256SUMS in dist/
make docker-smoke # build the Docker image (IMAGE=pyro:dev) and smoke-test it
cd web && npm run e2e   # browser tests (needs bin/pyro and npx playwright install chromium)
```
`go test ./...` works without building the UI (`web/dist/.gitkeep` keeps the embed valid).

## Conventions
- `pkg/engine` must never import `internal/...`.
- Request paths are relative to `collections/`, slash-separated, with no extension (`payments/orders/create`). All request kinds use `.req.yaml`; `kind` picks the driver.
- Model types carry both `yaml` and `json` tags (lowerCamel, `omitempty` for optional fields).
- Store errors are `store.ErrNotFound`, `ErrInvalidPath` and `ErrExists`; the server maps them to 404/400/409.
- Tests use in-process servers (`httptest`, `t.TempDir()` workspaces); no network. Socket.IO conformance against the
  real Node server: `pkg/engine/protocol/sioclient/testdata/server.js` + `PYRO_SIO_URL` (also `PYRO_SIO_POLLING_URL`
  for a polling-only server and `PYRO_SIO_FASTPING_URL` for keepalive; see the CI workflow).
- Killing background processes: use ports (`fuser -k PORT/tcp`) or `pgrep -f "pat[t]ern"`; a bare `pkill -f pattern`
  matches the shell running it.
- Server pushes live data over `/api/v1/events` (topics `session:<id>`, `run:<id>`, `load:<id>`); clients subscribe,
  then fetch state once and merge.
- Distributed load tests: agents send metric deltas (`metrics.SeriesDelta`), never summaries, so the controller's
  percentiles stay exact. Agent tests run in-process (`httptest` agents); `pkg/engine/load` tests use an in-memory worker.
- No CGO: dependencies must be pure Go. Builds use `CGO_ENABLED=0`.
- Database code uses Bun models and the query builder so it runs on SQLite and PostgreSQL. Schema changes are new
  `db.Migration` steps appended to the store's list; never edit old steps. Quote the reserved column `"user"` in hand-written SQL.
  Times are Unix integers. Test stores with `dbtest.Open`. CI also runs them on PostgreSQL.
- Security boundaries (see SECURITY.md): body files stay inside the workspace (`httpdriver.ResolveFile`); the server
  rejects non-loopback Host headers unless `AnyHost`; plugin index URLs must be https except on loopback.
- Plugin tests build the example plugins with `GOOS=wasip1` (needs only the Go toolchain); the plugin package under
  `-race` takes ~100 s because wazero compiles slowly with race instrumentation.
- UI: Ant Design 6 (`antd`, `@ant-design/icons`); follow `DESIGN.md` (antd components first, brand red `#cf1920`
  as `colorPrimary` in `web/src/theme.tsx`, heat swatches only on measured data). Use `App.useApp()` for
  message/modal, never alert/confirm/prompt. Icons are Hugeicons via `web/src/icons.tsx` (don't import icon packages directly). Custom CSS tokens live in
  `web/src/styles.css` (light in `:root`, dark under `:root[data-theme="dark"]`; every new colour needs both);
  heat thresholds in `web/src/heat.ts`. The impeccable design hook checks UI edits. e2e helper `pickOption`
  (`web/e2e/fixtures.ts`) drives antd Selects.
- Charts: `web/src/components/LineChart.tsx` (and the Go report) follow the dataviz rules: no dual axes, text never
  in data colours (heat shows as a swatch beside neutral text), hover readout + table view, colours `--viz-*`
  validated with the dataviz palette script against the card surface (`--iron-1`).

## Docs
**Keep the docs complete:** every change that adds or alters a user-visible feature updates the user guide
(`docs/guide/*.md`, rendered in the app's Docs page) in the same change, plus the matching reference doc below
(formats, API, CLI flags). New guide pages go in `ORDER` in `web/src/components/DocsPage.tsx` and the guide's README.
- `docs/guide/`: the user guide (how to use Pyro), bundled into the UI under **Docs**
- `docs/PRD.md`: goals, users, non-goals
- `docs/architecture.md`: components, pipeline, tech choices
- `docs/data-model.md`: workspace and YAML formats, variable scopes, auth inheritance
- `docs/api.md`: REST endpoints, event WebSocket, token auth, team server endpoints
- `docs/load-engine.md`: executors, flow DSL, metrics, thresholds
- `docs/plugins.md`: plugin kinds, ABI v1, manifest, security
- `docs/postman-import.md`: Postman mapping, `pm.*` support, import report
- `docs/docs-and-mocks.md`: collection settings UI, generated API docs, mock servers
- `docs/import-export.md`: OpenAPI/Swagger, HAR and cURL import; import into a collection; Postman export
- `docs/roadmap.md`: phases, exit criteria, risks
- `docs/releasing.md`: tagging, the release workflow, archive contents
- `SECURITY.md`: threat model by boundary; `CONTRIBUTING.md`: checks before a PR
- `docs/adr/`: architecture decision records
