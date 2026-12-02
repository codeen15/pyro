import { test, expect } from "./fixtures";

// Team-server page addresses (runs after team.spec.ts, which needs the first account).

const TEAM = "http://127.0.0.1:7892";
const PASSWORD = "correct horse battery";

const topbar = (page: import("@playwright/test").Page) => page.locator(".topbar");

async function signUp(browser: import("@playwright/test").Browser, request: import("@playwright/test").APIRequestContext, name: string) {
  await expect
    .poll(async () => (await request.get(`${TEAM}/api/v1/health`).catch(() => null))?.status() ?? 0, { timeout: 15_000 })
    .toBe(200);
  const ctx = await browser.newContext();
  const page = await ctx.newPage();
  await page.goto(TEAM);
  await expect(page.getByLabel("Email")).toBeVisible();
  // A fresh server signs the first account up directly; later ones pick the tab.
  const tab = page.getByRole("tab", { name: "Create account" });
  if (await tab.count()) await tab.click();
  await page.getByLabel("Email").fill(`${name}-${Date.now()}@example.com`);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Create account" }).click();
  await expect(page).toHaveURL(/\/p\/[0-9a-f]+$/);
  return { ctx, page };
}

test("team server: reloading keeps the page", async ({ browser, request }) => {
  const { ctx, page } = await signUp(browser, request, "lina");
  await topbar(page).getByRole("button", { name: "Reports", exact: true }).click();
  await expect(page).toHaveURL(/\/p\/[0-9a-f]+\/reports$/);
  const url = page.url();
  await page.reload();
  await expect(page.getByRole("heading", { name: "Reports" })).toBeVisible();
  expect(page.url()).toBe(url);
  await ctx.close();
});

test("team server: a link to someone else's project says so", async ({ browser, request }) => {
  const a = await signUp(browser, request, "amir");
  const projectA = /\/p\/([0-9a-f]+)$/.exec(a.page.url())![1];
  const b = await signUp(browser, request, "bea");
  const homeB = b.page.url();

  await b.page.goto(`${TEAM}/p/${projectA}/reports`);
  await expect(b.page.getByText("This project doesn't exist, or you aren't a member")).toBeVisible();
  await b.page.getByRole("button", { name: "Open my projects" }).click();
  await expect(b.page).toHaveURL(homeB);
  await a.ctx.close();
  await b.ctx.close();
});

test("team server: team pages keep their address, project pages get the project", async ({ browser, request }) => {
  const { ctx, page } = await signUp(browser, request, "tariq");
  const project = new URL(page.url()).pathname; // /p/<id>

  await page.goto(`${TEAM}/account`);
  await expect(page.getByRole("heading", { name: "Account" })).toBeVisible();
  await expect(page).toHaveURL(`${TEAM}/account`);
  await page.reload();
  await expect(page.getByRole("heading", { name: "Account" })).toBeVisible();
  await expect(page).toHaveURL(`${TEAM}/account`);

  // A project page opened from there carries the project.
  await topbar(page).getByRole("button", { name: "Reports", exact: true }).click();
  await expect(page).toHaveURL(`${TEAM}${project}/reports`);

  // A project page linked without its project opens in the user's project.
  await page.goto(`${TEAM}/docs`);
  await expect(page).toHaveURL(`${TEAM}${project}/docs`);
  await ctx.close();
});

test("team server: a malformed project address says the page doesn't exist", async ({ browser, request }) => {
  const { ctx, page } = await signUp(browser, request, "mo");
  await page.goto(`${TEAM}/p/%E0/reports`);
  await expect(page.locator(".ant-result").getByText("This page doesn't exist", { exact: true })).toBeVisible();
  await ctx.close();
});
