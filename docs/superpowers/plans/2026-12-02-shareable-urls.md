# Shareable Page Addresses Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every web UI screen has its own address; opening it shows that screen, and Back/Forward move between screens.

**Architecture:** The UI already picks the screen from one string, `useApp().selected` (`web/src/store.ts`). A new pure module maps `selected` ⇄ path. `select()` pushes the path; a `popstate` listener sets `selected` from the path; on load the path wins over the remembered page. No router library, no server change (the SPA handler already serves unknown paths).

**Tech Stack:** React 19 + TypeScript, zustand store, antd 6, Playwright (tests can import `../src/*.ts` directly; there is no other JS unit runner).

**Spec:** `docs/superpowers/specs/2026-12-02-shareable-urls-design.md`

## Global Constraints
- No new dependencies (no router library).
- Team server project prefix: `/p/<project>`; `/projects`, `/workspaces/<id>`, `/admin`, `/account` never take it.
- Never produce paths under `/api`, `/oauth2`, `/invite`, `/reset`, `/agent`.
- Each path segment is `encodeURIComponent`-ed separately; slashes in request paths stay slashes.
- `history:*` selections and import results get no address (the address bar keeps its current path, no push).
- antd components, Hugeicons via `web/src/icons.tsx`, `App.useApp()` for messages (CLAUDE.md UI rules).
- Docs updated in the same change (`docs/guide/*.md`, `docs/architecture.md`).
- Do not commit; the user commits on request (branch `shareable-urls`).

## Review Focus
1. Names with spaces, `%`, `#`, `?` or unicode (a request named `orders #2`, a load test `Peak 50%`) must round-trip through the address bar. → Task 1 round-trip test.
2. Reloading a deep link on the team server must keep the page, not fall back to the project root (`main.tsx` currently rewrites the URL to `/p/<id>` when it doesn't match). → Task 2 e2e "reload keeps the page (team)".
3. A stale or hand-typed address (`/load-tests/gone`, `/nonsense`) must not show a blank main area or throw console errors (fixtures fail tests on console errors). → Task 3 e2e.
4. Clicking the already-open item must not stack duplicate history entries (Back would appear to do nothing). → Task 2 e2e back/forward asserts exact steps.
5. The local session token in `?token=` on first open must still be consumed and stripped (`api.ts:877`) before/independently of the path sync. → Task 2 keeps the query string out of route parsing; covered by existing `app.spec.ts` passing.

---

### Task 1: The address mapping

**Files:**
- Create: `web/src/routes.ts`
- Test: `web/e2e/routes.spec.ts`

**Interfaces:**
- Produces:
  - `toPath(selected: string | null, project: string | null): string | null` — `null` means "no address" (history entries).
  - `fromPath(pathname: string): { project: string | null; selected: string | null; known: boolean }` — `known: false` for a path that matches no route (selected `null`).

Mapping (from the spec): request/collection/folder `<path>` → `/requests/<path>`; `run:<p>` → `/runs/<p>`; `load:new` → `/load-tests/new`; `load:<n>` → `/load-tests/<n>`; `loadrun:<id>` → `/load-runs/<id>`; `compare:<a>:<b>` → `/compare/<a>/<b>`; `reports` / `report:<id>`; `docs` / `docs:<page>`; `vars:<target>` → `/variables/<target>` (target may contain `:` e.g. `env:Staging`; encode as one segment); `settings:<path>` → `/settings/<path>`; `cookies`; `import`; `plugins:install` → `/plugins/install`; `plugin:<n>` → `/plugins/<n>`; `projects`, `workspace:<id>` → `/workspaces/<id>`, `admin`, `account` (unprefixed); `null` → `/` or `/p/<project>`. A plugin literally named `install` is not reachable by address — acceptable, note it in a comment.

- [ ] **Step 1: Write the failing tests** in `web/e2e/routes.spec.ts` (`import { test, expect } from "@playwright/test"`; no page needed):
  - `round-trips every page kind`: for each of `["payments/orders/create", "run:payments", "load:new", "load:Peak 50%", "loadrun:abc", "compare:a1:b2", "reports", "report:r1", "docs", "docs:getting-started", "vars:globals", "vars:env:Staging", "settings:payments/orders", "cookies", "import", "plugins:install", "plugin:tcp", "orders #2/ä?"]`, and project `null` and `"p1"`: `expect(fromPath(toPath(s, p)!)).toEqual({ project: p, selected: s, known: true })`.
  - `request paths keep their slashes`: `toPath("payments/orders/create", null) === "/requests/payments/orders/create"`; `toPath("load:a b", "p 1") === "/p/p%201/load-tests/a%20b"`.
  - `team pages take no project`: `toPath("admin", "p1") === "/admin"`; `fromPath("/workspaces/w1")` → `{ project: null, selected: "workspace:w1", known: true }`.
  - `no address for history`: `toPath("history:42", "p1") === null`.
  - `roots and unknown paths`: `fromPath("/")` → `{project:null, selected:null, known:true}`; `fromPath("/p/p1")` → `{project:"p1", selected:null, known:true}`; `fromPath("/nonsense")` → `{project:null, selected:null, known:false}`; `fromPath("/p/p1/nonsense").known === false`; trailing slash `/reports/` equals `/reports`.

- [ ] **Step 2: Run to verify it fails**
  Run: `cd web && npx playwright test e2e/routes.spec.ts` — Expected: FAIL, cannot resolve `../src/routes`.

- [ ] **Step 3: Implement `toPath` and `fromPath` in `web/src/routes.ts`** as a table of `{ prefix: string (selected prefix), path: string, team?: boolean }` scanned in order (longest/specific first: `load:new` before `load:`, `plugins:install` before `plugin:`), with the plain request path as the fallback for `toPath` and `/requests/` for `fromPath`.

- [ ] **Step 4: Run to verify it passes** — same command, Expected: all PASS. Also `npm run typecheck` passes.

---

### Task 2: Keep the address bar and the open page in step

**Files:**
- Modify: `web/src/store.ts` (`select`, `setStorageScope`, initial `selected`)
- Modify: `web/src/App.tsx` (remove `useReportLink`; add `useAddressSync`)
- Modify: `web/src/main.tsx:57` (keep the deep path when its project is the chosen one)
- Test: `web/e2e/links.spec.ts`

**Interfaces:**
- Consumes: `toPath`, `fromPath` (Task 1); `projectFromURL()` (`web/src/team.ts`).
- Produces: `select(path, opts?: { replace?: boolean; fromAddress?: boolean })` on the store. `fromAddress` sets state without touching history; `replace` uses `replaceState`. Existing callers keep `select(x)`.

Behaviour: `select` computes `toPath(next, projectFromURL())`; if `null` do nothing to history; if equal to `location.pathname` do nothing; else `pushState` (keep `location.search`/`hash` out — the token is already stripped by `api.ts`). `useAddressSync` (in `App.tsx`) on mount: `fromPath(location.pathname)`; if it has a `selected` → `select(s, {fromAddress:true})`; if root → write the remembered page's path with `replace`; if `known:false` → show Task 3's not-found page. On `popstate` → `select(fromPath(...).selected, {fromAddress:true})`. `main.tsx:57` already rewrites the URL only when the chosen project differs from the one in the address, so a matching deep path survives; keep that, and update its comment (it now covers every page, not just reports). `setStorageScope` must not overwrite a `selected` that came from the address.

- [ ] **Step 1: Write the failing e2e tests** in `web/e2e/links.spec.ts` (local server at baseURL; team server at `http://127.0.0.1:7892` as in `team.spec.ts`):
  - `opening a page changes the address`: open a collection request from the sidebar → `expect(page).toHaveURL(/\/requests\/.+/)`; open Reports → `/reports`; open Docs → `/docs`.
  - `deep link opens the page`: `page.goto("/docs/getting-started")` → the getting-started heading is visible; `page.goto("/reports")` → Reports heading visible.
  - `back and forward`: open Docs, then Reports, then a request; `goBack()` → URL `/reports` and Reports visible; `goBack()` → `/docs`; `goForward()` → `/reports`. Click Reports twice before `goBack()` → still lands on `/docs` (no duplicate entry).
  - `reload keeps the page (team)`: signed-up user opens Reports in their project → URL `/p/<id>/reports`; `page.reload()` → same URL, Reports visible.
  - `old report links still work`: create a run report (as `app.spec.ts`/reports tests do) and `goto("/reports/<id>")` → report page visible and the URL stays `/reports/<id>`.

- [ ] **Step 2: Run to verify they fail** — `make build && cd web && npx playwright test e2e/links.spec.ts`; Expected: FAIL on URL assertions.

- [ ] **Step 3: Implement** the store change, `useAddressSync`, and remove `useReportLink`.

- [ ] **Step 4: Run** `make build && cd web && npx playwright test e2e/links.spec.ts e2e/app.spec.ts e2e/team.spec.ts` — Expected: all PASS (existing suites guard the token and project switching).

---

### Task 3: Not-found and no-access pages

**Files:**
- Create: `web/src/components/NotFound.tsx`
- Modify: `web/src/App.tsx` (unknown path), `web/src/components/LoadTest.tsx` (`LoadTestPage`), `LoadRun.tsx` (`LoadRunPage`), `Plugins.tsx` (`PluginPage`), `RunnerView.tsx`, `DocsPage.tsx` (unknown page), `Team.tsx` (`WorkspacePage`), `web/src/main.tsx` (`chooseProject`)
- Test: `web/e2e/links.spec.ts`

**Interfaces:**
- Produces: `NotFound({ title: string, back: { label: string; to: string | null } })` — antd `Result status="404"`, a button that calls `select(back.to)`. `ReportPage` and the request `Workspace` already handle missing items; leave them.
- `main.tsx`: when `projectFromURL()` names a project not in `me`, render a `NoAccessPage` (antd `Result status="403"`, title "You don't have access to this project", button "Open my projects" → `/`), instead of `chooseProject`'s silent fallback.

Copy: titles "This load test doesn't exist", "This load run isn't available", "No plugin called <name> is installed", "This collection doesn't exist", "There's no such docs page", "This page doesn't exist" (unknown path, back "Home" → `null`).

- [ ] **Step 1: Write the failing e2e tests** (append to `links.spec.ts`):
  - `missing items show not found`: `goto("/load-tests/gone")`, `/load-runs/gone`, `/plugins/gone`, `/docs/gone`, `/nonsense` → each shows its title from the copy list and a back button; no console errors (fixture).
  - `project without access`: user A creates a project; user B (separate context) opens `/p/<A's id>/reports` → "You don't have access to this project" visible; "Open my projects" leads to B's own project.

- [ ] **Step 2: Run to verify they fail** — `npx playwright test e2e/links.spec.ts -g "not found|access"`; Expected: FAIL.

- [ ] **Step 3: Implement** `NotFound`, use it in each listed page's error/404 branch (match `ApiError` status 404 where the page has a query; `DocsPage` checks its page list), and `NoAccessPage` in `main.tsx`.

- [ ] **Step 4: Run** `make build && cd web && npx playwright test` — Expected: the whole browser suite PASS. Then `make test` PASS.

---

### Task 4: Docs

**Files:**
- Modify: `docs/guide/getting-started.md` (or the guide page that explains navigation; pick the one that does) — section "Sharing links": the address bar names the open page; copy it to share; team links include the project and work for project members; others see "no access"; history items and import results have no link; Back/Forward.
- Modify: `docs/guide/team.md` (if present) — one line pointing to that section.
- Modify: `docs/architecture.md` — one paragraph: `web/src/routes.ts` maps the open page ⇄ path; server serves the SPA for unknown paths.
- Modify: `CHANGELOG.md` Unreleased — "Every page has its own address".
- Modify: `CLAUDE.md` layout line for `web/` — mention `routes.ts`.

- [ ] **Step 1:** Write the sections above.
- [ ] **Step 2:** `make test` PASS (the docs page build embeds guide files).
