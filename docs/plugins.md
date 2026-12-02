# Plugins (implemented in Phase 4)

Pyro plugins are WebAssembly modules (WASI, reactor mode) run by
[wazero](https://wazero.io), which is pure Go. They are sandboxed, run on every OS
and architecture, and can only reach the network addresses they declare and you approve.

Code: host in `pkg/engine/plugin`, Go SDK in `plugins/sdk/go`, examples in
`plugins/examples/{tcp,hmac,redis-js}`.

## What plugins can add
| Kind | Status | Purpose | Example |
|---|---|---|---|
| `protocol` | ✅ | A request type `plugin:<id>` (request/response) | Raw TCP (`plugins/examples/tcp`); Redis in JavaScript (`plugins/examples/redis-js`) |
| `auth` | ✅ | An auth type `plugin:<id>` that signs requests | HMAC-SHA256 (`plugins/examples/hmac`) |
| `processor` | ✅ | A pre/post processor `plugin:<id>` that sets variables, rewrites the request (pre) or reports checks (post) | HMAC sign/verify (`hmac-var` in `plugins/examples/hmac`) |
| streaming protocols | planned | Sessions like WebSocket (connect/send/receive) | MQTT |
| `assertion`, `extractor`, `datasource`, `reporter`, `importer`, `ui` | planned | | |

Plugin requests work everywhere HTTP requests do: the editor, scripts, assertions,
extractors, collection runs and load tests. In load results they are reported with the
plugin id where HTTP shows the method (e.g. `TCP`), under the `http_*` metric names.
A plugin auth type can sign any request (HTTP or plugin), set on a request, folder or collection.

## Manifest: `pyro-plugin.yaml`
```yaml
name: tcp                 # lowercase letters, digits, dashes
version: 0.1.0
abi: 1
title: Raw TCP
description: Send bytes over a TCP (or TLS) connection and read the reply.
author: Pyro
license: Apache-2.0
module: tcp.wasm          # the module file next to the manifest
provides:
  - kind: protocol        # or auth
    id: tcp               # request kind becomes plugin:tcp
    title: TCP
    urlPlaceholder: tcp://localhost:7000
    fields:               # rendered as a form; stored in request.options (auth: auth.params)
      - { key: readUntil, label: Read until, type: select, options: [delimiter, close, bytes, idle], default: delimiter }
      - { key: timeoutMs, label: Read timeout (ms), type: number, default: "5000", help: "…" }
capabilities:
  network: ["*:*"]        # host:port patterns; see below
config: []                # optional plugin-wide settings, same field format
limits: { memoryMB: 128 } # optional; see Limits below
```

`runtime` (optional) is `wasm` (the default) or `js`; it decides what `module` must be: a
`.wasm` file for `wasm`, a `.js` file for `js` (see [JavaScript plugins](#javascript-plugins)).

### Limits
- `limits.memoryMB`: the most memory one plugin instance may use. Default 128 for `wasm`,
  256 for `js`; at most 1024. It is enforced per plugin: an instance that tries to grow its
  memory past the limit traps, the call fails with
  `plugin <name> ran out of memory (limit <n> MB; raise limits.memoryMB)`, and the instance is
  discarded (the next call starts a fresh one). A trap counts as running out of memory when the
  plugin wrote `out of memory` to stderr (the Go runtime does) or its memory is within 10% of
  the limit; any other trap fails with `plugin crashed: …`. Plugins with the same limit share one
  runtime; all runtimes share the compilation cache in `<plugins dir>/cache`.
- `limits.maxInstances`: the most live instances of the plugin at once. Default 32 for `js`;
  0 (the default for `wasm`) means unbounded. It can't be negative. When every instance is
  in use, further calls queue until one is free. A call whose deadline (or cancellation)
  comes while it is still queued fails with `plugin <name> is busy: all <n> instances in use`
  (`plugin.ErrBusy` in Go). At most `maxInstances` idle instances are kept for reuse.
- Plugins get the real wall clock, a real monotonic clock (so they can measure durations)
  and cryptographic random numbers (`Date.now()`, `Math.random()`, Go's `time.Now` and
  `crypto/rand` all work), but no real sleep: the host never sleeps for them, and a sleep
  request returns at once, so a plugin can't block past its call's timeout. Don't rely on `time.Sleep`; a plugin that needs to wait should read from
  its connection with a timeout instead.
- The memory limit is part of what you approve: a plugin whose new version asks for a
  different `memoryMB` needs approval again. Approvals saved before limits existed count as
  128 MB.

Field `type`: `string`, `secret` (masked), `number`, `boolean`, `select` (with `options`),
`text` (multi-line). Values are strings and may contain `{{variables}}`, which Pyro resolves
before the plugin sees the request.

## Capabilities and approval
- `network` lists `host:port` patterns the plugin may connect to. `*` matches any host or
  any port, and host globs work (`*.example.com:443`). Hosts match **literally**: list both
  `localhost:*` and `127.0.0.1:*` if you use both.
- Plugins have no filesystem or environment access. They get the real wall clock, a real
  monotonic clock and cryptographic random numbers, but no real sleep. They can't open
  connections except through `net_dial`, which checks the capabilities on every call.
- A newly installed plugin is **not usable until approved**. Approval records the exact
  capability set and the memory limit. Upgrading to a version that asks for anything different needs approval
  again; reinstalling with the same capabilities keeps it.
- Approve in the Plugins tab, with `pyro plugin approve <name>`, or with
  `pyro plugin install … --yes`.
- Every call has a 60 s timeout (or the request's own), and connections a plugin leaves
  open are closed when the call ends. A crash or timeout discards that instance.

## ABI v1
Messages crossing the boundary are **JSON**, passed through the module's linear memory
(see [ADR 0005](adr/0005-json-abi-and-go-sdk.md) for why JSON instead of MessagePack).

**Exported by the plugin**
| Function | Purpose |
|---|---|
| `pyro_alloc(size u32) -> ptr u32` | Buffer for the host to write a message into |
| `pyro_free(ptr u32, size u32)` | Release a buffer the plugin returned |
| `pyro_invoke(ptr u32, size u32) -> u64` | Handle one message; returns `ptr<<32 \| len` of the JSON reply |
| `_initialize` | WASI reactor start (Go's `-buildmode=c-shared` provides it) |

**Messages** (host → plugin, and the reply):
```jsonc
{"op": "describe"}                                  // → {"abi": 1, "provides": [{"kind": "protocol", "id": "tcp"}]}
{"op": "execute", "id": "tcp", "request": {…}, "config": {…}}
                                                    // → {"response": {"status", "statusText", "headers", "body" (base64), "remoteAddr"}} | {"error": "…"}
{"op": "sign", "id": "hmac", "request": {…}, "params": {…}, "config": {…}}
                                                    // → {"request": {…headers, query, url updated}} | {"error": "…"}
{"op": "process", "id": "hmac-var", "phase": "pre" | "post", "request": {…}, "response": {…},
 "vars": {…}, "params": {…}, "config": {…}}
                                                    // → {"vars": {…to set}, "request": {…} (pre only), "tests": [{"name", "passed", "error"}]} | {"error": "…"}
```
The JavaScript runtime answers one more op, which the host sends to each new instance before
any other (a JS plugin's instances run only that plugin's script):
```jsonc
{"op": "load", "entry": "plugin.js", "files": {"plugin.js": "…source…"}}
                                                    // → {} | {"error": "plugin.js:3:1 SyntaxError: …"}
```
An instance whose `load` fails is closed, never pooled or sent anything else, and the call
fails with `plugin <name> failed to load: <the JS error>`.

For `process`, `request` is unresolved before the request (pre) and as sent after it (post);
`response` (post only) is `{status, statusText, headers, body (base64), timeMs}`; `vars`
holds every variable in scope; `params` are the processor's fields with variables resolved.
A pre-processor may change the method, URL, headers, query and text body. A processor's
manifest entry may list `phases: [pre]` or `[post]` (default both).
`request` is `{kind, name, method, url, headers, query, body, options}` with variables
resolved (except before the request in `process`). On install, Pyro calls `describe` and refuses modules that don't register
everything their manifest declares.

**Imported from the host (module `pyro`)**
| Function | Notes |
|---|---|
| `log(level u32, ptr, len)` | 0 debug, 1 info, 2 warn, 3 error; shown in the response's console |
| `net_dial(addrPtr, addrLen, tls u32, timeoutMs u32) -> i32` | Handle ≥ 1, or −1 (see `last_error`). Capability-checked. |
| `net_write(handle, ptr, len) -> i32` | Bytes written or −1 |
| `net_read(handle, ptr, cap, timeoutMs) -> i32` | Bytes read, 0 at EOF, −2 on timeout, −1 on error |
| `net_close(handle)` | |
| `last_error(ptr, cap) -> u32` | Copies the last error message |

## JavaScript plugins
A plugin with `runtime: js` is a script (`module: plugin.js`) instead of a WebAssembly
module. Pyro runs it on its built-in JavaScript runtime (goja compiled to WebAssembly,
embedded in the binary), so it needs no build step and gets the same sandbox, capability
checks, approval, timeouts and limits as a Go plugin. The script registers its handlers on
the global `pyro` object:
```js
pyro.registerProtocol("echo", (ctx, req) => {
  const conn = pyro.dial("localhost:7000", { timeoutMs: 5000 })
  try {
    conn.write(req.body + "\n")
    return { status: 0, statusText: "OK", body: conn.read({ timeoutMs: 2000 }) }
  } finally { conn.close() }
})
```
The script is plain ECMAScript run by goja: no modules (`require`/`import`), no `console`
(use `pyro.log`), no timers, no `fetch`; the network is `pyro.dial` only. If you write
TypeScript, compile it to a single `plugin.js`.

### JavaScript API
`pyro plugin new --lang js` writes `pyro.d.ts` next to the script; it is the authoritative,
typed description of this API (and gives editors completion).

| API | Notes |
|---|---|
| `pyro.registerProtocol(id, (ctx, req) => …)` | A request type `plugin:<id>`. Return `{status, statusText, headers, body, remoteAddr}` (`headers` is `[{key, value}]` or `{name: value \| [values]}`; `body` is a string or bytes), or nothing for an empty response. Throw to fail the request. |
| `pyro.registerAuth(id, (ctx, req) => …)` | An auth type. Change `req` (usually `req.setHeader`) to sign the request. |
| `pyro.registerProcessor(id, (ctx, p) => …)` | A pre/post processor. `p.phase`, `p.request` (change it in the pre phase), `p.response` (`status`, `statusText`, `headers`, `body`, `bodyBytes`, `timeMs`; `null` in the pre phase), `p.vars` (the variables when the processor started; `setVar` updates it too), `p.setVar(name, value)`, `p.test(name, passed, message?)`. |
| `ctx.config`, `ctx.params` | The plugin's settings, and the fields of this request type, auth type or processor; strings with variables already resolved. |
| `req` | `kind`, `name`, `method`, `url`, `headers`, `query` (`[{key, value}]`), `body` (text), `options` (the manifest's `fields`), and `req.option(key, default)`, `req.header(name)`, `req.setHeader(name, value)`. |
| `pyro.dial(addr, {tls, timeoutMs})` | Opens a connection to `host:port`; an address the manifest's `network` capability doesn't list throws. A connection has `write(data)`, `read({timeoutMs, max})` (bytes, or `null` at end of stream; throws on timeout) and `close()`. Data is a string (UTF-8), `Uint8Array` or `ArrayBuffer`. Connections left open are closed when the call ends. |
| `pyro.log.debug/info/warn/error(...)` | Shown in the response's console. |
| `pyro.encoding.utf8`, `.base64`, `.hex` | `utf8.encode(text)` returns bytes and `utf8.decode(data)` returns text; for `base64` and `hex`, `encode(data)` returns text and `decode(text)` returns bytes. |
| `pyro.crypto.sha256(data)`, `pyro.crypto.hmacSHA256(key, data)` | Return bytes. |

Two things to know. Setting `p.vars.x = …` or replacing the request (`p.request = {…}`) does
not flow back to Pyro: call `p.setVar(...)` and change the request object you were given.
And `pyro.dial` belongs inside handlers: a call at the top level of the script runs at
install time, before the plugin is approved, and fails. A handler may be `async` as long as it
awaits nothing that needs real I/O (there is none besides `dial`).

- **Install rules:** the script must be valid UTF-8 and at most 4 MB (`plugin.js is not valid
  UTF-8`, `plugin.js is larger than 4 MB`). Install runs `load` and then `describe`, so a
  script with a syntax error, or one that throws while loading, fails to install with the
  JavaScript error and its position (`plugin.js:3:1 SyntaxError: Unexpected token }`).
  `load` and `describe` together get 30 seconds (compiling the runtime doesn't count), so a
  script that never finishes loading fails to install with `plugin timed out`.
- **Errors:** an exception thrown by a handler becomes the call's error, with the position
  where it was thrown (`plugin.js:2:9 Error: boom`); the instance stays usable.
- **Startup:** the runtime is compiled once per memory limit used by JS plugins: about 7 s
  the first time, about 0.25 s from the compilation cache after that. `pyro serve`,
  `serve --team` and `pyro agent` start the compile in the background for the ready
  (enabled and approved) JS plugins they find at start or reload, so requests don't wait for
  it; one that arrives during the compile waits for that same compile. Short commands
  (`pyro run`, `pyro load`, `pyro plugin test`) compile on the first JS request instead, and
  an install compiles it before verifying.
- **Limits:** defaults are 256 MB of memory and 32 live instances (calls at once); the
  runtime itself takes roughly 30–50 MB of that. Use a Go plugin for heavy load.
- `pyro plugin pack` and archives take the `.js` module like a `.wasm` one.

## Go SDK
Plugins build with the **standard Go toolchain** (1.24+); no TinyGo needed:
```go
package main

import pyro "github.com/codeen15/pyro/plugins/sdk/go"

func init() {
	pyro.RegisterProtocol("echo", pyro.ProtocolFunc(func(ctx *pyro.Context, req *pyro.Request) (*pyro.Response, error) {
		conn, err := pyro.Dial("localhost:7000", false, 5*time.Second)
		…
		return &pyro.Response{StatusText: "OK", Body: reply}, nil
	}))
}

func main() {}
```
```sh
GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o echo.wasm .
```
SDK API: `RegisterProtocol`, `RegisterAuth`, `Request` (`Option`, `Header`, `SetHeader`),
`Response`, `Context` (`Config`, `Params`), `Dial` → `Conn` (`Read`, `Write`, `Close`,
`SetReadTimeout`; `ErrTimeout`, `io.EOF`), `Logf`. Panics in plugin code become error replies.
`HandleOp(op, f)` adds an extra host operation for language runtimes (built-in ops cannot be replaced).

`pyro plugin new <dir> [--lang go|js] --kind protocol|auth|processor --id <id> [--sdk <path>]` scaffolds a plugin (`--lang js` writes a JavaScript plugin: `plugin.js`, `pyro.d.ts`, a `runtime: js` manifest; `--sdk` is Go only). The printed next step is `pyro plugin dev <dir>`.
The template requires the published SDK module `github.com/codeen15/pyro/plugins/sdk/go`
(v0.2.0, tagged `plugins/sdk/go/v0.2.0`); run `go mod tidy` before the first build. `--sdk`
points at a local copy instead (a `replace` directive), for working on the SDK itself. A Go plugin module is about 2–5 MB; instances start in 2–4 ms and are pooled
(one per concurrent call), so load tests pay that once per VU.

**Rust SDK: not written yet.** The ABI is language-neutral, so any language that targets
WASI and can export functions works.

## Developing: new, dev, test, pack
```sh
pyro plugin new ./redis --lang js --kind protocol --id redis    # or --lang go (the default)
cd redis                  # Go only: go mod tidy, once
pyro plugin dev .         # install now, and again on every save; Go plugins are rebuilt first
pyro plugin test redis --protocol redis --url redis://localhost:6379 --body PING
pyro plugin pack .        # <name>-<version>.pyro-plugin and its sha256
```
- `pyro plugin dev <dir> [--interval 500ms] [--once]` watches the folder, builds (Go) and
  installs, approves the capabilities in the manifest and prints them when they are new. A
  failed build or install is printed and the previous version keeps working. A running
  `pyro serve` reloads within about a second.
- `pyro plugin test <dir | name>` runs one call without a collection, reusing the plugins
  folder's compile cache so repeat runs are fast. See [Command line](guide/cli.md#pyro-plugin-test).
- `pyro serve`, `serve --team` and `pyro agent` watch the plugins folder (every second) and
  reload the manager when another process changes it; the UI hears of it on the `plugins`
  event topic. `state.json` writes are locked and re-read, so the CLI and a running server
  don't lose each other's changes. A call already running when its plugin is replaced
  finishes on the old version; one that looked the plugin up just before the swap is retried
  once on the new version (`plugin.ErrReloaded` in Go if it still loses the race).

## Installing and managing
```sh
pyro plugin install ./plugins/examples/tcp        # a directory with the manifest + module
pyro plugin install tcp-0.1.0.pyro-plugin         # an archive (zip)
pyro plugin install tcp                           # from the catalogue (first source that has it)
pyro plugin install tcp@0.1.0 --source Acme       # from one source
pyro plugin install tcp-0.1.0.pyro-plugin --sig tcp-0.1.0.pyro-plugin.minisig
pyro plugin install tcp --index https://…/index.json  # this index only, as the unsigned source Custom
pyro plugin list | approve <n> | enable <n> | disable <n> | remove <n>
pyro plugin outdated                              # newer or revoked versions in each plugin's source
pyro plugin update [name...] [--yes]              # newest version from the same source
pyro plugin search [query] [--index …]            # every source; unreadable ones are warnings
pyro plugin pack <dir>                            # writes <name>-<version>.pyro-plugin (same bytes every time), prints its sha256
make plugins                                      # builds and packs the examples into plugins/dist
```
Installs record their provenance (source, signer, signed author, key id). A catalogue install
verifies the archive against its source's keys. An archive file's `--sig` must verify against a
keyed source's keys or the install is refused. Without `--sig`, an `<archive>.minisig` beside it
is verified the same way when a keyed source has its key (a failed check is refused); when no
source has the key it is not checked (a warning says so). An archive with no checked signature is
looked up by sha256 in the keyed sources, and installs as Unsigned if none lists it. Folders
install as Unsigned.
Replacing a plugin installed with a verified signature by a different signer or an unsigned one
needs `--force` (`pyro plugin dev` and `test` always replace); any signer change resets approval.
Installing an older version than the installed one also needs `--force` (API: `409 downgrade`,
confirmed with `downgrade`); the same version again does not.
`list` shows the signer label (`Approved by Pyro`, `Signed by <source>`, `Unsigned`) and the
status (`ready`, `needs approval`, `disabled`, `broken`, `revoked`, `blocked: unsigned`).

### Updates and revocations
A check compares each installed plugin whose provenance names a configured source with that
source's index: a higher version there (verified, for a plugin installed verified) is an
update, and a matching entry in the index's `revoked` list is a revocation. Plugins with no
source (folders, unrecognised files) are not checked. `pyro serve`, the team server and
`pyro agent` run it at start and every 6 hours (`plugin.UpdateChecker`); `pyro plugin outdated`
and `update`, `GET /plugins/updates` and the UI's **Check for updates** run it on demand.

A revocation is recorded in `state.json` (`revoked`: source, version, reason). A revoked
plugin is listed with `revoked` set and `ready: false`, and calls fail with `ErrRevoked`. A
check that reads the source and no longer finds the revocation clears it; a check that can't
read the source keeps it; installing any version clears it. A revoked version is not listed
and installing it by name fails (`<name>@<version> was revoked by <source>: <reason>`; API:
`422 revoked`).

### Requiring signatures
`PYRO_PLUGIN_REQUIRE_SIGNED` (`1`, `true`, `yes` or `on`) allows only plugins whose signature a
configured source verified (`provenance.verified`). Other installs fail with
`ErrUnsignedBlocked` (API: `422 unsigned_blocked`), and unsigned plugins already installed are
listed with `blocked: true` and `ready: false` and don't run. It applies to the process that
reads it, so set it for every process sharing the plugins folder: the CLI, `pyro serve`, the
team server and agents. `GET /plugins` reports it as `requireSigned`.

Plugins install to `~/.pyro/plugins/<name>/` (or `$PYRO_PLUGINS_DIR`); approvals, enabled
state and settings are in `state.json` there; compiled modules are cached in `cache/`.
A running `pyro serve` picks up plugin changes made by the CLI within about a second, and the
UI's plugin list refreshes on its own (changes made in the UI apply immediately).

The UI's Plugins tab lists plugins, installs archives, shows capabilities with an Approve
button, toggles plugins on and off, edits settings and removes plugins. A request's
**Type** menu offers installed request types; the Auth tab offers installed auth types.

## Plugin index
An index is a JSON file; archive URLs may be relative to it, and every entry needs a sha256:
```json
{"plugins": [{"name": "tcp", "version": "0.1.0", "title": "Raw TCP", "kinds": ["protocol"],
              "url": "tcp-0.1.0.pyro-plugin", "sha256": "8da00d9e…",
              "author": "github:alice", "repository": "https://github.com/alice/tcp",
              "signature": "untrusted comment: signature from pyro\nRUQf6LRC…\ntrusted comment: pyro-plugin name=tcp version=0.1.0 author=github:alice\n…\n"}]}
```
| Field | |
|---|---|
| `name`, `version`, `url`, `sha256` | Required. `url` may be relative to the index |
| `title`, `description`, `kinds` | Shown when browsing |
| `signature` | The full text of the archive's `.minisig` file. Optional, but a source that has keys configured only lists signed entries it can verify |
| `author` | Who the entry says published it. Pyro shows the author from the signature's signed comment, not this field, so a catalogue cannot claim a different one |
| `repository` | Where the plugin's source code lives |

The index may also list revoked versions at the top level, next to `plugins`:
`"revoked": [{"name": "tcp", "version": "0.1.0", "reason": "leaks the auth header"}]` (no
`version` revokes every version). Revoked entries are never listed or installed. A keyless
source's revocations always apply; a keyed source's apply only when its index is signed.

### Signed index
A keyed source may sign the exact bytes of `index.json` with the same key, served next to it as
`index.json.minisig`. Its trusted comment is
`pyro-index signed=<unix seconds> expires=<unix seconds>` (a different prefix from plugin
signatures, so neither can stand in for the other). When the file is there, Pyro requires it
to verify against the source's keys and not be expired, and remembers the newest `signed` time
per source and index URL in `sources.json` in the plugins folder. From then on it refuses an
index signed earlier (`plugin index is older than one already seen`), an expired one
(`plugin index has expired`) or one with no signature (`plugin index is no longer signed`);
the source is reported as unreadable and the others still answer. A reply that isn't a minisign
file (a 404, or a host's fallback page) counts as no signature. Sources that have never served a
signed index are read as before. A new machine has no record, so it accepts any signed index
that hasn't expired: expiry is what bounds how stale a copy can be.
The CLI reads indexes from the catalogue sources: `PYRO_PLUGIN_SOURCES` (below) and `PYRO_PLUGIN_INDEX`, a
single unsigned source named `Custom`; `--index` uses one index alone. `pyro serve` and the team server read the same sources for the REST API and the UI (`GET /plugins/index`, `POST /plugins/index/install`; see `docs/api.md`), and refuse to start when `PYRO_PLUGIN_SOURCES` is malformed.
The UI's **Install a plugin** page lists the catalogue with a signer badge per entry (`Approved by Pyro`, `Signed by <source>` or `Unsigned`, plus the signed author), shows each unreadable source as a warning, and asks before a signer change (`Replace <name>?`, retrying with `replace`) or an older version (`Install an older <name>?`, retrying with `downgrade`); a plugin's page shows the same badge in its header and approval panel, an **Update** button when its source has a newer version, and the reason when it was revoked. With `PYRO_PLUGIN_REQUIRE_SIGNED`, the page says so and disables **Install** on unsigned entries.

## Signing and running your own catalogue
Plugin archives are signed with [minisign](https://jedisct1.github.io/minisign/) (prehashed
Ed25519), so the stock `minisign -V` verifies Pyro's signatures. The signature's signed
(trusted) comment is exactly `pyro-plugin name=<name> version=<version> author=<author>`, which
ties the signature to one plugin version and one author.

```sh
pyro plugin keygen --out acme                      # acme.key (encrypted, keep secret) + acme.pub
pyro plugin pack ./my-plugin -o catalogue/my-plugin-0.1.0.pyro-plugin
pyro plugin sign catalogue/my-plugin-0.1.0.pyro-plugin --key acme.key --author github:acme
pyro plugin index catalogue --base-url https://plugins.acme.internal
```
Upload the directory (the archives and `index.json`; the `.minisig` files are already inside the index) to any static host
over https. `keygen` prints the line your users add to trust the catalogue:

```sh
PYRO_PLUGIN_SOURCES="Acme https://plugins.acme.internal/index.json <public key>"
```
Each entry is `<name> <index-url> [<public-key>...]`; separate entries with `;` or new lines.
A source with keys lists only entries whose signature verifies against one of them, and refuses
an install whose archive does not match its signature. A bad signature is never treated as
unsigned. To rotate a key, list both public keys for a while.

To sign the index too, add `--key` (and `--revoked revoked.yaml` to withdraw versions):

```sh
pyro plugin index catalogue --base-url https://plugins.acme.internal --key acme.key --valid-days 30
```

Upload `index.json.minisig` with the index, and re-sign before it expires: once your users have
seen a signed index, an expired one stops the source from loading (see [Signed index](#signed-index)).

Re-run `pyro plugin index` after adding archives; it keeps the order stable, so the index diffs
cleanly in version control. `pyro plugin sign` reads the plugin's name and version from the
archive; if you change the archive, sign it again (`index` refuses a signature that is for a
different name or version).

## Publishing to the official catalogue
The official catalogue is the `codeen15/pyro-plugins` repository. Its CI builds every plugin from
source, signs the archives and publishes `index.json` to GitHub Pages; Pyro lists those entries
as `Approved by Pyro`. To add or update a plugin, open a pull request there:

1. Add `plugins/<name>/` with the plugin's `pyro-plugin.yaml` and source (a Go plugin's `go.mod`
   and code, or a JavaScript plugin's script). The folder name is the plugin's `name` (lowercase letters, digits and hyphens). No built
   `.wasm` is committed: when the folder has a `go.mod`, the build runs
   `GOOS=wasip1 GOARCH=wasm go build` to the manifest's `module`.
2. Add `plugin.meta.yaml` with `author: github:<handle>`. The author is signed into the
   signature and shown to users; it follows the same rule as `pyro plugin sign --author`
   (letters, digits and `._:@/+-`, at most 100 characters).
3. Raise `version` in `pyro-plugin.yaml` when you change an existing plugin. The check fails a
   changed plugin whose version equals, or is lower than, the one on `main`.
4. Optionally add `test.args`, one line of `pyro plugin test` arguments (for example
   `--protocol redis --url redis://127.0.0.1:6379 --body PING`), run as part of the build; it
   must pass without network access. The line is split on whitespace and there is no shell
   quoting, so an argument cannot contain a space.

`scripts/build.sh <out-dir> [plugin...]` in that repository does what the check does: it
validates `plugin.meta.yaml`, builds, runs `pyro plugin pack`, installs the archive into a
throwaway plugins folder to prove it loads, and runs `pyro plugin test` when `test.args`
exists. It stops at the first failing plugin and names it. Reviewers look at the source, the
reason for every `capabilities.network` entry, and that the title and description match what
the code does.

## Setting up the catalogue (maintainers)
`deploy/plugin-registry/` in the Pyro repository is the template for the `pyro-plugins`
repository: the build script, a `check.yml` (pull requests: build what changed, require a
higher version, a valid `plugin.meta.yaml` and a `revoked.yaml` that parses), a `publish.yml`
(pushes to `main` and weekly: a `build` job builds and tests every plugin with no secrets, a
`sign` job copies only the archives the manifests name, signs them, writes the index with
`revoked.yaml` and signs it for 30 days, and `deploy` publishes to Pages), `revoked.yaml`,
CODEOWNERS, a pull request template and a README. Nothing in it
runs in the Pyro repository's own CI; GitHub only reads workflows from the root `.github/`.

One-time setup, also in the template's README:

1. Create `codeen15/pyro-plugins` and copy the template's contents into it (including `.github/`).
2. `PYRO_SIGNING_PASSWORD=<password> pyro plugin keygen --out pyro-plugins`; keep the `.key`
   file as an offline backup.
3. Create a GitHub environment `plugin-signing` limited to the `main` branch and add the
   secrets `PYRO_SIGNING_KEY` (the content of the `.key` file) and `PYRO_SIGNING_PASSWORD` to
   it. Only the publish workflow's `sign` job uses that environment, and it never runs plugin
   code (it takes the built archives as an artifact). It writes the key to a temporary file with
   mode 0600, signs each archive with `--author` from its `plugin.meta.yaml`, and deletes the
   file; neither value is printed.
4. Enable Pages with the GitHub Actions source and run **Publish catalogue** once.
5. Put the Pages `index.json` URL and the public key into `officialIndexURL` and `officialKeys`
   in `pkg/engine/plugin/source.go` and release Pyro (see `docs/releasing.md`). Until both are
   set the official source is inert. Once set, an invalid value (a URL that isn't https, a key
   that doesn't parse) makes every command that reads the sources fail at startup
   (`plugin.CheckOfficial`), unless `PYRO_PLUGIN_OFFICIAL=off`.

Both workflows install Pyro with `go install github.com/codeen15/pyro/cmd/pyro@$PYRO_VERSION`
using the Go minor of Pyro's `go.mod` (`go-version: '1.27.x'`; bump it with `PYRO_VERSION`);
`PYRO_VERSION` is a commit that predates `index --key` and `--revoked`, so it must move to the
first release tag with them (Phase 19) before the first publish. Since the index is rebuilt from the repository on each push, it lists only the
current version of each plugin.
