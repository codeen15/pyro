# Plugins

Plugins add features to Pyro without changing Pyro itself. They are written in Go (built to
WebAssembly) or JavaScript, and run in a sandbox. A plugin can provide:

| Kind | Adds | Example |
|---|---|---|
| **Request type** | A new kind of request, chosen when you create one | Raw TCP, Redis |
| **Auth type** | A way to sign requests, on the **Auth** tab | HMAC signatures |
| **Processor** | A pre- or post-processor step | Sign a value into a variable; verify a response signature |

Plugin request types work everywhere HTTP does: the editor, collection runs and load tests.

## Installing

In the **Plugins** sidebar tab press **Install plugin**. You can:
- **choose a file:** a `.pyro-plugin` or `.zip` archive;
- **install from the plugin catalogue**, when a catalogue source is configured: search it and
  press **Install** on a plugin.

### The catalogue and who signed a plugin

The catalogue lists the plugins of every source you trust. Add a source by starting Pyro with
`PYRO_PLUGIN_SOURCES`: a name, the URL of the source's `index.json` and its public key (the
publisher gives you this line; `pyro plugin keygen` prints it for them):

```sh
PYRO_PLUGIN_SOURCES="Acme https://plugins.acme.internal/index.json RWQ...key" pyro serve
```

Separate several sources with `;`. `PYRO_PLUGIN_INDEX=<url>` adds one source without a key,
named `Custom`. With more than one source, each catalogue entry says which one it is from. A
source that can't be reached shows `<source> couldn't be loaded: <error>` above the list; the
others still work.

Each plugin, in the catalogue and on its page, carries a badge saying who vouches for it:

| Badge | Means |
|---|---|
| **Approved by Pyro** | Signed with the key of Pyro's official catalogue (once the official catalogue is live; until then no plugin carries this badge) |
| **Signed by \<source\>** | Signed with the key of that catalogue source (`Signed by Acme`) |
| **Unsigned** | No source you trust signed this archive: a file or folder you installed yourself, or a plugin from a source without a key. It may be fine, but nothing vouches for who made it |

Beside a signed badge is the plugin's **author** (for example `github:alice`), taken from the
signature, so it can't be changed without breaking it. The title, description and repository
link in the catalogue come from the index and aren't signed. An archive you upload that a source
lists is recognised by its checksum and shows that source's badge; when a source couldn't be
reached to check it, Pyro says so and installs it as Unsigned. A plugin whose signature doesn't
verify is refused, never installed as Unsigned. The approval panel on a plugin's page repeats the
badge (`Signer: Signed by Acme`), so you see who vouched for it before you approve.

**Replacing a signed plugin.** Installing a version of a signed plugin that has a different
signer, or none, asks first: **Replace redis-js?** *The installed version is Signed by Acme. This
one is Unsigned. You'll need to approve it again.* Press **Replace** to install it, or **Cancel** to keep
the one you have. A plugin whose signer changes always needs approving again.

**Installing an older version.** Replacing a plugin with an older version than the one installed
asks first too: **Install an older redis-js?** *Version 0.2.0 is installed. This is 0.1.0, which
is older.* Older versions can bring back problems that were fixed, so only go back on purpose.

From the command line:

```sh
pyro plugin install tcp-0.1.0.pyro-plugin
pyro plugin install ./plugins/examples/tcp        # a plugin folder
pyro plugin install tcp                            # from the catalogue (PYRO_PLUGIN_SOURCES, PYRO_PLUGIN_INDEX)
pyro plugin list
```

On the command line, `--force` confirms a signer change or an older version.

### Updates

Pyro checks the plugins you installed from the catalogue against the source each came from:
when `pyro serve` (or the team server, or an agent) starts, then every 6 hours. A plugin with a
newer version shows an arrow in the Plugins list, and its page says **Version 0.2.0 is available
from Acme**. Press **Update** to install it from the same source, so the signer stays the same.
If the new version asks for different permissions, you approve it again. **Check for updates**
at the top of the Plugins list checks now.

Plugins installed from a folder, or from a file no source lists, aren't checked.

```sh
pyro plugin outdated              # what has a newer version (or was revoked)
pyro plugin update                # update everything that has one
pyro plugin update tcp --yes      # one plugin, approving changed permissions
```

### Revoked plugins

A source can **revoke** a version it published, for example when it turns out to leak data. A
revoked version disappears from the catalogue and can't be installed. If you already have it,
the next check marks it **Revoked**, its page shows the source's reason, and it stops running:
requests that use it fail with `plugin <name> <version>: plugin version was revoked by its
source (revoked by <source>: <reason>); update or remove it`. Update it, or remove it. If the
source withdraws the revocation, the plugin runs again after the next check.

### Only signed plugins

Whoever runs Pyro can allow only signed plugins by starting it with
`PYRO_PLUGIN_REQUIRE_SIGNED=1`. Then a plugin installs only when a configured source's key
verifies its signature: folders, unsigned archives and entries from sources without a key are
refused (`unsigned plugins are blocked by policy`). Unsigned plugins that were installed before
stay listed as **Blocked: unsigned** and don't run. The Install page says when the policy is on.
Set it on every process that shares the plugins folder (the CLI, `pyro serve`, the team server
and agents). `pyro plugin dev` and `pyro plugin test` on a folder don't work under it.

### Stale or replayed catalogues

A source can sign its whole index as well as each plugin (see
[Command line](cli.md#signing-and-publishing-a-catalogue)). Once Pyro has seen a signed index from
a source, it refuses one that is older than that (someone serving an old copy, to keep a
revoked or outdated version installable) or one past its expiry date, and shows the source as
`couldn't be loaded` until it serves a current one. It also refuses that source's index without
a signature from then on. A source that has never signed its index works as before.

A running `pyro serve` picks up plugin changes made by the CLI within about a second, and the
Plugins tab refreshes on its own.

Release archives include three example plugins: `plugin-tcp` (raw TCP requests),
`plugin-hmac` (HMAC auth plus the `hmac-var` processor) and `plugin-redis-js` (Redis commands,
written in JavaScript).

## Approving

A plugin can't reach the network unless its manifest declares the addresses it needs (for
example `localhost:*`). When you install one, Pyro shows those **permissions** and the plugin
stays inactive until you **approve** it on its page (or `pyro plugin approve <name>`). You can
also **disable**, **configure** (plugin-wide settings declared by the plugin) and **remove**
plugins there.

The permissions include the plugin's **memory limit** (128 MB unless its manifest says
otherwise; JavaScript plugins default to 256 MB). A new version that asks for a different
limit needs approval again, like one that asks for new network access. A plugin that uses
more memory than its limit fails that call with
`plugin <name> ran out of memory (limit <n> MB; raise limits.memoryMB)`; the next call starts
fresh. A plugin can also cap how many copies of it run at once (`maxInstances`): extra
calls wait their turn, and one that runs out of time while waiting fails with
`plugin <name> is busy: all <n> instances in use`.

Installed plugins live in `~/.pyro/plugins` (or `$PYRO_PLUGINS_DIR`), outside your
workspace. A workspace that uses a plugin type keeps working without it: requests are kept
as written and say which plugin they need.

For distributed load tests, install and approve the same plugins on every agent.

## Writing a plugin

You can write a plugin in **Go** or **JavaScript**. The steps are the same for both: create it
from a template, run `pyro plugin dev` while you edit, try single calls with `pyro plugin test`,
then pack it.

### 1. Create it

```sh
pyro plugin new ./redis --lang js --kind protocol --id redis    # JavaScript
pyro plugin new ./redis --lang go --kind protocol --id redis    # Go (the default language)
```

`--kind` is `protocol` (a request type), `auth` or `processor`. The template is a working
plugin to edit.

- **JavaScript** writes `plugin.js` (the whole plugin; nothing to build), `pyro-plugin.yaml`
  with `runtime: js`, `pyro.d.ts` (types for the `pyro` object, so your editor completes it) and
  a README.
- **Go** writes `main.go`, `pyro-plugin.yaml`, `go.mod` and a README. Run `go mod tidy` once to
  fetch the SDK, `github.com/codeen15/pyro/plugins/sdk/go`.

### 2. Run it while you edit

```sh
cd redis
pyro plugin dev .
```

`dev` installs the plugin, **approves its permissions for you** and prints them, then watches
the folder. On every save it rebuilds (Go) and reinstalls; a running `pyro serve` (or the team
server) picks the new version up within about a second, and the Plugins tab and the request
**Type** menu refresh on their own, so you can try the plugin in the app without a restart.

```
✓ redis 0.1.0 installed (built in 1.4s)      # a Go plugin; JavaScript prints no build time
  approved network: localhost:6379
```

A build or install error is printed and the previous version keeps working. A JavaScript syntax
error, or an exception while the script loads, shows the JavaScript error with its line and
column. Press Ctrl-C to stop. Use `--once` to do a single build and install (for scripts).

### 3. Try one call

```sh
pyro plugin test redis --protocol redis --url redis://localhost:6379 --body 'PING'
```

This runs one call and prints the response (or the signed request for an auth plugin, or the
tests for a processor), the call time and the plugin's log lines, without a collection. Repeat
runs are quick because compiled code is cached; see [Command line](cli.md#pyro-plugin-test).

### 4. Pack and share it

```sh
pyro plugin pack .        # writes redis-0.1.0.pyro-plugin and prints its sha256
```

Share the `.pyro-plugin` file; others install it with `pyro plugin install` or the Plugins tab
and approve its permissions. Before you share it, narrow the manifest's `network` list to the
addresses the plugin really needs.

To let people see who published it, sign the archive and list it in a catalogue you host:
`pyro plugin keygen`, `pyro plugin sign` and `pyro plugin index` (with `--key`, the index is
signed too; re-sign it before it expires; see
[Command line](cli.md#signing-and-publishing-a-catalogue) and
[the reference](../plugins.md#signing-and-running-your-own-catalogue)).

Pyro's official plugin catalogue isn't live yet. Once it is, a plugin listed there shows as
**Approved by Pyro**, and you'll be able to submit yours with a pull request on its repository:
add a `plugins/<name>/` folder with your manifest, source and a `plugin.meta.yaml` saying
`author: github:<your-handle>`, and raise `version` for every later change. Its checks will build and install the plugin, and a maintainer
will review the source and the permissions it asks for (see
[the reference](../plugins.md#publishing-to-the-official-catalogue)).

A Go processor, for example:

```go
func process(ctx *pyro.Context, p *pyro.Process) error {
	if p.Phase == "pre" {
		p.SetVar("requestId", newID())
		p.Request.SetHeader("X-Request-Id", p.Vars["requestId"])
		return nil
	}
	p.Test("status below 500", p.Response.Status < 500, "")
	return nil
}
```

and the same in JavaScript:

```js
pyro.registerProcessor("request-id", (ctx, p) => {
  if (p.phase === "pre") {
    const id = "req-" + Date.now()
    p.setVar("requestId", id)
    p.request.setHeader("X-Request-Id", id)
    return
  }
  p.test("status below 500", p.response.status < 500)
})
```

JavaScript notes:
- There is no `console`; log with `pyro.log.info(...)` (the lines show in the response's console
  and in `pyro plugin test`).
- Assigning `p.vars.x = …` or replacing `p.request = {…}` does not reach Pyro. Call
  `p.setVar(name, value)` and change the request object you were given (`setHeader` and so on).
- Open connections with `pyro.dial` inside your handlers. A `pyro.dial` at the top level of the
  script runs when the plugin is installed, before it is approved, and fails.
- If the script has a syntax error or throws while loading, the install fails with the JavaScript
  error and its position.
- `plugins/examples/redis-js` in the Pyro repository is a complete example: a Redis protocol
  plugin in one `plugin.js`.

### JavaScript or Go?

| | JavaScript | Go |
|---|---|---|
| Build step | none | `go build` for `wasip1` (done by `pyro plugin dev`) |
| Speed | about 17 times slower than Go on compute-heavy code | native speed |
| First use | Pyro compiles its JavaScript engine once, about 7 s (then about 0.25 s from the cache); an instance starts in about 17 to 26 ms | an instance starts in 2 to 4 ms |
| Default limits | 256 MB memory, 32 calls at once | 128 MB memory, no cap on calls |
| Best for | quick request types, signing and processors; anything run by hand or in small runs | heavy load tests, parsing or compression work |

Both run in the same sandbox, with the same permissions and approval. For a plugin used
at thousands of calls a second, use Go. The JavaScript engine adds about 4.6 MB (compressed)
to Pyro itself.

### Limits

A manifest's `limits` section sets two caps. Both are shown when you approve the plugin.
`memoryMB` is the most memory one copy of the plugin may use (default 128 for Go, 256 for
JavaScript, at most 1024); past it a call fails with `plugin <name> ran out of memory` and
the next call starts fresh. `maxInstances` is how many copies may run at once (default 32 for JavaScript, unlimited
for Go): further calls wait for a free one, and a call that times out while waiting fails with
`plugin <name> is busy: all <n> instances in use`. A load test warns before it starts when a
plugin's `maxInstances` is below the test's peak number of virtual users, since the extra
users would queue. Plugins get the real clock and real random numbers (`Date.now()` and
`Math.random()` work), but cannot sleep: to wait, read from a connection with a timeout.

The manifest (`pyro-plugin.yaml`), the SDK API, the JavaScript API, the ABI and the security
model are described in [plugins.md](../plugins.md).
