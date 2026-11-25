# Plugin Sharing (Phase 18) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Install plugins from an official, curated, minisign-signed catalogue (plus self-hosted sources from the environment), and show who signed every catalogue entry and installed plugin.

**Architecture:** `pkg/engine/plugin` gains signing (`sign.go`), sources (`source.go`) and a multi-source catalogue (`catalog.go`) that verifies each entry's trusted comment at listing and the full archive signature at install; the `Manager` records provenance per plugin in `state.json` and guards signer changes. The CLI, REST API and UI move from one `PYRO_PLUGIN_INDEX` URL to the catalogue. A template for the `pyro-plugins` repo lives in `deploy/plugin-registry/`.

**Tech Stack:** Go (cobra, chi), `aead.dev/minisign` v0.3.0 (pure Go; deps `golang.org/x/crypto`, `x/term`), React + antd 6 + react-query, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-25-plugin-sharing-design.md`

## Global Constraints

- `pkg/engine` never imports `internal/...`. No CGO.
- Signature format: minisign, prehashed (`ED`, via `minisign.NewReader(...).SignWithComments` / `.Verify`), so reference `minisign -V` verifies Pyro's signatures and Pyro verifies `minisign -S` output.
- Trusted comment, exactly: `pyro-plugin name=<name> version=<version> author=<author>`; tokens space-separated `key=value`, values without spaces.
- Official source name: `Pyro`. Catalogue labels: `Approved by Pyro`, `Signed by <source name>`, `Unsigned`.
- `PYRO_PLUGIN_SOURCES`: entries separated by `;` or newlines, each `<name> <index-url> [<public-key>...]` separated by spaces. `PYRO_PLUGIN_OFFICIAL=off` disables the official source. `PYRO_PLUGIN_INDEX` = one keyless source named `Custom`.
- Source order (for an install with no source): official, then `PYRO_PLUGIN_SOURCES` in order, then `Custom`.
- The official source is inert (not listed, no error) while its URL or keys are empty.
- Per-source fetch timeout: 10 s; a failed source is reported per source, others still work.
- Index and archive URLs: https, plain http only on loopback (existing `secureURL`).
- A bad signature is refused, never downgraded to Unsigned.
- The displayed author comes only from the signed trusted comment.
- Every user-visible change updates `docs/guide/*.md` and the matching reference doc in the same task.
- UI: antd components, `App.useApp()` for modals, icons via `web/src/icons.tsx`, new colours need light and dark tokens.
- **Plan ruling (signer-change confirmation):** confirmation is needed when the installed plugin's provenance is *verified* and the new signer differs (e.g. Pyro → Unsigned, Pyro → Acme). Going from Unsigned/Local to a signed version needs no confirmation. Any signer change (either direction) resets approval.
- **Plan ruling (field name):** the spec's index entry `"source"` (repository URL) is named `"repository"` in JSON, because `source` is the API field naming the catalogue source.

## Review Focus

1. A malformed `PYRO_PLUGIN_SOURCES` entry (bad key, missing URL, plain http to a non-loopback host) should stop `pyro serve`/CLI with an error naming the entry, not be silently skipped. → Task 2 test `TestSourcesFromEnvErrors`.
2. One source down or hanging should not hide the others; the hung one reports an error after the timeout. → Task 3 test `TestCatalogSearchSourceDown`.
3. A signature copied from another plugin's entry, or an index whose sha256 and archive were swapped while the signature stayed, must be hidden at listing / refused at install. → Task 3 tests `TestCatalogHidesForeignSignature`, `TestCatalogDownloadRefusesSwappedArchive`.
4. Upgrading a plugin installed before Phase 18 (no provenance) to a signed catalogue version should just work (no confirmation) but require re-approval. → Task 4 test `TestInstallUnsignedToSignedNoConfirm`.
5. `pyro plugin dev` over a catalogue-installed plugin replaces it as Local without asking. → Task 6 test `TestPluginDevReplacesSignedPlugin`.

---

### Task 1: Signing primitives

**Files:**
- Create: `pkg/engine/plugin/sign.go`, `pkg/engine/plugin/sign_test.go`
- Modify: `go.mod`, `go.sum` (add `aead.dev/minisign v0.3.0`)

**Interfaces:**
- Produces:
  - `type Note struct{ Name, Version, Author string }`; `func (n Note) String() string`; `func ParseNote(s string) (Note, error)`; `func ValidAuthor(s string) bool` (non-empty, `^[A-Za-z0-9._:@/+-]+$`, ≤ 100 chars).
  - `type PublicKey struct{ ... }` with `func ParsePublicKey(text string) (PublicKey, error)` (accepts the bare base64 key or a full `.pub` file's text), `func (k PublicKey) ID() string` (16 upper-case hex digits, as minisign prints), `func (k PublicKey) String() string` (base64).
  - `func GenerateKey(password string) (pub, encryptedPriv []byte, err error)` — `.pub` and `.key` file contents compatible with minisign.
  - `func LoadPrivateKey(data []byte, password string) (minisign.PrivateKey, error)`.
  - `func SignArchive(priv minisign.PrivateKey, archive []byte, n Note) ([]byte, error)` — `.minisig` text, prehashed, untrusted comment `signature from pyro`; errors if `n` has an invalid field.
  - `func VerifyNote(keys []PublicKey, sig []byte) (Note, PublicKey, error)` — checks only the comment signature (`ed25519.Verify(key, Signature||TrustedComment, CommentSignature)`), picking the key whose ID matches the signature's key ID; parses the note.
  - `func VerifyArchive(keys []PublicKey, archive, sig []byte) (Note, PublicKey, error)` — full minisign verification (message + comment) then parses the note.
  - Sentinel `var ErrBadSignature = errors.New("signature does not verify")`; `ErrUnknownKey` for no matching key ID. Errors wrap these.

`VerifyNote` needs the raw Ed25519 key: decode the base64 key text yourself (2-byte algorithm `Ed`, 8-byte key ID little-endian, 32-byte key), as `minisign.PublicKey` hides its bytes. Parse signatures with `minisign.Signature.UnmarshalText`.

- [ ] **Step 1: Write failing tests** in `sign_test.go`:
  - `TestNoteRoundTrip`: `Note{"tcp","0.1.0","github:alice"}.String() == "pyro-plugin name=tcp version=0.1.0 author=github:alice"`; `ParseNote` of that returns the same Note; `ParseNote("pyro-plugin name=tcp")`, `ParseNote("timestamp:1 file:x")`, and a note with an extra `evil=1` token or duplicate `name=` all error.
  - `TestSignAndVerify`: `GenerateKey("pw")`, `LoadPrivateKey`, `SignArchive` over `[]byte("zip bytes")`; `VerifyArchive` returns the note and the key; `VerifyNote` returns the same note.
  - `TestVerifyRejects`: archive changed by one byte → `VerifyArchive` errors with `ErrBadSignature` but `VerifyNote` still passes (the comment is intact); trusted-comment line edited in the sig text (`author=github:alice` → `author=github:mallory`) → both error `ErrBadSignature`; a different key pair → `ErrUnknownKey`.
  - `TestSignatureIsPrehashed`: the parsed signature's `Algorithm == minisign.HashEdDSA`.
  - `TestParsePublicKey`: accepts bare base64 and a two-line `.pub` file text; rejects `"RWQ garbage"`, a key with spaces, and wrong length; `ID()` is 16 hex chars equal to the private key's ID.
  - `TestLoadPrivateKeyWrongPassword`: errors.
- [ ] **Step 2:** `go test ./pkg/engine/plugin -run 'TestNote|TestSign|TestVerify|TestParsePublicKey|TestLoadPrivate'` → FAIL (undefined).
- [ ] **Step 3:** `go get aead.dev/minisign@v0.3.0`, implement `sign.go` per Interfaces.
- [ ] **Step 4:** same command → PASS; `go vet ./pkg/engine/plugin` clean; `CGO_ENABLED=0 go build ./...` succeeds.
- [ ] **Step 5: Commit** `git add go.mod go.sum pkg/engine/plugin/sign*.go && git commit -m "Plugins: minisign signing and verification for archives"`

### Task 2: Sources from the environment

**Files:**
- Create: `pkg/engine/plugin/source.go`, `pkg/engine/plugin/source_test.go`

**Interfaces:**
- Consumes: `PublicKey`, `ParsePublicKey` (Task 1).
- Produces:
  - `type Source struct{ Name, IndexURL string; Keys []PublicKey }`; `func (s Source) Keyed() bool`.
  - `const OfficialName = "Pyro"`, `const CustomName = "Custom"`.
  - Package vars `officialIndexURL = ""` and `officialKeys = ""` (space-separated key texts; settable with `-ldflags -X`), and `func Official() (Source, bool)` — false while either is empty. A comment states they're filled in once `codeen15/pyro-plugins` exists.
  - `func ParseSources(spec string) ([]Source, error)`.
  - `func SourcesFromEnv(getenv func(string) string) ([]Source, error)` — official (unless `PYRO_PLUGIN_OFFICIAL` is `off`, `false` or `0`), then `PYRO_PLUGIN_SOURCES`, then `PYRO_PLUGIN_INDEX` as `Custom`.
  - `func (s Source) Signer() string` — `"Pyro"` for the official source, else `s.Name`; `""` when not keyed.

- [ ] **Step 1: Failing tests:**
  - `TestParseSources`: `"Acme https://a.example/index.json KEY1"` (KEY1 = a real generated key) → one keyed source; `"Acme https://a/i.json K1 K2;Beta https://b/i.json"` and the same with a newline separator → two sources, second keyless; blank entries and surrounding whitespace ignored.
  - `TestSourcesFromEnvErrors` (Review Focus 1): each of `"Acme"` (no URL), `"Acme ftp://x/i.json"`, `"Acme http://plugins.acme.com/i.json"` (non-loopback http), `"Acme https://a/i.json notakey"`, and two sources both named `Acme` returns an error containing `Acme`; `"Local http://127.0.0.1:9/i.json"` is accepted; a source named `Pyro` in `PYRO_PLUGIN_SOURCES` errors (reserved).
  - `TestSourcesFromEnvOrder`: with official vars set via an `export_test.go` helper `SetOfficial(url, keys string) (restore func())`, `PYRO_PLUGIN_SOURCES="Acme https://a/i.json"`, `PYRO_PLUGIN_INDEX=https://c/i.json` → names `[Pyro Acme Custom]`; with `PYRO_PLUGIN_OFFICIAL=off` → `[Acme Custom]`; with official vars empty → official absent and no error.
- [ ] **Step 2:** `go test ./pkg/engine/plugin -run 'TestParseSources|TestSourcesFromEnv'` → FAIL.
- [ ] **Step 3:** implement `source.go`; reuse `secureURL`.
- [ ] **Step 4:** same command → PASS.
- [ ] **Step 5: Commit** `git commit -m "Plugins: catalogue sources from PYRO_PLUGIN_SOURCES and the built-in official source"`

### Task 3: Multi-source catalogue with signature checks

**Files:**
- Create: `pkg/engine/plugin/catalog.go`, `pkg/engine/plugin/catalog_test.go`
- Modify: `pkg/engine/plugin/index.go` (entry fields)

**Interfaces:**
- Consumes: Tasks 1–2.
- Produces:
  - `IndexEntry` gains `Author string \`json:"author,omitempty"\``, `Repository string \`json:"repository,omitempty"\``, `Signature string \`json:"signature,omitempty"\`` (full `.minisig` text).
  - `type Provenance struct{ Source string \`json:"source,omitempty"\`; Signer string \`json:"signer,omitempty"\`; Author string \`json:"author,omitempty"\`; KeyID string \`json:"keyId,omitempty"\`; Verified bool \`json:"verified"\` }` (lives here; Task 4 stores it).
  - `type Listing struct{ IndexEntry; Source string \`json:"source"\`; Signer string \`json:"signer,omitempty"\`; Verified bool \`json:"verified"\`; Author string \`json:"author,omitempty"\` }` (outer `Author` is the signed one).
  - `type SourceError struct{ Source string \`json:"source"\`; Error string \`json:"error"\` }`.
  - `type Catalog struct{ Sources []Source; Timeout time.Duration }` (zero Timeout = 10 s).
  - `func (c Catalog) Search(ctx context.Context, q string) ([]Listing, []SourceError)` — sources fetched concurrently; results in source order, then by name; one row per (source, name), newest version.
  - `func (c Catalog) Find(ctx context.Context, name, version, source string) (Listing, error)` — `source == ""` → first source in order that has it; unknown source → error listing the configured names; not found → `ErrNotFound`-wrapping error.
  - `func (c Catalog) Download(ctx context.Context, l Listing) ([]byte, Provenance, *Note, error)` — sha256 check (existing `Index.Download`), then for keyed sources `VerifyArchive` and note name/version/author equal to the listing; returns the expected Note (nil for keyless) for the manager's manifest check.
  - `func (c Catalog) Identify(ctx context.Context, archive []byte) (Provenance, []SourceError, error)` — matches sha256 against keyed sources' (listing-checked) entries; on a match, `VerifyArchive` must pass or it returns an error; no match → zero Provenance (unsigned) with the per-source errors of unreachable sources.

Listing check for keyed sources: an entry is kept only if `Signature` is non-empty, `VerifyNote` passes against the source's keys, and the note's `Name`/`Version` equal the entry's and `Author` equals the entry's (when the entry's is non-empty). Kept entries get `Verified: true`, `Signer: source.Signer()`, `Author: note.Author`. Keyless sources keep every entry with `Verified: false`, no signer, `Author` empty.

- [ ] **Step 1: Failing tests** (use `httptest` servers on loopback serving an index and archives built in-test with a generated key; a helper `signedIndex(t, key, entries...)`):
  - `TestCatalogSearchLabels`: official (via `SetOfficial` to the test server) + keyed `Acme` + keyless `Custom` → three rows for `tcp`, signers `Pyro`, `Acme`, `""`, verified `true,true,false`, author `github:alice` only on signed rows.
  - `TestCatalogHidesForeignSignature` (Review Focus 3): an entry `hmac` carrying `tcp`'s signature, an entry with no signature, and one signed by another key are absent from a keyed source's results.
  - `TestCatalogSearchSourceDown` (Review Focus 2): one source returns 500, another hangs (handler blocks until the test ends), `Timeout: 200ms`; `Search` returns the healthy source's rows and two `SourceError`s naming those sources, in well under 1 s.
  - `TestCatalogFindOrder`: same name in `Pyro` and `Acme` → `Find(ctx,"tcp","","")` picks `Pyro`; `source:"Acme"` picks Acme; `source:"Nope"` errors mentioning `Pyro, Acme`.
  - `TestCatalogDownloadRefusesSwappedArchive` (Review Focus 3): index sha256 updated to a different archive's while the signature is the original's → `Download` errors wrapping `ErrBadSignature`.
  - `TestCatalogIdentify`: a signed archive's bytes → Provenance `{Source:"Acme", Signer:"Acme", Author:"github:alice", Verified:true, KeyID:<id>}`; unknown bytes → zero Provenance, nil error; an archive whose sha256 matches an entry whose signature was made over other bytes → error.
- [ ] **Step 2:** `go test ./pkg/engine/plugin -run TestCatalog` → FAIL.
- [ ] **Step 3:** implement `catalog.go` and the `IndexEntry` fields.
- [ ] **Step 4:** `go test ./pkg/engine/plugin -run 'TestCatalog|TestIndex'` → PASS (existing index tests still pass).
- [ ] **Step 5: Commit** `git commit -m "Plugins: catalogue across sources, verifying signatures at listing and install"`

### Task 4: Provenance and signer-change guard in the Manager

**Files:**
- Modify: `pkg/engine/plugin/manager.go`, `pkg/engine/plugin/state.go`
- Test: `pkg/engine/plugin/provenance_test.go`

**Interfaces:**
- Consumes: `Provenance`, `Note` (Tasks 1, 3).
- Produces:
  - `type InstallOptions struct{ Approve bool; Provenance Provenance; Expect *Note; Replace bool }`.
  - `func (m *Manager) InstallArchiveWith(archive []byte, o InstallOptions) (Info, error)`, `func (m *Manager) InstallDirWith(src string, o InstallOptions) (Info, error)`. Existing `InstallArchive(b, approve)` / `InstallDir(src, approve)` stay as wrappers with `Provenance{}` and `Replace: false`.
  - `type SignerChangedError struct{ Name, From, To string }` (`From`/`To` are display labels: `Approved by Pyro`, `Signed by Acme`, `Unsigned`); `func SignerLabel(p Provenance) string` returns those labels (`Local` is shown as `Unsigned`).
  - `pluginState` gains `Provenance *Provenance \`json:"provenance,omitempty"\``; `Info` gains `Provenance Provenance \`json:"provenance"\``.

Rules in `install`/`replace` (under `m.mu`): if `Expect != nil`, the manifest's name and version must equal it, else error `archive is <name> <version>, but its signature is for <name> <version>`. Let `old` be the stored provenance (nil = unsigned). If `old.Verified && old.Signer != new.Signer && !Replace` → return `*SignerChangedError` and change nothing. If the signer differs (any direction, nil counts as `""`), clear `Approved` before applying `Approve`. Store the new provenance.

- [ ] **Step 1: Failing tests** (install the `plugins/examples/redis-js` folder or a packed archive of it; reuse existing helpers in the package's tests):
  - `TestInstallRecordsProvenance`: `InstallArchiveWith(..., Provenance{Source:"Acme",Signer:"Acme",Author:"github:alice",Verified:true})` → `Info.Provenance` equal; reopening the Manager (`Open(dir)`) still reports it.
  - `TestInstallSignerChangeNeedsReplace`: installed as Acme-verified; installing the same archive with `Provenance{}` → `errors.As(err, *SignerChangedError)` with `From:"Signed by Acme", To:"Unsigned"`, plugin unchanged; with `Replace:true` → succeeds, `Approved == false`, provenance cleared.
  - `TestInstallSameSignerKeepsApproval`: Acme install, `Approve`, reinstall same Acme provenance → still approved.
  - `TestInstallUnsignedToSignedNoConfirm` (Review Focus 4): unsigned install, approved; install with Pyro-verified provenance and `Replace:false` → succeeds, `Approved == false`.
  - `TestInstallExpectMismatch`: `Expect: &Note{Name:"redis-js", Version:"9.9.9"}` → error mentioning both versions, nothing installed.
- [ ] **Step 2:** `go test ./pkg/engine/plugin -run 'TestInstall'` → FAIL.
- [ ] **Step 3:** implement.
- [ ] **Step 4:** `go test ./pkg/engine/plugin` → PASS (whole package, not only the new tests).
- [ ] **Step 5: Commit** `git commit -m "Plugins: record who signed each install; changing signer needs confirmation and re-approval"`

### Task 5: CLI tooling: keygen, sign, index

**Files:**
- Create: `cmd/pyro/pluginsign.go`, `cmd/pyro/pluginsign_test.go`
- Modify: `cmd/pyro/plugin.go` (register commands), `docs/guide/cli.md`, `docs/plugins.md` (index format and "Running your own catalogue")

**Interfaces:**
- Consumes: `GenerateKey`, `LoadPrivateKey`, `SignArchive`, `VerifyNote`, `IndexEntry`, `Note`, `ValidAuthor`.
- Produces commands:
  - `pyro plugin keygen [--out <base>]` (default `pyro-signing`) → `<base>.key` (encrypted) and `<base>.pub`; refuses to overwrite existing files; prints the public key and the `PYRO_PLUGIN_SOURCES` line to use. Password from `PYRO_SIGNING_PASSWORD`, else a no-echo prompt asked twice (`golang.org/x/term`); empty password refused.
  - `pyro plugin sign <archive> --key <file> --author <id>` → `<archive>.minisig`; name/version from the archive's manifest (reuse the archive reader: add an unexported `readArchiveManifest([]byte) (*plugin.Manifest, error)` in `pkg/engine/plugin` exported as `plugin.ArchiveManifest`).
  - `pyro plugin index <dir> [--base-url <url>] [--out <file>]` (default `<dir>/index.json`) → every `*.pyro-plugin` with a sibling `.minisig` (archives without one are included unsigned with a warning on stderr); title/description/kinds from manifests, author from the signature's note, `repository` from the manifest's `homepage`; `url` is the file name, or `<base-url>/<file>` when given; entries sorted by name then version; output byte-identical across runs.

- [ ] **Step 1: Failing tests** (run commands in-process with `cmd.SetArgs`, `t.Setenv("PYRO_SIGNING_PASSWORD","pw")`, an archive packed from `plugins/examples/redis-js` with the existing `pack` code):
  - `TestKeygenSignIndex`: keygen into a temp dir; sign with `--author github:alice`; index; parse index.json → one entry `redis-js` with `author:"github:alice"`, non-empty `signature`, correct sha256; `plugin.VerifyNote` with the generated pub key passes; running `index` twice gives identical bytes.
  - `TestKeygenRefusesOverwrite`; `TestSignRejectsBadAuthor` (`--author "alice smith"` errors).
- [ ] **Step 2:** `go test ./cmd/pyro -run 'TestKeygen|TestSign'` → FAIL.
- [ ] **Step 3:** implement; document the three commands in `docs/guide/cli.md` and the index format (new fields), signing and running your own catalogue in `docs/plugins.md`.
- [ ] **Step 4:** same command → PASS. Manual interop check if `minisign` is installed: `minisign -Vm <archive> -p <base>.pub` prints `Signature and comment signature verified`; otherwise note it skipped in the report.
- [ ] **Step 5: Commit** `git commit -m "CLI: pyro plugin keygen, sign and index for running a signed catalogue"`

### Task 6: CLI install, search and list use the catalogue

**Files:**
- Modify: `cmd/pyro/plugin.go`, `cmd/pyro/plugindev.go`, `cmd/pyro/plugintest.go`, `docs/guide/cli.md`
- Test: `cmd/pyro/plugincatalog_test.go`

**Interfaces:**
- Consumes: `SourcesFromEnv`, `Catalog`, `InstallOptions`, `SignerChangedError`, `SignerLabel`, `VerifyArchive`, `Identify`.
- Produces: `func catalog(indexFlag string) (plugin.Catalog, error)` — sources from env; a non-empty `--index` replaces them with one keyless `Custom` source.

Behaviour:
- `search [query] [--index]`: columns name, version, signer label, source, title; per-source errors to stderr as `warning: <source>: <error>`; no sources → error `no plugin catalogue configured: set PYRO_PLUGIN_SOURCES (or PYRO_PLUGIN_INDEX)`.
- `install <name[@version]> [--source <name>] [--force]`: `Find` → `Download` → `InstallArchiveWith{Provenance, Expect, Replace: force}`. Keyless source prints `warning: <name> from <source> is unsigned`.
- `install <archive> [--sig <file>] [--force]`: signature from `--sig`, else `<archive>.minisig` if present; verified against all keyed sources' keys with `VerifyArchive` (refuse on failure, naming the file); provenance from the matching source. With no signature file, `Identify` against the catalogue; unreachable sources become warnings.
- `install <dir>`: Local (zero provenance), `Replace: force`.
- `*SignerChangedError` without `--force` → error `<name> is installed <From>; this one is <To>. Pass --force to replace it`.
- Printed after install: `Signed by: <label> (author <author>)` or `Signed by: Unsigned`.
- `list`: new signer column (`SignerLabel`).
- `plugin dev` and `plugin test` installs use `Replace: true` (Local).

- [ ] **Step 1: Failing tests** (httptest catalogue on loopback built with Task 5's commands or package helpers; `PYRO_PLUGIN_SOURCES` via `t.Setenv`; `PYRO_PLUGINS_DIR` temp):
  - `TestCLISearchShowsSigner`: output contains `redis-js`, `Signed by Acme`, `Acme`.
  - `TestCLIInstallFromCatalogue`: `install redis-js --yes` → `pyro plugin list` row contains `Signed by Acme`.
  - `TestCLIInstallArchiveWithBadSig`: `--sig` from a different archive → error mentioning the sig file; nothing installed.
  - `TestCLIInstallArchiveAdjacentSig`: archive with `.minisig` beside it → installed as `Signed by Acme` with `PYRO_PLUGIN_SOURCES` set.
  - `TestCLISignerChangeNeedsForce`: install from catalogue, then `install <dir>` → error containing `--force`; with `--force` → succeeds.
  - `TestPluginDevReplacesSignedPlugin` (Review Focus 5): catalogue install, then `plugin dev <dir> --once` → succeeds, list shows `Unsigned`.
- [ ] **Step 2:** `go test ./cmd/pyro -run 'TestCLI|TestPluginDevReplaces'` → FAIL.
- [ ] **Step 3:** implement; update `docs/guide/cli.md` (flags, env vars, signer column).
- [ ] **Step 4:** `go test ./cmd/pyro` → PASS.
- [ ] **Step 5: Commit** `git commit -m "CLI: install and search across signed catalogue sources"`

### Task 7: REST API and server wiring

**Files:**
- Modify: `internal/server/server.go` (Config), `internal/server/plugins.go`, `cmd/pyro/main.go`, `cmd/pyro/team.go`, `docs/api.md`
- Test: `internal/server/plugins_catalog_test.go`

**Interfaces:**
- Consumes: Tasks 2–4.
- Produces:
  - `server.Config.PluginSources []plugin.Source` replaces `PluginIndex`. `main.go`/`team.go` call `plugin.SourcesFromEnv(os.Getenv)` at startup and fail with its error.
  - `GET /api/v1/plugins` → adds `"sources": ["Pyro", …]`; `indexConfigured` = `len(sources) > 0`.
  - `GET /api/v1/plugins/index?q=` → `{"entries": Listing[], "errors": SourceError[]}` (200 even if some sources failed; 404 with the old message only when no sources are configured).
  - `POST /api/v1/plugins/index/install` body `{name, version?, source?, replace?}`.
  - `POST /api/v1/plugins?replace=1` (archive upload) → `Identify` then `InstallArchiveWith`; response is the `Info` plus `"unchecked": ["<source>", …]` when sources were unreachable.
  - Signer change without replace → **409** `{"error": "<name> is installed Approved by Pyro; this one is Unsigned", "code": "signer_changed", "from": "...", "to": "..."}` (add a small `writeErrorBody(w, status, map[string]any)` if needed). Bad signature → 422.
  - Roles unchanged (`TestEveryRouteHasARole` still passes).

- [ ] **Step 1: Failing tests** (httptest catalogue, a `Server` built like existing plugin route tests):
  - `TestAPISearchCatalogue`: entries carry `source`, `signer`, `verified`, `author`; a down source appears in `errors` with 200.
  - `TestAPIInstallFromSourceAndConflict`: install `{name:"redis-js", source:"Acme"}` → 201, `provenance.signer == "Acme"`; then upload the unsigned archive without `replace` → 409 with `code:"signer_changed"`, `from:"Signed by Acme"`, `to:"Unsigned"`; with `?replace=1` → 201.
  - `TestAPIUploadIdentifiesSignedArchive`: uploading the signed archive's bytes → `provenance.verified == true`.
  - `TestAPIListReportsSources`: `sources == ["Acme"]`, `indexConfigured == true`; with none → `false`.
- [ ] **Step 2:** `go test ./internal/server -run TestAPI` → FAIL.
- [ ] **Step 3:** implement; update `docs/api.md` plugin endpoints.
- [ ] **Step 4:** `go test ./internal/... ./cmd/...` → PASS.
- [ ] **Step 5: Commit** `git commit -m "API: plugin catalogue across sources, provenance and signer-change conflicts"`

### Task 8: UI: catalogue with signer badges, provenance, confirmation; e2e

**Files:**
- Modify: `web/src/api.ts`, `web/src/components/Plugins.tsx`, `web/src/styles.css` (only if a token is needed), `web/e2e/server.mjs`, `docs/guide/plugins.md` (or the guide page that covers installing plugins; find it with `grep -l "Install a plugin" docs/guide`)
- Create: `web/src/components/SignerBadge.tsx`, `web/e2e/plugins-catalog.spec.ts`

**Interfaces:**
- Consumes: Task 7 API.
- Produces:
  - `api.ts`: `Provenance`, `Listing`, `SourceError` types; `PluginInfo.provenance`; `PluginList.sources: string[]`; `searchPlugins(q) → {entries: Listing[]; errors: SourceError[]}`; `installFromIndex(name, version?, source?, replace?)`; `installPlugin(archive, replace?)`.
  - `SignerBadge({ provenance }: { provenance?: Provenance })` → antd `Tag`: `Approved by Pyro` (shield icon, primary), `Signed by <signer>` (shield icon, default), `Unsigned` (warning colour); optional `by <author>` text beside it in muted style.

UI behaviour:
- **Install a plugin**: section heading becomes **From the plugin catalogue**; shown when `sources.length > 0`, else the old hint rewritten to mention `PYRO_PLUGIN_SOURCES`. Rows keyed by `source + name`, each with `SignerBadge`, author, version, source name when more than one source. Each `errors` item renders an inline `Alert type="warning"`: `<source> couldn't be loaded: <error>`.
- Install/upload hitting 409 `signer_changed` → `modal.confirm` titled `Replace <name>?` with body `It's installed <from>. This version is <to>. You'll need to approve it again.` and OK `Replace`; OK retries with `replace=true`.
- Plugin page: `SignerBadge` + author in the header; the approval alert adds `Signed: <label>` so the approver sees who vouched.

e2e setup in `server.mjs`, before spawning the servers: make `join(root, "catalog")`, run `bin/pyro plugin keygen --out <catalog>/acme` (env `PYRO_SIGNING_PASSWORD=e2e`), `pack plugins/examples/redis-js` into it, `sign --author github:e2e`, `index`; serve the folder from a node `http` static server on a free loopback port; pass `PYRO_PLUGIN_SOURCES="Acme http://127.0.0.1:<port>/index.json <pub>"` to the local `pyro serve` (not the team server).

- [ ] **Step 1: Failing e2e** `plugins-catalog.spec.ts`, test `"installs a plugin from the catalogue and shows who signed it"`: open Install a plugin; the `redis-js` row shows `Signed by Acme` and `github:e2e`; click Install; the plugin page shows `Signed by Acme`; approve. Then upload the unsigned archive (`pack` output of the same example written to a temp file without a sig, via the file input) → the `Replace redis-js?` dialog appears; Cancel leaves `Signed by Acme`. `finally`: remove `redis-js` via the CLI (as in `plugins-dev.spec.ts`).
- [ ] **Step 2:** `make build && cd web && npx playwright test plugins-catalog` → FAIL.
- [ ] **Step 3:** implement api.ts, SignerBadge, Plugins.tsx, server.mjs; update the guide page (catalogue, labels, what Unsigned means, the replace dialog, adding a source with `PYRO_PLUGIN_SOURCES`).
- [ ] **Step 4:** `cd web && npm run typecheck && npx playwright test` → all pass (whole suite; `plugins-dev.spec.ts` shares the folder).
- [ ] **Step 5: Commit** `git commit -m "UI: plugin catalogue with signer badges, provenance and replace confirmation"`

### Task 9: `pyro-plugins` repository template

**Files:**
- Create: `deploy/plugin-registry/README.md`, `deploy/plugin-registry/CODEOWNERS`, `deploy/plugin-registry/plugins/README.md`, `deploy/plugin-registry/scripts/build.sh`, `deploy/plugin-registry/.github/workflows/check.yml`, `deploy/plugin-registry/.github/workflows/publish.yml`, `deploy/plugin-registry/.github/pull_request_template.md`
- Modify: `docs/plugins.md` ("Publishing to the official catalogue" and "Setting up the catalogue (maintainers)"), `docs/guide/` plugin page (one paragraph: how to submit), `docs/releasing.md` (filling in the official URL/key)

**Interfaces:**
- Consumes: `pyro plugin pack/install/test/sign/index` (Tasks 5–6).
- Produces: `scripts/build.sh <out-dir> [plugin...]` — for each `plugins/<name>/` (or the named ones): if it has `go.mod`, `GOOS=wasip1 GOARCH=wasm go build -o <module from manifest>`; `pyro plugin pack` into `<out-dir>`; install into a temp `PYRO_PLUGINS_DIR` with `--yes` to prove it loads; run `pyro plugin test` when `plugins/<name>/test.args` exists (one line of arguments). Exits non-zero on the first failure, naming the plugin. Each plugin folder also holds `plugin.meta.yaml` with `author: github:<handle>` (validated with the same rule as `ValidAuthor`, via `grep -E`).

Workflows (pin Pyro with `go install github.com/codeen15/pyro/cmd/pyro@<sha>` and a `PYRO_VERSION` env at the top with a comment to switch to the next release tag):
- `check.yml` (pull_request): build changed plugins with `build.sh`; fail if a changed plugin's manifest version equals the version on `main`; fail if `plugin.meta.yaml` is missing or invalid.
- `publish.yml` (push to main, `workflow_dispatch`): build all; `pyro plugin sign` each archive with `--key` from secret `PYRO_SIGNING_KEY` (written to a temp file) and `PYRO_SIGNING_PASSWORD`, `--author` from `plugin.meta.yaml`; `pyro plugin index dist`; deploy `dist/` to GitHub Pages (`actions/upload-pages-artifact`, `actions/deploy-pages`), permissions `pages: write`, `id-token: write`, concurrency group `pages`.
- `README.md`: how to submit (fork, add `plugins/<name>/`, bump version), review expectations, and the owner's one-time setup: create `codeen15/pyro-plugins`, copy this folder's contents, `pyro plugin keygen`, add secrets, enable Pages, then put the Pages `index.json` URL and public key into `officialIndexURL`/`officialKeys` in `pkg/engine/plugin/source.go`.

- [ ] **Step 1:** write `build.sh`; verify locally: copy `plugins/examples/redis-js` and `plugins/examples/tcp` into a scratch `plugins/` with `plugin.meta.yaml`, run `PATH=$PWD/bin:$PATH deploy/plugin-registry/scripts/build.sh <scratch>/dist` from a scratch copy of the template → two archives, exit 0; break the tcp manifest version format → non-zero exit naming `tcp`.
- [ ] **Step 2:** sign and index the scratch `dist` with a throwaway key using the same commands as `publish.yml`; `VerifyNote` via `pyro plugin search --index` is not enough (keyless) — instead run `PYRO_PLUGIN_SOURCES="T http://127.0.0.1:<port>/index.json <pub>" bin/pyro plugin search` against a local `python3 -m http.server` → both rows `Signed by T`.
- [ ] **Step 3:** write the workflows, CODEOWNERS (`* @codeen15`), PR template, READMEs; `actionlint` if available, otherwise check YAML parses (`python3 -c 'import yaml,sys;[yaml.safe_load(open(f)) for f in sys.argv[1:]]' ...`).
- [ ] **Step 4:** update docs per Files.
- [ ] **Step 5: Commit** `git commit -m "deploy: pyro-plugins repository template (build, check, sign and publish)"`

### Task 10: Security, roadmap and release notes

**Files:**
- Modify: `SECURITY.md` (Plugins: signatures, sources, what Unsigned means, signer-change re-approval, rollback not prevented), `docs/roadmap.md` (Phase 18 ✅ Done with the note from the spec's Roadmap status), `CHANGELOG.md` (Unreleased entry), `CLAUDE.md` (Current phase line; `plugin/` layout mentions `sign.go`, `source.go`, `catalog.go`; `deploy/plugin-registry`), `docs/architecture.md` if it describes plugin installation.

- [ ] **Step 1:** write the doc changes.
- [ ] **Step 2:** `make test` → PASS; `go test -race ./pkg/engine/plugin/ -run 'TestCatalog|TestInstall|TestSign'` → PASS; `cd web && npx playwright test` → all pass; `make docker-smoke` → all ok lines.
- [ ] **Step 3: Commit** `git commit -m "Docs: plugin sharing in SECURITY, roadmap and changelog"`
