# pyro-plugins

The official [Pyro](https://github.com/codeen15/pyro) plugin catalogue. Every plugin here is
built from source by GitHub Actions, signed with the Pyro catalogue key and published to GitHub
Pages as a signed `index.json`. Pyro shows these as **Approved by Pyro**.

## Submit a plugin

1. Fork this repository.
2. Add `plugins/<name>/` (see [plugins/README.md](plugins/README.md)): your `pyro-plugin.yaml`,
   the source, and `plugin.meta.yaml` with `author: github:<your-handle>`.
3. To change an existing plugin, change its folder and bump `version` in `pyro-plugin.yaml`.
4. Check it locally (needs `pyro` on your PATH):
   `scripts/build.sh /tmp/out <name>` builds, packs, installs and (when you add a `test.args`) tests it.
5. Open a pull request. The **Check plugins** workflow builds what you changed, checks the
   version was bumped and checks `plugin.meta.yaml`.

### What reviewers look for

- **Source only.** The build is reproducible from what is in the pull request; no prebuilt `.wasm`.
- **Narrow capabilities.** `capabilities.network` lists the hosts the plugin needs, with a reason
  for each; `*:*` needs a strong one. Users see and approve these.
- **Does what it says.** The title and description match the code; no telemetry, no hidden calls.
- **A new version for every change**, and a license.
- **Ownership.** Only the author named in `plugin.meta.yaml` (or the maintainers) changes a
  plugin's folder afterwards.

A merged pull request is published automatically: the **Publish catalogue** workflow signs the
archives and deploys `index.json`. Only the current version of each plugin is listed.

## Maintainers: one-time setup

1. Create the repository `codeen15/pyro-plugins` and copy this folder's contents into it (the
   `.github/` folder included). Set `PYRO_VERSION` in both workflows to a commit or release tag of
   Pyro that has `pyro plugin pack`, `sign` and `index`, and keep their `go-version` at the Go
   minor in that version's `go.mod`.
2. Make the signing key (about 2 s and 1 GiB of RAM; pick a long password):
   ```sh
   PYRO_SIGNING_PASSWORD='<password>' pyro plugin keygen --out pyro-plugins
   ```
   Keep `pyro-plugins.key` offline as a backup. Note the public key it prints.
3. Create an environment named `plugin-signing` (Settings, Environments) and limit its
   deployment branches to `main`. Add two secrets to it (not to the repository):
   `PYRO_SIGNING_KEY` (the whole content of `pyro-plugins.key`) and `PYRO_SIGNING_PASSWORD`.
   Only the **sign** job of **Publish catalogue** uses this environment, so only runs on `main`
   can read them. The **build** job before it builds and tests the plugins with no secrets and
   hands the archives over as a workflow artifact; the sign job signs them and writes the index
   without running any plugin code.
4. Enable Pages (Settings, Pages, Source: GitHub Actions) and protect `main` (require review,
   require the **Check plugins** workflow).
5. Run **Publish catalogue** once (Actions, Run workflow). The index is then at
   `https://codeen15.github.io/pyro-plugins/index.json`.
6. In the Pyro repository, put that URL and the public key into `officialIndexURL` and
   `officialKeys` in `pkg/engine/plugin/source.go`, then cut a release (see `docs/releasing.md`).
   Until then the official source is inert.

The workflows never print the key or the password: the key is written to a temporary file
readable only by the runner user and deleted when signing ends. To rotate the key, make a new
pair, update both secrets and ship a Pyro release that lists both public keys in `officialKeys`
(space-separated) for a while.
