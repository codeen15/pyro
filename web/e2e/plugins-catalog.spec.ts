import { execFileSync } from "node:child_process";
import { appendFileSync, cpSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { test, expect } from "./fixtures";
import { pluginsDir } from "./plugins-dir.mjs";

// e2e/server.mjs signs redis-js into a catalogue named Acme (author github:e2e)
// and points the local `pyro serve` at it with PYRO_PLUGIN_SOURCES.
const bin = resolve(process.env.PYRO_BIN ?? "../bin/pyro");
const example = new URL("../../plugins/examples/redis-js", import.meta.url).pathname;
const pyro = (...args: string[]) => execFileSync(bin, ["plugin", ...args], { env: { ...process.env, PYRO_PLUGINS_DIR: pluginsDir }, stdio: "pipe" });

/** An unsigned redis-js archive the catalogue doesn't list (its manifest differs by a comment). */
function unsignedArchive(): { dir: string; file: string } {
  const dir = mkdtempSync(join(tmpdir(), "pyro-e2e-unsigned-"));
  const src = join(dir, "src");
  cpSync(example, src, { recursive: true });
  appendFileSync(join(src, "pyro-plugin.yaml"), "\n# an unsigned copy\n");
  const file = join(dir, "redis-js.pyro-plugin");
  pyro("pack", src, "-o", file);
  return { dir, file };
}

test("installs a plugin from the catalogue and shows who signed it", async ({ page, errors }) => {
  const unsigned = unsignedArchive();
  try {
    await page.goto("/");
    await page.waitForSelector(".tree");
    await page.getByRole("tab", { name: "Plugins" }).click();
    await page.getByRole("button", { name: "Install a plugin" }).click();
    await expect(page.getByRole("heading", { name: "From the plugin catalogue" })).toBeVisible();

    const row = page.locator(".index-list li").filter({ hasText: "Redis (JavaScript)" });
    await expect(row.getByText("Signed by Acme")).toBeVisible();
    await expect(row.getByText("github:e2e")).toBeVisible();
    await row.getByRole("button", { name: "Install" }).click();

    const head = page.locator(".plugin-head");
    // Installing compiles the plugin, which can take a while.
    await expect(head.getByText("Signed by Acme")).toBeVisible({ timeout: 30_000 });
    await expect(page.getByText("Signer: Signed by Acme")).toBeVisible();
    await page.getByRole("button", { name: "Approve these capabilities" }).click();
    await expect(head.getByText("Ready")).toBeVisible();

    // An unsigned archive over a signed install asks first; Cancel keeps the signed one.
    await page.getByRole("button", { name: "Install a plugin" }).click();
    await page.locator('input[type="file"]').setInputFiles(unsigned.file);
    const dialog = page.getByRole("dialog").filter({ hasText: "Replace redis-js?" });
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText("The installed version is Signed by Acme. This one is Unsigned. You'll need to approve it again.");
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(dialog).toBeHidden();
    // The refused upload's 409 is expected.
    errors.splice(0, errors.length, ...errors.filter((e) => !e.includes("409 (Conflict)")));

    await page.locator(".tree").getByRole("button", { name: /Redis \(JavaScript\)/ }).click();
    await expect(page.locator(".plugin-head").getByText("Signed by Acme")).toBeVisible();
  } finally {
    rmSync(unsigned.dir, { recursive: true, force: true });
    try {
      pyro("remove", "redis-js");
    } catch {
      /* not installed */
    }
  }
});
