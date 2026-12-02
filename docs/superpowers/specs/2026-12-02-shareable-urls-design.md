# Shareable page addresses: design

## Intent
Every screen in the web UI has its own address, so a user can copy it from the
address bar and a colleague who opens it lands on the same page (a request, a
report, a docs page, a load test…). Back and Forward move between pages.

## Goals
- The address bar always reflects the open page; opening that address shows it.
- Back/Forward work between pages.
- Team server: addresses carry the project (`/p/<project>/…`); local `pyro serve`
  uses the same paths without the prefix.
- An address for something that no longer exists shows a "not found" page.
- A link to a team project the user can't open says so instead of silently
  opening another project.

## Non-goals
- No routing library; no rewrite of how screens are chosen.
- Transient views keep no address: history replays and import results only exist
  in the tab that made them.
- No server changes: the SPA handler already serves the app for unknown paths.

## Approaches
1. **Sync the existing `selected` value with the URL (chosen).** The app already
   picks the screen from one string in `web/src/store.ts`; map it to and from a
   path, push on `select`, apply on `popstate`. Small, touches every screen for free.
2. React Router: idiomatic, but means rewriting `App.tsx`'s screen switch and every
   `select(...)` call site for the same result.
3. Hash URLs (`#/reports/…`): no server dependency, but ugly to share and the
   server fallback already makes real paths work.

## Addresses
Prefix `/p/<project>` on the team server for project pages.

| `selected` | Path |
|---|---|
| request `<path>` | `/requests/<path>` |
| `run:<path>` | `/runs/<path>` |
| `load:new` / `load:<name>` | `/load-tests/new` / `/load-tests/<name>` |
| `loadrun:<id>` | `/load-runs/<id>` |
| `compare:<a>:<b>` | `/compare/<a>/<b>` |
| `reports` / `report:<id>` | `/reports` / `/reports/<id>` |
| `docs` / `docs:<page>` | `/docs` / `/docs/<page>` |
| `vars:<target>` | `/variables/<target>` |
| `settings:<path>` | `/settings/<path>` |
| `cookies`, `import` | `/cookies`, `/import` |
| `plugins:install` / `plugin:<name>` | `/plugins/install` / `/plugins/<name>` |
| `projects`, `workspace:<id>`, `admin`, `account` | `/projects`, `/workspaces/<id>`, `/admin`, `/account` (no project prefix) |
| none | `/` (or `/p/<project>`) |

Segments are URI-encoded one by one, so slash-separated request paths stay readable.

## Behaviour
- `select` pushes a history entry when the path changes; Back/Forward set
  `selected` from the path without pushing.
- On load the URL wins over the remembered (localStorage) page; a bare `/` or
  `/p/<id>` falls back to the remembered page and rewrites the address to match.
- The current `/reports/<id>` link keeps working (it becomes a regular route).
- Paths reserved by the server or other pages (`/api`, `/oauth2`, `/invite`,
  `/reset`, `/agent`) are never produced.
- Missing targets: the screens that load an item by id/name show a "not found"
  result with a way back, instead of an empty or broken page.
- Team server, link to a project the user isn't a member of: a "You don't have
  access to this project" page with a link to their projects, not a silent switch.

## Docs
User guide: a short "Sharing links" section (where it fits best, likely the
getting-started or team page). `docs/architecture.md` notes the URL ↔ page mapping.

## Left to the builder
- Where the mapping lives (a small `web/src/routes.ts` with `toPath`/`fromPath` and
  unit-style checks via the e2e suite or a node test).
- Exact "not found" wording per screen.
- Playwright coverage: open a deep link, Back/Forward, a missing item, a project
  without access.
