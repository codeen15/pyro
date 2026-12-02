import { create } from "zustand";
import { currentProject, type ImportReport, type PyroRequest, type SendResult } from "./api";
import { fromPath, isTeamPage, toPath } from "./routes";

// Per-viewer conveniences only; the workspace files are the source of truth.
function load(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}
function save(key: string, value: string | null) {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
  } catch {
    /* storage unavailable */
  }
}

interface AppState {
  selected: string | null;
  environment: string | null;
  /** Unsaved edits, keyed by request path. */
  drafts: Record<string, PyroRequest>;
  /** Latest send result per request path ("" for history replays). */
  results: Record<string, SendResult>;
  sending: Record<string, boolean>;
  sidebarTab: "collections" | "history" | "load" | "plugins";
  theme: Theme;
  /** The last import or export report, shown until closed. */
  report: { mode: "import" | "export"; data: ImportReport } | null;

  /** True when the address names no page (shows "not found"). */
  unknownAddress: boolean;

  /** Opens a page and puts its address in the address bar (see routes.ts). */
  select: (path: string | null, opts?: SelectOptions) => void;
  setEnvironment: (name: string | null) => void;
  setDraft: (path: string, r: PyroRequest) => void;
  clearDraft: (path: string) => void;
  setResult: (path: string, r: SendResult) => void;
  setSending: (path: string, v: boolean) => void;
  setSidebarTab: (t: AppState["sidebarTab"]) => void;
  setReport: (r: AppState["report"]) => void;
  setTheme: (t: Theme) => void;
}

export type SelectOptions = {
  /** The page came from the address bar (load, Back/Forward): leave history alone. */
  fromAddress?: boolean;
  /** Replace the current history entry instead of adding one. */
  replace?: boolean;
};

/** Writes a page's address into the address bar, adding a history entry.
 * A page with no address of its own (a History item) gets the home address. */
export function writeAddress(selected: string | null, replace = false) {
  const project = currentProject();
  const path = toPath(selected, project) ?? toPath(null, project)!;
  if (path === window.location.pathname + window.location.hash) return;
  if (replace) window.history.replaceState(null, "", path);
  else window.history.pushState(null, "", path);
}

export type Theme = "system" | "dark" | "light";

/** Resolves the theme preference and applies it to <html data-theme>. */
export function applyTheme(t: Theme) {
  const light = t === "light" || (t === "system" && window.matchMedia("(prefers-color-scheme: light)").matches);
  document.documentElement.dataset.theme = light ? "light" : "dark";
}

// On a team server, the open view and environment are remembered per project.
let scope = "";
const key = (k: string) => `pyro.${scope}${k}`;

/** The page to open: the address bar's, else the remembered one. Team pages
 * (/admin…) only exist on a team server. */
function startPage(team: boolean): Pick<AppState, "selected" | "unknownAddress"> {
  const addr = fromPath(window.location.pathname + window.location.hash);
  const teamPageHere = addr.selected !== null && isTeamPage(addr.selected) && !team;
  if (!addr.known || teamPageHere) return { selected: null, unknownAddress: true };
  return { selected: addr.selected ?? load(key("selected")), unknownAddress: false };
}

/** Remembers per-project state under this project's id (team server). */
export function setStorageScope(projectId: string) {
  scope = `${projectId}.`;
  useApp.setState({ ...startPage(true), environment: load(key("environment")) });
}

export const useApp = create<AppState>((set) => ({
  // A team server sets this again once a project is open (setStorageScope).
  ...startPage(false),
  environment: load(key("environment")),
  drafts: {},
  results: {},
  sending: {},
  sidebarTab: "collections",
  report: null,
  setReport: (report) => set({ report }),
  theme: (load("pyro.theme") as Theme | null) ?? "system",
  setTheme: (theme) => {
    save("pyro.theme", theme === "system" ? null : theme);
    applyTheme(theme);
    set({ theme });
  },

  select: (path, opts = {}) => {
    save(key("selected"), path);
    set({ selected: path, unknownAddress: false });
    if (!opts.fromAddress) writeAddress(path, opts.replace);
  },
  setEnvironment: (name) => {
    save(key("environment"), name);
    set({ environment: name });
  },
  setDraft: (path, r) => set((s) => ({ drafts: { ...s.drafts, [path]: r } })),
  clearDraft: (path) =>
    set((s) => {
      const { [path]: _, ...rest } = s.drafts;
      return { drafts: rest };
    }),
  setResult: (path, r) => set((s) => ({ results: { ...s.results, [path]: r } })),
  setSending: (path, v) => set((s) => ({ sending: { ...s.sending, [path]: v } })),
  setSidebarTab: (t) => set({ sidebarTab: t }),
}));
