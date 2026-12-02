// The address of each page. The app picks the open page from one string
// (`useApp().selected`, e.g. "load:Checkout" or "payments/orders/create");
// these functions turn it into a path and back, so every page can be linked.
// On a team server, project pages sit under /p/<project>.

type Route = {
  key: string; // the `selected` value, or its prefix when `rest` is set
  path: string; // the path, without the /p/<project> prefix
  rest?: "segment" | "path" | "pair"; // what follows: one name, a slash path, or a:b → a/b
  team?: boolean; // not tied to a project: never prefixed
};

// Exact routes come before the prefix route they shadow. A plugin literally
// named "install" can't be linked to: /plugins/install is the Install page.
const ROUTES: Route[] = [
  { key: "reports", path: "/reports" },
  { key: "report:", path: "/reports/", rest: "segment" },
  { key: "docs", path: "/docs" },
  { key: "docs:", path: "/docs/", rest: "path" },
  { key: "run:", path: "/runs/", rest: "path" },
  { key: "load:new", path: "/load-tests/new" },
  { key: "load:", path: "/load-tests/", rest: "segment" },
  { key: "loadrun:", path: "/load-runs/", rest: "segment" },
  { key: "compare:", path: "/compare/", rest: "pair" },
  { key: "vars:", path: "/variables/", rest: "segment" },
  { key: "settings:", path: "/settings/", rest: "path" },
  { key: "cookies", path: "/cookies" },
  { key: "import", path: "/import" },
  { key: "plugins:install", path: "/plugins/install" },
  { key: "plugin:", path: "/plugins/", rest: "segment" },
  { key: "projects", path: "/projects", team: true },
  { key: "workspace:", path: "/workspaces/", rest: "segment", team: true },
  { key: "admin", path: "/admin", team: true },
  { key: "account", path: "/account", team: true },
];

// Requests, folders and collections: the selected value is the path itself.
const REQUESTS = "/requests/";

// Pages that only exist in the tab that made them have no address.
const NO_ADDRESS = ["history:"];

const encodePath = (p: string) => p.split("/").map(encodeURIComponent).join("/");

/** Whether a page belongs to the team server rather than a project (/admin, /account…). */
export function isTeamPage(selected: string): boolean {
  return ROUTES.some((r) => r.team && (r.rest ? selected.startsWith(r.key) && selected.length > r.key.length : selected === r.key));
}

function encodeRest(rest: Route["rest"], s: string): string {
  if (rest === "segment") return encodeURIComponent(s);
  if (rest === "pair") {
    const i = s.indexOf(":");
    return `${encodeURIComponent(s.slice(0, i))}/${encodeURIComponent(s.slice(i + 1))}`;
  }
  return encodePath(s);
}

/** The address of a page, or null when it has none. */
export function toPath(selected: string | null, project: string | null): string | null {
  const prefix = project ? `/p/${encodeURIComponent(project)}` : "";
  if (selected === null) return prefix || "/";
  if (NO_ADDRESS.some((k) => selected.startsWith(k))) return null;
  for (const r of ROUTES) {
    const hit = r.rest ? selected.startsWith(r.key) && selected.length > r.key.length : selected === r.key;
    if (!hit) continue;
    let rest = r.rest ? selected.slice(r.key.length) : "";
    // A docs anchor is the address's #hash.
    let hash = "";
    if (r.key === "docs:" && rest.includes("#")) [rest, hash] = [rest.slice(0, rest.indexOf("#")), rest.slice(rest.indexOf("#"))];
    const path = (r.rest ? r.path + encodeRest(r.rest, rest) : r.path) + hash;
    return r.team ? path : prefix + path;
  }
  return prefix + REQUESTS + encodePath(selected);
}

export type Address = { project: string | null; selected: string | null; known: boolean };

const UNKNOWN: Address = { project: null, selected: null, known: false };

/** The page an address (path, optionally with its #hash) names. `known` is
 * false for a path that names no page. */
export function fromPath(address: string): Address {
  const i = address.indexOf("#");
  const [pathname, hash] = i < 0 ? [address, ""] : [address.slice(0, i), address.slice(i)];
  try {
    const a = parse(pathname);
    return a.selected?.startsWith("docs:") && hash.length > 1 ? { ...a, selected: a.selected + hash } : a;
  } catch {
    return UNKNOWN; // malformed percent-encoding
  }
}

function parse(pathname: string): Address {
  let path = pathname.length > 1 ? pathname.replace(/\/+$/, "") : pathname;
  let project: string | null = null;
  const m = /^\/p\/([^/]+)(\/.*)?$/.exec(path);
  if (m) {
    project = decodeURIComponent(m[1]);
    path = m[2] ?? "";
  }
  if (path === "" || path === "/") return { project, selected: null, known: true };

  const segments = (s: string) => s.split("/").map(decodeURIComponent);
  for (const r of ROUTES) {
    if (r.team && project !== null) continue;
    if (!r.rest) {
      if (path === r.path) return { project, selected: r.key, known: true };
      continue;
    }
    if (!path.startsWith(r.path) || path.length === r.path.length) continue;
    const parts = segments(path.slice(r.path.length));
    if (r.rest === "segment" && parts.length !== 1) continue;
    if (r.rest === "pair" && parts.length !== 2) continue;
    return { project, selected: r.key + parts.join(r.rest === "pair" ? ":" : "/"), known: true };
  }
  if (path.startsWith(REQUESTS) && path.length > REQUESTS.length)
    return { project, selected: segments(path.slice(REQUESTS.length)).join("/"), known: true };
  return UNKNOWN;
}
