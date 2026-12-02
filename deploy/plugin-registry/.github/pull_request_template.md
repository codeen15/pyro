## Plugin

<!-- Name and one line on what it adds (a protocol, an auth type, a processor). -->

## Checklist

- [ ] The folder is `plugins/<name>/`, with `pyro-plugin.yaml` (its `name` matches the folder) and `plugin.meta.yaml` (`author: github:<your-handle>`).
- [ ] I bumped `version` in `pyro-plugin.yaml` (required for any change to an existing plugin).
- [ ] `capabilities.network` lists only the hosts the plugin needs, not `*:*`, and I explain each one below.
- [ ] The source is in this pull request (no prebuilt `.wasm` is committed; Go plugins are built by the check from `go.mod`).
- [ ] Optional: `test.args` holds one line of `pyro plugin test` arguments (split on whitespace, no quoting) that pass without a network.
- [ ] I ran `scripts/build.sh /tmp/out <name>` locally (needs `pyro` on PATH).

## Why each capability is needed

<!-- For example: "redis.internal:6379, the server the plugin talks to." -->
