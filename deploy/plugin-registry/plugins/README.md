# plugins/

One folder per plugin: `plugins/<name>/`. The folder name is the plugin's `name`: lowercase
letters, digits and hyphens (`^[a-z0-9][a-z0-9-]{0,62}$`).

```
plugins/<name>/
  pyro-plugin.yaml     the manifest (name, version, capabilities, ...)
  plugin.meta.yaml     who publishes it:  author: github:<handle>
  plugin.js            a JavaScript plugin's script, or
  go.mod, main.go      a Go plugin's source (built to the manifest's `module` with GOOS=wasip1)
  test.args            optional: one line of `pyro plugin test` arguments, run by the checks
                       (split on whitespace, no shell quoting: an argument cannot contain a space)
```

`plugin.meta.yaml` holds one key. The author is signed into the plugin's signature and shown
in Pyro's catalogue. It is letters, digits and `._:@/+-` only, at most 100 characters:

```yaml
author: github:alice
```

Start a plugin with `pyro plugin new <name>` (Go or JavaScript), then move it here. Bump
`version` in `pyro-plugin.yaml` for every change; the checks fail a pull request that changes
a plugin without a new version. Build and check one locally with
`scripts/build.sh /tmp/out <name>`.
