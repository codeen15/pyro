# Releasing

1. Make sure `main` is green in CI (it includes a release dry run).
2. Move the `CHANGELOG.md` entry from "unreleased" to the version and date; commit.
3. Tag and push (the plugin SDK too, if it changed; see below):
   ```sh
   git tag -a v0.1.0 -m "Pyro v0.1.0"
   git push origin v0.1.0
   ```
4. The **Release** workflow runs the tests, builds every archive with `make dist` and opens a
   **draft** GitHub release with them and generated notes. Tags with a suffix (`v0.2.0-rc.1`)
   become pre-releases.
5. Download one archive, check it against `SHA256SUMS`, run `pyro version`, then publish the
   draft.
6. The **Docker** workflow builds the image for amd64 and arm64, smoke-tests it
   (`scripts/docker-smoke.sh`) and pushes `ghcr.io/codeen15/pyro:<X.Y.Z>`, `:<X.Y>` and
   `:latest`. Pushes to `main` publish `:edge`; pull requests only build. The first push
   creates a private package: make it public under the package's settings on GitHub. Locally,
   `make docker-smoke` runs the same build and checks.

Locally, `make dist VERSION=v0.1.0` builds the same files into `dist/`:

| File | Contents |
|---|---|
| `pyro_<version>_<os>_<arch>.tar.gz` / `.zip` (Windows) | `pyro`, `LICENSE`, `NOTICE`, `README.md`, `THIRD_PARTY_LICENSES.txt` |
| `plugin-tcp_<version>.pyro-plugin`, `plugin-hmac_<version>.pyro-plugin`, `plugin-redis-js_<version>.pyro-plugin` | Example plugins for `pyro plugin install` (`redis-js` is a JavaScript plugin, packed without a build step) |
| `SHA256SUMS` | Checksums of everything above |

Targets: Linux, macOS and Windows on amd64 and arm64, all built with `CGO_ENABLED=0` and
`-trimpath`. `THIRD_PARTY_LICENSES.txt` is generated from the Go modules compiled in and the
npm packages bundled into the UI; the build warns about any package without a license file.

The plugin SDK (`plugins/sdk/go`) is its own Go module, released with its own tag on the same
commit:

```sh
git tag -a plugins/sdk/go/v0.1.0 -m "Pyro plugin SDK v0.1.0"
git push origin plugins/sdk/go/v0.1.0
```

`pyro plugin new` writes `require github.com/codeen15/pyro/plugins/sdk/go <version>` using
`sdkVersion` in `cmd/pyro/plugin.go`; bump it when you tag a new SDK version. Plugin authors
then fetch it with `go mod tidy` (the repository must be public for the Go module proxy).

### The official plugin catalogue

Pyro lists plugins from the official catalogue (`codeen15/pyro-plugins`, set up from
`deploy/plugin-registry/`; see `docs/plugins.md`) only when `officialIndexURL` and
`officialKeys` in `pkg/engine/plugin/source.go` are set; they ship empty. Once the repository's
**Publish catalogue** workflow has run, set `officialIndexURL` to the Pages `index.json` URL
(`https://codeen15.github.io/pyro-plugins/index.json`) and `officialKeys` to the public key
`pyro plugin keygen` printed (several keys, space-separated, while rotating), commit, and tag a
release as above. The release the official source first appears in is also the one to switch
`PYRO_VERSION` to in the repository's two workflows.
