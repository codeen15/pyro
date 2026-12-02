import { test, expect } from "@playwright/test";
import { fromPath, isTeamPage, toPath } from "../src/routes";

// The address ⇄ open page mapping (web/src/routes.ts); no browser needed.

const PAGES = [
  "payments/orders/create",
  "run:payments",
  "load:new",
  "load:Peak 50%",
  "loadrun:abc",
  "compare:a1:b2",
  "reports",
  "report:r1",
  "docs",
  "docs:getting-started",
  "vars:globals",
  "vars:env:Staging",
  "settings:payments/orders",
  "cookies",
  "import",
  "plugins:install",
  "plugin:tcp",
  "orders #2/ä?",
];

test("round-trips every page kind", () => {
  for (const project of [null, "p1"])
    for (const selected of PAGES) {
      const path = toPath(selected, project);
      expect(path, selected).not.toBeNull();
      expect(fromPath(path!), path!).toEqual({ project, selected, known: true });
    }
});

test("request paths keep their slashes", () => {
  expect(toPath("payments/orders/create", null)).toBe("/requests/payments/orders/create");
  expect(toPath("load:a b", "p 1")).toBe("/p/p%201/load-tests/a%20b");
});

test("team pages take no project", () => {
  expect(toPath("admin", "p1")).toBe("/admin");
  expect(toPath("account", "p1")).toBe("/account");
  expect(toPath("projects", "p1")).toBe("/projects");
  expect(toPath("workspace:w1", "p1")).toBe("/workspaces/w1");
  expect(fromPath("/workspaces/w1")).toEqual({ project: null, selected: "workspace:w1", known: true });
  expect(fromPath("/admin")).toEqual({ project: null, selected: "admin", known: true });
});

test("no address for history", () => {
  expect(toPath("history:42", "p1")).toBeNull();
});

test("roots and unknown paths", () => {
  expect(toPath(null, null)).toBe("/");
  expect(toPath(null, "p1")).toBe("/p/p1");
  expect(fromPath("/")).toEqual({ project: null, selected: null, known: true });
  expect(fromPath("/p/p1")).toEqual({ project: "p1", selected: null, known: true });
  expect(fromPath("/p/p1/")).toEqual({ project: "p1", selected: null, known: true });
  expect(fromPath("/nonsense")).toEqual({ project: null, selected: null, known: false });
  expect(fromPath("/p/p1/nonsense").known).toBe(false);
  expect(fromPath("/reports/")).toEqual(fromPath("/reports"));
  expect(fromPath("/requests/").known).toBe(false);
});

test("docs anchors use the address's #hash", () => {
  expect(toPath("docs:load-testing#thresholds", null)).toBe("/docs/load-testing#thresholds");
  expect(fromPath("/docs/load-testing#thresholds")).toEqual({ project: null, selected: "docs:load-testing#thresholds", known: true });
  // Elsewhere a hash isn't part of the page.
  expect(fromPath("/reports#x")).toEqual({ project: null, selected: "reports", known: true });
});

test("team pages are recognised", () => {
  for (const s of ["admin", "account", "projects", "workspace:w1"]) expect(isTeamPage(s), s).toBe(true);
  for (const s of ["reports", "docs", "load:x", "payments/orders"]) expect(isTeamPage(s), s).toBe(false);
});
