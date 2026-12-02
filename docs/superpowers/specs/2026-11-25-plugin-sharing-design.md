# Phase 18: Plugin sharing — design

## Intent

Pyro plugins should be shareable two ways, both of which the owner wants:

- **Publicly, through an official curated catalogue.** Developers add their plugin to a
  `pyro-plugins` repository, maintainers review and approve it, and every Pyro (our own
  server, a self-hosted team server, a personal `pyro serve`) can browse and install it
  out of the box. Only approved plugins are listed from the official catalogue.
- **Privately, for self-hosters.** A company running its own Pyro can install its own
  plugins (as today) and can add its own sources by setting an environment variable.

Exit criterion (roadmap): install a community plugin from the app and know who signed it.

## Goals

1. An official index, built and signed by the `pyro-plugins` repo's CI from reviewed source,
   built into every Pyro build (URL + public key) and enabled by default.
2. Every entry carries a **per-plugin minisign signature**; Pyro verifies it before
   installing and refuses entries from a keyed source whose signature fails.
3. Extra sources from the environment, each with its own name, index URL and (optional)
   public key; the official source can be turned off.
4. The UI and CLI show, for every plugin in a catalogue and every installed plugin, who
   signed it: "Approved by Pyro", "Signed by <source name>", or "Unsigned", plus the
   author.
5. Tooling so the official repo and any company use the same commands to make keys, sign
   archives and build an index.

## Non-goals

- A UI for managing sources (sources come from the environment).
- An admin policy that blocks unsigned or locally built plugins. Self-hosters can always
  install their own plugins; this can come later.
- Update notifications for installed plugins, revocation lists, or protection against an
  index rolling back to an older (still validly signed) version.
- Sigstore/cosign, transparency logs, or author-held keys. Signing is by the source's
  key only; the author is recorded in the signed note.
- A web catalogue site beyond the JSON index.

## Anti-goals (would make this a failure even if it works)

- An official-catalogue plugin installing when its signature doesn't verify, or a signature
  for one plugin being accepted for another (different name/version/author).
- Locking out the local developer loop: `pyro plugin dev`, `install <dir>` and archive
  upload must keep working without any key.
- Breaking air-gapped servers: verification must work offline from the index's contents
  (no online lookups beyond fetching the index and archive).
- CGO or a heavy dependency tree.

## Constraints

- `pkg/engine` never imports `internal/...`; signing/verification lives in
  `pkg/engine/plugin`.
- Pure Go: use the minisign format through a small pure-Go library (e.g. `aead.dev/minisign`,
  which depends only on `golang.org/x/crypto`, already in go.mod) or an equivalent
  hand-written verifier over Ed25519 + BLAKE2b if the library is unsuitable. The format
  must interoperate with the reference `minisign` tool (keys and signatures made by one
  verify in the other).
- The existing https rule stays: index and archive URLs must be https except on loopback.
- Docs updated in the same change: `docs/plugins.md` (index format, signing, sources),
  `docs/guide/` (installing from the catalogue, signer labels, adding a source),
  `docs/guide/cli.md` (new commands/flags/env), `docs/api.md` (changed plugin endpoints),
  `SECURITY.md` (plugin trust), `docs/roadmap.md` (phase status), CHANGELOG.

## Approaches considered

- **A. One signature over the whole index.** Smallest change, but an archive alone proves
  nothing, so an uploaded or hand-passed `.pyro-plugin` can't be checked.
- **B. Per-plugin minisign signatures (chosen).** Each archive gets its own signature whose
  trusted comment binds name, version and author. Works for archives however they arrive,
  companies use the same scheme with their own key, keys fit in an env variable, and it is
  the format the roadmap named. Slightly more work than A.
- **C. Sigstore keyless.** No key to guard, but a large dependency, online transparency-log
  verification (bad for air-gapped servers), and self-hosters would need keys anyway.

The owner chose B. Submissions are **source folders built by the repo's CI** (my call from
"developers upload their plugins": reviewers approve the code, and the signed archive is
exactly what CI built from it).

## Design

### Signatures

- Format: minisign (Ed25519, prehashed BLAKE2b-512 variant `ED`), standard `.minisig` text.
- The **trusted comment** (covered by the global signature) is a fixed, parseable line:

  `pyro-plugin name=<name> version=<version> author=<author>`

  `<author>` is a short identity such as `github:alice` (no spaces). Tokens are
  space-separated `key=value`; values contain no spaces.
- Verification happens in two steps, because the archive is only downloaded at install:
  - **At listing (search):** minisign's global signature covers the file signature plus the
    trusted comment, so it can be checked without the archive. An entry is listed as signed
    when its global signature verifies against one of the source's keys and the trusted
    comment's `name`, `version` and `author` equal the entry's. This proves the key holder
    signed a file with exactly that name, version and author.
  - **At install:** the full signature verifies over the downloaded archive bytes, and the
    comment's `name` and `version` also equal the archive manifest's.
  Any mismatch at either step is a refusal with a message naming what differed. The author
  shown anywhere (catalogue, provenance) comes only from the signed trusted comment, never
  from the unsigned index field.
- A source may list several public keys (key rotation). The official source's keys are
  constants in `pkg/engine/plugin`.

### Index format (backwards compatible)

Entries gain optional fields:

```json
{"plugins": [{"name": "tcp", "version": "0.1.0", "title": "Raw TCP", "kinds": ["protocol"],
              "url": "tcp-0.1.0.pyro-plugin", "sha256": "8da0…",
              "author": "github:alice", "source": "https://github.com/…/plugins/tcp",
              "signature": "untrusted comment: …\nRUQ…\ntrusted comment: pyro-plugin name=tcp version=0.1.0 author=github:alice\n…"}]}
```

`signature` is the full `.minisig` text. sha256 stays required and checked. The signature
may also be published as `<archive>.minisig` beside the archive.

### Sources

- A **source** is `{name, indexURL, keys []}`. Pyro always knows the built-in **official**
  source (`name: "Pyro"`, URL and keys compiled in) unless `PYRO_PLUGIN_OFFICIAL=off`.
- `PYRO_PLUGIN_SOURCES` adds sources: entries separated by `;` or newlines, each
  `<name> <index-url> [<public-key>...]` separated by spaces. Example:
  `PYRO_PLUGIN_SOURCES="Acme https://plugins.acme.internal/index.json RWQf6LRCGA9i53mlYecO4IzT51TGPpvWucNSCh1CBM0QTaLn73Y7GFO3"`.
- `PYRO_PLUGIN_INDEX` keeps working as one source named `Custom` with no key.
- **Keyed source:** only entries that pass the listing check are listed, and only those
  that also pass the install check install; others are hidden from search and refused on
  install (the CLI says why; the API logs them).
- **Keyless source:** entries list and install as **Unsigned** (sha256 still checked), with an
  "Unsigned" label in the UI and a warning in the CLI.
- Same configuration for `pyro serve`, `serve --team`, `pyro agent` and the CLI.
- When the same plugin name appears in several sources, search shows one row per source;
  install takes an optional source. Without one, the official source wins, then sources in
  the order configured (`PYRO_PLUGIN_SOURCES`, then `PYRO_PLUGIN_INDEX`). *(my call)*
- **The official source stays inert while its constants are empty** (not listed, no error,
  `indexConfigured` false if nothing else is configured), so builds before the owner
  creates the repo and key behave as today. *(my call)*
- Fetching a source uses a short timeout (about 10 s); a failed source is reported per
  source and doesn't fail the others.

### Recording who signed it

- Installing records provenance in the plugins folder's `state.json` for that plugin:
  `{source, signer, author, keyID, verified: true|false}`. `Info` exposes it (JSON
  `provenance`). Installs from a directory, `plugin dev`, or an archive with no matching
  signature record `verified: false` ("Unsigned" / "Local").
- Uploading an archive (UI or `pyro plugin install file.pyro-plugin`) is verified when a
  signature is available: from `--sig <file>` (CLI), or a `<archive>.minisig` next to the
  file (CLI), or by matching the archive's sha256 against configured keyed sources
  (UI and CLI). Otherwise it installs as Unsigned, as today. *(my calls below)*
  - Sources that can't be reached during that lookup are skipped; the archive installs as
    Unsigned and the response says which sources couldn't be checked.
  - An archive whose sha256 matches a keyed entry but whose signature or comment fails is
    **refused**, as is an archive given an explicit `--sig` that doesn't verify. A bad
    signature is never downgraded to Unsigned.
- Installed plugins stay keyed by name (one plugin per name, as today). Replacing a plugin
  replaces its provenance. *(my calls:)*
  - Replacing a plugin with one from a **different signer** (e.g. "Approved by Pyro" →
    Unsigned, or Pyro → Acme) needs confirmation: a dialog in the UI, `--force` in the CLI
    and `"replace": true` in the API; otherwise it's refused with a message naming both
    signers. Same-signer updates need no confirmation.
  - A change of signer also **resets approval**, like a capability change does today, so the
    plugin can't run until someone approves it with the new signer shown.
  - `pyro plugin dev` always installs as Local and is exempt from the confirmation (it's the
    author's own loop).
- Existing installs with no provenance show as Unsigned.

### CLI

- `pyro plugin keygen [--out <base>]` writes a minisign key pair (`<base>.key` encrypted
  with a password from a prompt or `PYRO_SIGNING_PASSWORD`, `<base>.pub`), compatible with
  `minisign`.
- `pyro plugin sign <archive> --key <file> --author <id>` writes `<archive>.minisig` with the
  trusted comment above (name/version read from the archive's manifest).
- `pyro plugin index <dir> [--base-url <url>] [--out index.json]` builds an index from the
  archives and `.minisig` files in a folder (title, description, kinds from manifests;
  author from the signature), sorted, deterministic.
- `pyro plugin search` and `install` use all configured sources; `--index` still works as a
  one-off keyless source; `install --source <name>` picks one; search output gains source
  and signer columns; `pyro plugin list` gains a signer column.

### API and UI

- `GET /api/v1/plugins/index?q=` returns entries from every source, each with `source`,
  `signer` (`"Pyro"`, the source name, or empty), `verified`, `author`. Sources that fail to
  load come back as per-source errors, not a failed request.
- `POST /api/v1/plugins/index/install` takes `{name, version?, source?}`.
- `GET /api/v1/plugins` reports `indexConfigured` true whenever any source exists, plus the
  list of source names, and each plugin's `provenance`.
- **Install a plugin → From the plugin catalogue**: works with no setup (official source).
  Each row shows a signer badge ("Approved by Pyro", "Signed by Acme", "Unsigned") and the
  author. A source that failed to load shows an inline warning for that source.
- **Installed plugin page and approval step**: show the same signer badge and author next
  to the capabilities, so the person approving knows who vouched for it.
- Roles are unchanged (plugin routes stay admin-only on a team server).

### The `pyro-plugins` repository

Prepared in this repo as a template folder (`deploy/plugin-registry/`), copied by the owner
into a new GitHub repo (`codeen15/pyro-plugins`, my call on the name). Creating the GitHub
repo, generating the official key and storing it as a secret are the owner's steps; the
docs give them exactly.

- Layout: `plugins/<name>/` holds a plugin's source and manifest; `AUTHORS` style metadata
  is the manifest plus an `author` field in a small `plugin.meta.yaml` (`author:
  github:alice`, `source` URL).
- **Pull-request CI**: builds and packs every changed plugin with the pinned Pyro release
  (`pyro plugin pack`, Go via `GOOS=wasip1`, JS as-is), installs each into a temporary
  `PYRO_PLUGINS_DIR` to prove it loads (and runs `pyro plugin test` when the plugin folder
  has a test spec), and checks the version was bumped if the plugin changed. No signing on
  PRs.
- **CODEOWNERS** requires a maintainer's approval to merge.
- **Release workflow on main**: builds every plugin, signs each archive with the official key
  (GitHub Actions secret + password secret), builds `index.json` with `pyro plugin index`,
  and publishes archives, `.minisig` files and the index to GitHub Pages. Only this
  workflow holds the secret key.
- Its public key and Pages URL become the built-in official source in Pyro.

## Left to the builder

- Exact minisign library choice and version (or a small in-tree verifier/signer), as long as
  it interoperates with reference `minisign`.
- The official URL/key constants are placeholders until the owner creates the repo and
  key; tests use a test key and an `httptest` index.
- Error message wording, UI layout details within DESIGN.md, and how the CLI prompts for
  the key password.
- How the plugins-repo CI pins the Pyro version. Bootstrap: until a Pyro release with
  `keygen`/`sign`/`index` exists, the template installs Pyro with `go install
  github.com/codeen15/pyro/cmd/pyro@<commit>`; after the next release, pin that tag.

## Roadmap status

Phase 18 is marked done when the code, tooling, template and docs ship, with the note that
the official catalogue goes live once the owner publishes `pyro-plugins` and fills in its URL
and key (a small follow-up commit and release). *(my call)*
