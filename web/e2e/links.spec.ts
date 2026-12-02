import { test, expect } from "./fixtures";

// Every page has its own address (web/src/routes.ts): opening a page changes
// it, opening it shows the page, and Back/Forward move between pages.

const API = "http://127.0.0.1:7890/api/v1";

const topbar = (page: import("@playwright/test").Page) => page.locator(".topbar");

test("opening a page changes the address", async ({ page }) => {
  await page.goto("/");
  await page.waitForSelector(".tree");
  await page.getByRole("link", { name: "GET List items", exact: true }).click();
  await expect(page).toHaveURL(/\/requests\/.+/);
  await topbar(page).getByRole("button", { name: "Reports", exact: true }).click();
  await expect(page).toHaveURL(/\/reports$/);
  await topbar(page).getByRole("button", { name: "Docs", exact: true }).click();
  await expect(page).toHaveURL(/\/docs$/);
});

test("a link opens its page", async ({ page }) => {
  await page.goto("/docs/load-testing");
  await expect(page.locator(".docs-body h1")).toHaveText("Load testing");
  await page.goto("/reports");
  await expect(page.getByRole("heading", { name: "Reports" })).toBeVisible();
  await expect(page).toHaveURL(/\/reports$/);
});

test("back and forward move between pages", async ({ page }) => {
  await page.goto("/");
  await page.waitForSelector(".tree");
  await topbar(page).getByRole("button", { name: "Docs", exact: true }).click();
  await expect(page).toHaveURL(/\/docs$/);
  await topbar(page).getByRole("button", { name: "Reports", exact: true }).click();
  await topbar(page).getByRole("button", { name: "Reports", exact: true }).click(); // no second entry
  await expect(page).toHaveURL(/\/reports$/);
  await page.getByRole("link", { name: "GET List items", exact: true }).click();
  await expect(page).toHaveURL(/\/requests\/.+/);

  await page.goBack();
  await expect(page).toHaveURL(/\/reports$/);
  await expect(page.getByRole("heading", { name: "Reports" })).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL(/\/docs$/);
  await expect(page.locator(".docs-body h1")).toHaveText("Pyro user guide");
  await page.goForward();
  await expect(page).toHaveURL(/\/reports$/);
  await expect(page.getByRole("heading", { name: "Reports" })).toBeVisible();
});

test("report links keep their address", async ({ page, request }) => {
  const run = await (await request.post(`${API}/runs`, { data: { path: "shop" } })).json();
  let reportId = "";
  await expect
    .poll(async () => (reportId = (await (await request.get(`${API}/runs/${run.id}`)).json()).reportId ?? ""), { timeout: 15_000 })
    .not.toBe("");
  await page.goto(`/reports/${reportId}`);
  await expect(page.getByRole("heading", { name: /^Shop/ })).toBeVisible();
  await expect(page).toHaveURL(new RegExp(`/reports/${reportId}$`));
});

test("addresses for missing things say so", async ({ page, errors }) => {
  const cases: [string, string][] = [
    ["/load-tests/gone", "This load test doesn't exist"],
    ["/load-runs/gone", "This load run isn't available"],
    ["/plugins/gone", "No plugin called gone is installed"],
    ["/runs/gone", "This collection doesn't exist"],
    ["/docs/gone", "There's no such docs page"],
    ["/nonsense", "This page doesn't exist"],
  ];
  for (const [path, title] of cases) {
    await page.goto(path);
    const result = page.locator(".ant-result");
    await expect(result.getByText(title, { exact: true }), path).toBeVisible();
    await expect(result.getByRole("button"), path).toBeVisible();
  }
  // The way back from an unknown address leads home.
  await result(page).getByRole("button", { name: "Home" }).click();
  await expect(page).toHaveURL("http://127.0.0.1:7890/");
  // The API's 404s for the missing items are expected.
  errors.splice(0, errors.length, ...errors.filter((e) => !e.includes("404 (Not Found)")));
});

const result = (page: import("@playwright/test").Page) => page.locator(".ant-result");

test("back after renaming or deleting doesn't reopen what's gone", async ({ page, request }) => {
  const plan = (title: string) => `name: ${title}\nscenarios:\n  s:\n    executor: constant-vus\n    vus: 1\n    duration: 1s\n    flow: [ { think: 10ms } ]\n`;
  expect((await request.put(`${API}/loadtests/links-a`, { data: { yaml: plan("Links A") } })).status()).toBe(200);
  await page.goto("/reports");
  await expect(page.getByRole("heading", { name: "Reports" })).toBeVisible();
  await page.goto("/load-tests/links-a");
  const menu = page.locator(".main").getByRole("button", { name: "More actions for Links A" });

  // Rename: Back goes to the page before the load test, not the old name.
  await menu.click();
  await page.getByRole("menuitem", { name: "Rename Links A" }).click();
  await page.getByLabel("Load test name").fill("Links B");
  await page.getByRole("button", { name: "Rename", exact: true }).click();
  await expect(page).toHaveURL(/\/load-tests\/links-b$/);
  await page.goBack();
  await expect(page).toHaveURL(/\/reports$/);

  // Delete: Back doesn't reopen the deleted test.
  await page.goForward();
  await expect(page).toHaveURL(/\/load-tests\/links-b$/);
  await page.locator(".main").getByRole("button", { name: "More actions for Links B" }).click();
  await page.getByRole("menuitem", { name: "Delete Links B" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Delete" }).click();
  await expect(page).toHaveURL("http://127.0.0.1:7890/");
  await page.goBack();
  await expect(page).toHaveURL(/\/reports$/);
});

test("an unknown variables address says so", async ({ page }) => {
  await page.goto("/variables/nothing");
  await expect(page.locator(".ant-result").getByText("This page doesn't exist", { exact: true })).toBeVisible();
});

test("sidebar rows are links: copy, open in a new tab, or click to open here", async ({ page, context, request }) => {
  const plan = `name: Row link\nscenarios:\n  s:\n    executor: constant-vus\n    vus: 1\n    duration: 1s\n    flow: [ { think: 10ms } ]\n`;
  expect((await request.put(`${API}/loadtests/row-link`, { data: { yaml: plan } })).status()).toBe(200);
  await page.goto("/");
  await page.waitForSelector(".tree");

  const row = page.getByRole("link", { name: "GET List items", exact: true });
  await expect(row).toHaveAttribute("href", /^\/requests\/.+/);

  // A plain click opens the page in this tab without reloading the app.
  await page.evaluate(() => ((window as unknown as { stay: boolean }).stay = true));
  await row.click();
  await expect(page).toHaveURL(/\/requests\/.+/);
  await expect(page.getByRole("button", { name: "Send", exact: true })).toBeVisible();
  expect(await page.evaluate(() => (window as unknown as { stay?: boolean }).stay)).toBe(true);

  // Ctrl/Cmd-click leaves it to the browser: a new tab at the row's address.
  const href = await row.getAttribute("href");
  const [tab] = await Promise.all([context.waitForEvent("page"), row.click({ modifiers: ["ControlOrMeta"] })]);
  await tab.waitForLoadState();
  expect(new URL(tab.url()).pathname).toBe(href);
  await tab.close();

  // Load tests in the Load tab too.
  await page.getByRole("tab", { name: "Load" }).click();
  await expect(page.locator(".rail").getByRole("link", { name: "Row link" })).toHaveAttribute("href", "/load-tests/row-link");
});

test("a typed address is tidied, so opening that page again adds no Back step", async ({ page }) => {
  await page.goto("/reports/");
  await expect(page.getByRole("heading", { name: "Reports" })).toBeVisible();
  await expect(page).toHaveURL("http://127.0.0.1:7890/reports");
  const before = await page.evaluate(() => history.length);
  await topbar(page).getByRole("button", { name: "Reports", exact: true }).click();
  expect(await page.evaluate(() => history.length)).toBe(before);
});

test("a link opens its page without first loading the remembered one", async ({ page, errors }) => {
  await page.goto("/load-tests/gone"); // remembered: a load test that doesn't exist
  await expect(page.getByText("This load test doesn't exist")).toBeVisible();
  const seen = errors.length;
  await page.goto("/reports");
  await expect(page.getByRole("heading", { name: "Reports" })).toBeVisible();
  expect(errors.length, "no request for the remembered page").toBe(seen);
  errors.splice(0, errors.length, ...errors.filter((e) => !e.includes("404 (Not Found)")));
});

test("a history item shows the home address, and Back returns", async ({ page, request }) => {
  // A request sent without saving it: its History item has no address of its own.
  const sent = await request.post(`${API}/send`, { data: { request: { kind: "http", name: "Ad hoc", method: "GET", url: "http://127.0.0.1:7891/items?adhoc=1" } } });
  expect(sent.status()).toBe(200);
  await page.goto("/reports");
  await expect(page.getByRole("heading", { name: "Reports" })).toBeVisible();
  await page.getByRole("tab", { name: "History" }).click();
  await page.locator(".hist-row", { hasText: "Ad hoc" }).first().click();
  await expect(page).toHaveURL("http://127.0.0.1:7890/");
  await page.goBack();
  await expect(page).toHaveURL(/\/reports$/);
});

test("Back closes an import result", async ({ page }) => {
  await page.goto("/reports");
  await expect(page.getByRole("heading", { name: "Reports" })).toBeVisible();
  await page.getByRole("button", { name: "Import", exact: true }).click();
  await expect(page).toHaveURL(/\/import$/);
  await page.fill(".paste textarea", "curl 'http://127.0.0.1:7891/items?from=links'");
  await page.getByRole("button", { name: "Import", exact: true }).last().click();
  await expect(page.getByRole("heading", { name: /^(Added 1 request|Imported)/ })).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL(/\/reports$/);
  await expect(page.getByRole("heading", { name: "Reports" })).toBeVisible();
});

test("team pages don't exist in local Pyro", async ({ page }) => {
  for (const path of ["/admin", "/account", "/projects", "/workspaces/w1"]) {
    await page.goto(path);
    await expect(page.locator(".ant-result").getByText("This page doesn't exist", { exact: true }), path).toBeVisible();
  }
});

test("missing environments, settings and comparisons say so", async ({ page, errors }) => {
  const cases: [string, string][] = [
    ["/variables/env:gone", "This environment doesn't exist"],
    ["/settings/gone", "This collection or folder doesn't exist"],
    ["/compare/gone1/gone2", "This load run isn't available"],
  ];
  for (const [path, title] of cases) {
    await page.goto(path);
    await expect(page.locator(".ant-result").getByText(title, { exact: true }), path).toBeVisible();
  }
  errors.splice(0, errors.length, ...errors.filter((e) => !e.includes("404 (Not Found)")));
});
