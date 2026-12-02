import { execFileSync } from "node:child_process";
import { cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { test, expect } from "./fixtures";
import { catalogDir, pluginsDir } from "./plugins-dir.mjs";

// Publishes redis-js 0.2.0 to the Acme catalogue (e2e/server.mjs) with a
// signed index, then updates the installed 0.1.0 from the app.
const bin = resolve(process.env.PYRO_BIN ?? "../bin/pyro");
const example = new URL("../../plugins/examples/redis-js", import.meta.url).pathname;
const pyro = (...args: string[]) =>
  execFileSync(bin, ["plugin", ...args], { env: { ...process.env, PYRO_PLUGINS_DIR: pluginsDir, PYRO_SIGNING_PASSWORD: "e2e" }, stdio: "pipe" });
const v2 = join(catalogDir, "redis-js-0.2.0.pyro-plugin");

function publishV2() {
  const dir = mkdtempSync(join(tmpdir(), "pyro-e2e-v2-"));
  try {
    cpSync(example, dir, { recursive: true });
    const manifest = join(dir, "pyro-plugin.yaml");
    writeFileSync(manifest, readFileSync(manifest, "utf8").replace("version: 0.1.0", "version: 0.2.0"));
    pyro("pack", dir, "-o", v2);
    pyro("sign", v2, "--key", join(catalogDir, "acme.key"), "--author", "github:e2e");
    pyro("index", catalogDir, "--key", join(catalogDir, "acme.key"));
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

test("checks for plugin updates and updates from the plugin's page", async ({ page }) => {
  try {
    await page.goto("/");
    await page.waitForSelector(".tree");
    await page.getByRole("tab", { name: "Plugins" }).click();
    await page.getByRole("button", { name: "Install a plugin" }).click();
    const row = page.locator(".index-list li").filter({ hasText: "Redis (JavaScript)" });
    await row.getByRole("button", { name: "Install" }).click();
    const head = page.locator(".plugin-head");
    await expect(head.getByText("0.1.0")).toBeVisible({ timeout: 30_000 });
    await page.getByRole("button", { name: "Approve these capabilities" }).click();
    await expect(head.getByText("Ready")).toBeVisible();

    publishV2();
    await page.getByRole("button", { name: "Check for updates" }).click();
    await expect(page.getByText("1 update available")).toBeVisible();
    await expect(page.locator(".tree").getByLabel("Update available")).toBeVisible();

    const notice = page.getByRole("alert").filter({ hasText: "Version 0.2.0 is available from Acme" });
    await expect(notice).toBeVisible();
    await notice.getByRole("button", { name: "Update" }).click();
    await expect(head.getByText("0.2.0")).toBeVisible({ timeout: 30_000 });
    await expect(head.getByText("Signed by Acme")).toBeVisible();
    // Same signer and capabilities: still approved.
    await expect(head.getByText("Ready")).toBeVisible();
    await expect(notice).toBeHidden();
  } finally {
    try {
      pyro("remove", "redis-js");
    } catch {
      /* not installed */
    }
    rmSync(v2, { force: true });
    rmSync(v2 + ".minisig", { force: true });
    pyro("index", catalogDir, "--key", join(catalogDir, "acme.key"));
  }
});
