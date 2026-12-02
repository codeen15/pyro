import { tmpdir } from "node:os";
import { join } from "node:path";

// The plugins folder e2e/server.mjs gives `pyro serve`; specs run `pyro plugin`
// commands against the same folder.
export const pluginsDir = join(tmpdir(), "pyro-e2e-plugins");

// The signed catalogue (source Acme) e2e/server.mjs serves: its archives,
// index and key (acme.key, password "e2e"). Specs may publish to it.
export const catalogDir = join(tmpdir(), "pyro-e2e-catalog");
