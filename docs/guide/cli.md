# Command line

`pyro <command> --help` prints the same information. Commands that work on a workspace take
`-w <dir>`. Without it they use the current folder if it has `pyro.yaml`, otherwise
`~/.pyro/workspace`.

## pyro serve
Start the engine and the web UI.

```sh
pyro serve --open
pyro serve -w my-api -p 0
```

| Flag | Meaning |
|---|---|
| `-w, --workspace` | Workspace folder |
| `-p, --port` | Port (default 7878; `0` picks a free port) |
| `--host` | Address to bind (default `127.0.0.1`) |
| `--open` | Open the UI in a browser |
| `--no-token` | Disable the session token (loopback only; for development) |
| `-o, --out` | Stream every load test's live metrics: `influxdb=URL`, `prometheus=URL`, `json=FILE`, `csv=FILE` |
| `--agent` | Load agents for distributed tests (`host:port`, repeat or comma-separate) |
| `--agent-listen` | Accept agents that connect out, e.g. `:7980` |
| `--agent-token` | Token for the agents (default `$PYRO_AGENT_TOKEN`) |
| `--agent-insecure` | Skip TLS verification for `https` agents |
| `--team` | Run the multi-user [team server](team-server.md) instead of a single workspace |
| `--data` | With `--team`: data directory (default `~/.pyro/team`) |
| `--database` | With `--team`: PostgreSQL URL (default: SQLite in the data directory) |
| `--env-file` | With `--team`: read settings from this file (default: `.env` in the current folder) |
| `--config` | With `--team`: settings file (default `<data>/server.yaml`) |
| `--public-url` | With `--team`: the address people open, e.g. `https://pyro.example.com` |
| `--signup`, `--signup-domain` | With `--team`: who may create an account (`invite-only`, `open`, `domains`) |
| `--tls-cert`, `--tls-key` | With `--team`: serve HTTPS |
| `--max-loads` | With `--team`: load tests that may run at once across all projects (default 2) |

```sh
pyro serve --team --host 0.0.0.0 --public-url https://pyro.example.com --signup domains --signup-domain example.com
```

## pyro admin
Manage a team server's accounts (on the server machine; works while it runs). All take
`--data`, `--database` and `--env-file`, like `serve --team`.

| Command | Does |
|---|---|
| `create-user <email>` | Create an account; asks for the password (`--name`, `--admin`) |
| `reset-password <email>` | Set a new password and sign the account out everywhere |
| `set-admin <email>` | Make the account a server administrator (`--revoke` to undo) |
| `disable <email>`, `enable <email>` | Turn an account off (signing it out everywhere) or back on |
| `users` | List accounts |

## pyro init
Create a workspace.

```sh
pyro init my-api --sample
```

| Flag | Meaning |
|---|---|
| `--name` | Workspace name (defaults to the folder name) |
| `--sample` | Add an example collection and environment |

## pyro import
Import Postman, OpenAPI/Swagger, HAR, JMeter or cURL. The format is detected; `-` reads
standard input.

```sh
pyro import shop.postman_collection.json staging.postman_environment.json
pbpaste | pyro import - --into shop
```

| Flag | Meaning |
|---|---|
| `--into` | Add to an existing collection or folder |
| `--report` | Write the import report(s) as JSON to a file |

## pyro export
Export a collection, or an environment, as Postman v2.1 JSON.

```sh
pyro export shop -o shop.postman_collection.json
pyro export -e staging -o staging.postman_environment.json
```

| Flag | Meaning |
|---|---|
| `-o, --output` | File to write (default: standard output) |
| `-e, --environment` | Export this environment instead |

## pyro run
Run requests as a functional test suite. Exits 1 if any request or test fails.

```sh
pyro run payments -e staging
pyro run payments/orders -d data/users.csv --junit results.xml
```

| Flag | Meaning |
|---|---|
| `-e, --environment` | Environment name |
| `-d, --data` | CSV or JSON file; one iteration per row |
| `-n, --iterations` | Iterations (default: data rows, or 1) |
| `--delay` | Wait between requests, e.g. `200ms` |
| `--think` | Wait each request's think time, as a load test would |
| `--bail` | Stop at the first failed request |
| `--timeout` | Per-request timeout (default 30s) |
| `--junit`, `--json` | Write a JUnit XML or JSON report |
| `--html`, `--xlsx`, `--csv` | Write a printable HTML, Excel or CSV [report](reports.md) |
| `--report-to`, `--project` | Upload the report to a team server project (token in `$PYRO_TOKEN`) |
| `--insecure` | Skip TLS certificate verification |
| `-q, --quiet` | Only print failures and the summary |

## pyro load
Run a load test (a name from `loadtests/`, or a plan file). Exits non-zero unless every
threshold passes. When a plugin the test uses runs fewer calls at once than the test's peak
VUs, a `Warning:` line on stderr says so before the run starts (the summary repeats it).

```sh
pyro load checkout-stress -e staging --html report.html
pyro load checkout-stress --agent 10.0.0.5:7979 --agent-token s3cret
```

| Flag | Meaning |
|---|---|
| `-e, --environment` | Environment (overrides the plan's) |
| `--html`, `--json` | Write an HTML report or the full JSON result |
| `--xlsx`, `--csv` | Write an Excel workbook or the per-request CSV |
| `--report-to`, `--project` | Upload the result to a team server project (token in `$PYRO_TOKEN`) |
| `-o, --out` | Stream live metrics (repeatable) |
| `--max-rps` | Cap requests per second across all VUs |
| `--max-vus` | Refuse plans needing more VUs (default 50000) |
| `-y, --yes` | Don't ask before targeting non-local hosts |
| `--insecure` | Skip TLS certificate verification |
| `-q, --quiet` | No live progress line |
| `--agent`, `--agent-listen`, `--agent-token`, `--agent-insecure` | Distributed testing ([Distributed](distributed.md)) |
| `--wait-agents`, `--wait-timeout` | With `--agent-listen`: how many agents to wait for, and for how long |

## pyro agent
Run a load agent for distributed tests.

```sh
pyro agent --token s3cret
pyro agent --connect https://controller.example.com:7980 --token s3cret
```

| Flag | Meaning |
|---|---|
| `--token` | Token controllers must present (default `$PYRO_AGENT_TOKEN`, else random and printed) |
| `-p, --port`, `--host` | Where to listen (default `0.0.0.0:7979`) |
| `--connect` | Dial out to a controller instead of listening: `host:port` or a URL (default `$PYRO_AGENT_CONNECT`). A team server takes its own address (`https://pyro.example.com`) and the token from Administration → Agents |
| `--tls-cert`, `--tls-key` | Serve TLS |
| `--insecure` | With `--connect`: skip TLS verification |
| `--name` | Name shown in results (default: host name) |
| `--max-vus` | Refuse shares needing more VUs (default 50000) |

## pyro mock
Serve a collection's saved examples as a mock API.

```sh
pyro mock shop --port 8090 --delay 200ms
```

| Flag | Meaning |
|---|---|
| `-p, --port`, `--host` | Where to listen (default `127.0.0.1:8090`) |
| `--delay` | Wait before each response |
| `-q, --quiet` | Don't log requests |

## pyro docs
Write an HTML API reference for a collection: `pyro docs shop -o shop-api.html`.

## pyro plugin
Manage plugins ([Plugins](plugins.md)).

| Command | Does |
|---|---|
| `install <dir \| archive \| name[@version]>` | Install a folder, an archive, or a plugin from the catalogue (below). `--yes` approves its permissions; `--force` replaces a plugin whose signer changes |
| `list` | List installed plugins, with who signed each (`Approved by Pyro`, `Signed by <source>` or `Unsigned`) |
| `approve <name>` | Review and approve a plugin's permissions |
| `enable <name>`, `disable <name>` | Turn a plugin on or off |
| `remove <name>` | Uninstall |
| `search [query] [--index <url>]` | Search every catalogue source: name, version, signer, source and title. A source that can't be read prints `warning: <source>: <error>` and the others still answer |
| `new <dir> [--lang go\|js] --kind protocol\|auth\|processor --id <id>` | Create a plugin from a template. Go (the default) uses the published Go SDK (`--sdk` uses a local SDK copy instead). `--lang js` writes `plugin.js` (a working example of the kind), `pyro-plugin.yaml` with `runtime: js`, a `pyro.d.ts` that gives editors the `pyro` API, and a README; nothing to build. Either way, `pyro plugin dev <dir>` is the next step |
| `pack <dir>` | Package a built plugin as `.pyro-plugin` and print its sha256. Packing the same files again gives the same bytes, so the checksum is reproducible |
| `keygen [--out <base>]` | Make a signing key pair: `<base>.key` (encrypted private key) and `<base>.pub` (default base `pyro-signing`); refuses to overwrite; prints the public key and the `PYRO_PLUGIN_SOURCES` line for your users (below) |
| `sign <archive> --key <file> --author <id>` | Sign an archive, writing `<archive>.minisig` (below) |
| `index <dir> [--base-url <url>] [--out <file>] [--key <file>] [--valid-days <n>] [--revoked <file>]` | Build `index.json` from the archives in a directory; with `--key`, sign it too (below) |
| `outdated` | List installed plugins whose source has a newer version, or revoked theirs (below) |
| `update [name...] [--yes]` | Install the newest version of each named plugin (default: all with one) from the source it came from |
| `test <dir \| name>` | Run one call of a plugin and print the result (below) |
| `dev <dir>` | Rebuild and reinstall a plugin whenever its files change (below) |

### Installing from the catalogue
The catalogue is every plugin source you trust: the official Pyro source, the sources in
`PYRO_PLUGIN_SOURCES` (each `<name> <index-url> [<public-key>...]`, separated by `;` or newlines)
and `PYRO_PLUGIN_INDEX` (one unsigned source named `Custom`). A source with keys only lists, and
only installs, archives signed with one of them.

```sh
export PYRO_PLUGIN_SOURCES="Acme https://plugins.acme.internal/index.json RWQ...key"
pyro plugin search redis
pyro plugin install redis-js                 # newest version, from the first source that has it
pyro plugin install redis-js@0.1.0 --source Acme
pyro plugin install redis-js-0.1.0.pyro-plugin   # checks redis-js-0.1.0.pyro-plugin.minisig if Acme has its key
```

| Flag | Does |
|---|---|
| `--source <name>` | Install by name from this source only. Without it the first source that has the plugin wins, and if an earlier source can't be read the install stops rather than guess |
| `--index <url>` | Use only this index, as the unsigned source `Custom` (install and search) |
| `--sig <file>` | An archive's signature file. It must verify with the keys of one of your sources, or the install is refused; it is never installed as unsigned. Without `--sig`, an `<archive>.minisig` beside the archive is checked the same way when one of your sources has its key; when none does, Pyro warns `warning: <archive>.minisig not checked: no configured source has its key` and goes on as if there were no signature file (a signature that a source's key fails to verify is still refused) |
| `--force` | Replace an installed signed plugin with one from a different signer, or an unsigned one, or install an older version than the one installed |
| `--yes`, `-y` | Approve the plugin's permissions without asking |

An archive with no signature file (or with an unchecked one) is looked up in your keyed sources by checksum, so a file
downloaded from a catalogue still shows who signed it. A folder is installed as `Unsigned`.
After installing, Pyro prints `Signer: <label> (author <author>)` (the author comes from the
signature) or `Signer: Unsigned`; installing from a source without keys also warns
`warning: <name> from <source> is unsigned`. Replacing a plugin that was installed signed, with
one from another signer or an unsigned one, stops with
`<name> is installed Signed by Acme; this one is Unsigned. Pass --force to replace it`; a changed
signer always needs approving again. Installing an older version stops with
`<name> 0.2.0 is installed; 0.1.0 is older. Pass --force to install it anyway`. A version its
source revoked can't be installed: `<name>@<version> was revoked by <source>: <reason>`.
`pyro plugin dev` and `pyro plugin test` replace an installed plugin with your local copy without
asking.

With `PYRO_PLUGIN_REQUIRE_SIGNED=1`, only plugins a source's key verifies install, and installed
unsigned plugins show `blocked: unsigned` in `pyro plugin list` and don't run; folders, unsigned
archives, `pyro plugin dev` and `pyro plugin test <dir>` are refused with
`unsigned plugins are blocked by policy (PYRO_PLUGIN_REQUIRE_SIGNED)`.

### Updates and revocations
`pyro plugin outdated` checks each plugin installed from the catalogue against its source:

```
redis-js       0.1.0     -> 0.2.0     Acme
tcp            0.3.0     -> -         Acme       REVOKED: leaks the auth header
Update with: pyro plugin update [name...]
```

`pyro plugin update` installs the newest version from the same source (so the signer stays the
same) and asks you to approve permissions that changed (`--yes` approves them). Both also record
revocations: a revoked plugin shows `revoked` in `pyro plugin list` and stops running until you
update or remove it. A source that can't be read prints a warning and its plugins are skipped.
`pyro serve`, the team server and `pyro agent` run the same check at start and every 6 hours.

### Signing and publishing a catalogue
Sign your plugins so people can check who published them, and list them in an index you host.
See [Plugins](plugins.md#signing-and-running-your-own-catalogue) for the whole flow.

```sh
pyro plugin keygen                      # once: pyro-signing.key (secret) and pyro-signing.pub
pyro plugin pack ./my-plugin            # my-plugin-0.1.0.pyro-plugin
pyro plugin sign my-plugin-0.1.0.pyro-plugin --key pyro-signing.key --author github:alice
pyro plugin index ./catalogue --base-url https://plugins.example.com
```

The key's password comes from `PYRO_SIGNING_PASSWORD`, or `keygen` and `sign` ask for it without
echoing (`keygen` asks twice; an empty password is refused). `--author` is who your users will see
as the publisher: 1 to 100 characters from letters, digits and `._:@/+-`, for example
`github:alice`. The signature also records the plugin's name and version from the archive, so
none of the three can change afterwards. Keys and signatures are minisign files: `minisign -V -m
<archive> -p <base>.pub` verifies them.

`index` lists every `*.pyro-plugin` in the directory. Archives with a `.minisig` next to them are
listed with their signature and author; an archive without one is listed unsigned and gets a
warning. Titles, descriptions and kinds come from each manifest and `repository` from its
`homepage`. Entry `url`s are the file names (relative to the index), or `<base-url>/<file name>`.
Entries are sorted by name then version and the file is the same on every run, so it diffs cleanly.

`--key <file>` also signs the index itself, writing `index.json.minisig` (publish it next to
`index.json`). Its signature records when it was signed and when it expires (`--valid-days`,
default 30). Once Pyro has read a signed index from your source, it refuses an older one, an
expired one or an unsigned one, so re-sign it before it expires (a scheduled job works; the
registry template does it weekly). `--revoked <file>` takes a YAML list of withdrawn versions:

```yaml
- name: my-plugin
  version: 0.1.0      # leave out to revoke every version
  reason: leaks the auth header
```

Revoked versions are left out of the index (with a note on stderr) and listed under `revoked`.
Pyro honours a keyed source's revocations only from a signed index.

### pyro plugin dev
Develop a plugin with a save-and-see loop. `pyro plugin dev <dir>` installs the plugin, then watches
the directory (dot-files and `node_modules` are ignored) and reinstalls on every change. A Go plugin
is built first with `GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared`; a JavaScript plugin is
just installed. Your permissions (network addresses, memory limit) are approved for you and printed
when they are new or change. A running `pyro serve` picks the new version up within about a second.

```
✓ redis 0.1.0 installed (built in 1.4s)
  approved network: localhost:6379
✗ build failed:
./main.go:12:2: undefined: foo
```

When a build or install fails the error is printed and the previous version stays installed and
working; fix the file and save again. Press Ctrl-C to stop.

| Flag | Does |
|---|---|
| `--interval 500ms` | How often to look for changes |
| `--once` | Build and install once, then exit with a non-zero status if that fails (for scripts and CI) |

### pyro plugin test
Try a plugin without building a collection around it. A directory is installed into a temporary
folder first and its permissions are approved for that run only; a name must be an installed,
approved plugin. When the plugin provides one feature the kind flag is optional; otherwise pick
one with `--protocol <id>`, `--auth <id>` or `--processor <id>`.

```sh
pyro plugin test ./my-plugin --protocol redis --url redis://localhost:6379 --body 'PING'
pyro plugin test ./my-plugin --auth sign --url https://api.example.com/orders --body '{}' --param secret=s3cret
pyro plugin test ./my-plugin --processor check --phase post --status 200 --response-body '{"ok":true}'
pyro plugin test redis --json
```

| Flag | Does |
|---|---|
| `--url`, `--method`, `--body`, `--header k=v` | The request to send (headers repeat) |
| `--opt k=v` | Request options for a protocol plugin (the manifest's fields) |
| `--param k=v` | Auth parameters, or a processor's options |
| `--config k=v` | The plugin's settings (directories only; an installed plugin uses its saved ones) |
| `--phase pre\|post` | Processor phase (default `post`) |
| `--status n`, `--response-body b` | The response a `post` processor sees (default 200, empty) |
| `--json` | Print the result as JSON, with the plugin's log lines in `logs` |
| `--timeout d` | Give up after this long (default `30s`) |

A protocol prints the response; an auth plugin prints the request after signing; a processor
prints each test as `PASS` or `FAIL`, the variables it set and any rewritten request. Each shows
the call time. Plugin log lines go to stderr. Compiled code is cached in your plugins folder, so
only the first run of a JavaScript plugin pays for compiling the JavaScript runtime. The exit code is 1 when the call fails or a processor test fails.

## pyro version
Print the version and build information.

## Environment variables

| Variable | Used for |
|---|---|
| `PYRO_AGENT_TOKEN` | The agent token (controller and agents) |
| `PYRO_AGENT_CONNECT` | `pyro agent`: the controller to dial out to, as `--connect` |
| `PYRO_MODE` | `agent` makes `pyro serve` run `pyro agent` instead (configured by the variables above), so a container's default command can start an agent; `server` or empty is the default |
| `PYRO_SMTP_PASSWORD` | Team server: password for the `smtp` settings |
| `PYRO_TOKEN` | `pyro run` / `pyro load --report-to`: a personal access token for the team server |
| `PYRO_DATABASE_URL`, `PYRO_DATA_DIR`, `PYRO_HOST`, `PYRO_PORT`, `PYRO_PUBLIC_URL`, … | Team server settings; see [Team server](team-server.md#settings-from-env-and-the-environment) |
| `PYRO_INFLUXDB_TOKEN` | InfluxDB 2.x output token |
| `PYRO_PLUGIN_SOURCES` | Plugin catalogue sources: `<name> <index-url> [<public-key>...]` entries separated by `;` or newlines; a source with keys only accepts archives signed with them |
| `PYRO_PLUGIN_OFFICIAL` | `off` leaves out the official Pyro plugin source |
| `PYRO_PLUGIN_INDEX` | One more plugin index URL, as an unsigned source named `Custom` (after `PYRO_PLUGIN_SOURCES`) |
| `PYRO_SIGNING_PASSWORD` | `pyro plugin keygen` and `sign`: the signing key's password (otherwise asked for) |
| `PYRO_PLUGINS_DIR` | Where plugins are installed (default `~/.pyro/plugins`) |
