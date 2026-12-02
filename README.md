<div align="center">

<img src="web/src/assets/pyro-logo.png" alt="Pyro logo" width="96" height="96">

# Pyro

**An API client and load-testing tool in one self-contained binary.**

Design a request once, then send it by hand, run it as a test suite in CI, or put thousands of
virtual users behind it. HTTP, WebSocket and Socket.IO, with WebAssembly plugins for the rest.

[![CI](https://github.com/codeen15/pyro/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/codeen15/pyro/actions/workflows/ci.yml)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
[![Go version](https://img.shields.io/github/go-mod/go-version/codeen15/pyro)](go.mod)
[![Docker image](https://img.shields.io/badge/docker-ghcr.io%2Fcodeen15%2Fpyro-2496ED?logo=docker&logoColor=white)](https://github.com/codeen15/pyro/pkgs/container/pyro)
[![Platforms](https://img.shields.io/badge/platforms-linux%20%7C%20macOS%20%7C%20windows-lightgrey)](#install)

[![Download](https://img.shields.io/badge/Download-releases-cf1920?style=for-the-badge&logo=github&logoColor=white)](https://github.com/codeen15/pyro/releases)
[![User guide](https://img.shields.io/badge/Read-the%20user%20guide-24292f?style=for-the-badge&logo=readthedocs&logoColor=white)](docs/guide/README.md)
[![Deploy a team server](https://img.shields.io/badge/Deploy-a%20team%20server-2496ED?style=for-the-badge&logo=docker&logoColor=white)](docs/guide/team-server.md#deploying-the-team-server)

</div>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/request-dark.png">
  <img alt="The Pyro request editor: a GET request with its parameters, and the response with passed tests" src="docs/images/request-light.png">
</picture>

## Contents

- [Features](#features)
- [Install](#install)
- [Quick start](#quick-start)
- [Team server](#team-server)
- [Documentation](#documentation)
- [Develop](#develop)
- [License](#license)

## Features

| | |
|---|---|
| **API client** | REST, WebSocket and Socket.IO consoles. Environments and globals, OAuth 2.0 (client credentials, password, authorization code with PKCE), digest auth, a cookie manager and saved response examples. |
| **Scripts and checks** | Postman-compatible `pm.*` scripts, declarative assertions and extractors (JSONPath, XPath, boundaries), and ordered pre- and post-processors. |
| **Import and export** | Postman, OpenAPI and Swagger, HAR, cURL and JMeter test plans in; Postman collections out. |
| **Collection runner** | `pyro run` in CI, with JUnit, JSON, HTML, Excel and CSV reports, saved and compared run over run. |
| **Load testing** | Constant and ramping VUs, constant and ramping arrival rates, per-VU iterations, think time, thresholds, a live dashboard, and percentiles from HDR histograms. |
| **Distributed load** | Agents that the controller dials or that connect in through a firewall, with exactly merged metrics. Streams to Prometheus, InfluxDB, NDJSON or CSV. |
| **Team server** | Accounts, LDAP and Active Directory, OpenID Connect, workspaces, roles, invites, an activity log and shared reports, on SQLite or PostgreSQL. |
| **Plugins** | WebAssembly plugins in Go or JavaScript for new protocols, auth methods and processors. Install them from signed catalogues and update them from the app. |
| **Docs and mocks** | Generated API reference pages and a mock server built from saved examples. |
| **Shareable links** | Every page has its own address: send a colleague straight to a request, report or load test. |

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/load-test-dark.png">
  <img alt="A finished load test in Pyro: 10 virtual users, 236 requests per second, p95 of 3.1 ms, 4,720 requests with none failed, and charts over 20 seconds" src="docs/images/load-test-light.png">
</picture>

## Install

### Binary

Download the archive for your system from [Releases](https://github.com/codeen15/pyro/releases)
(Linux, macOS and Windows; amd64 and arm64), check it against `SHA256SUMS`, unpack it and put
`pyro` on your `PATH`:

```sh
tar xzf pyro_<version>_linux_amd64.tar.gz
sudo mv pyro_<version>_linux_amd64/pyro /usr/local/bin/
pyro serve --open
```

Pyro is a single binary with no runtime and no CGO. Each release also carries the example
plugins (`plugin-tcp_*`, `plugin-hmac_*` and `plugin-redis-js_*.pyro-plugin`).

### Docker (team server)

```sh
docker run -d --name pyro --restart unless-stopped \
  -v pyro-data:/data -p 127.0.0.1:7878:7878 \
  -e PYRO_PUBLIC_URL=https://pyro.example.com \
  ghcr.io/codeen15/pyro:latest
```

The image is built for amd64 and arm64. See [Deploying the team server](docs/guide/team-server.md#deploying-the-team-server)
for Compose, Dokploy, systemd and HTTPS.

### From source

Requires Go (the version in [`go.mod`](go.mod)) and Node 20 or later.

```sh
make build            # builds the UI, embeds it, writes bin/pyro
./bin/pyro serve --open
```

## Quick start

On first run with no workspace, Pyro creates `~/.pyro/workspace` with an example collection.
To keep a workspace in your project instead:

```sh
pyro init my-api --sample
pyro import -w my-api ~/Downloads/my-collection.postman_collection.json   # or openapi.yaml, a .har, cURL
pyro serve -w my-api                                                       # the app, on 127.0.0.1
```

Run the same requests from a terminal or CI:

```sh
pyro run my-collection -w my-api -e staging --junit results.xml           # functional tests
pyro load checkout-stress -w my-api -e staging --html report.html          # load test
pyro load checkout-stress -w my-api --agent 10.0.0.5:7979 --agent 10.0.0.6:7979 --agent-token s3cret  # distributed
pyro load checkout-stress -w my-api -o prometheus=http://localhost:9090/api/v1/write                  # stream metrics
pyro export my-collection -w my-api -o my-collection.postman_collection.json
```

`pyro serve` binds to 127.0.0.1 and prints a one-time link carrying a session token; API calls
without it are refused.

A workspace is plain, git-friendly YAML:

```
pyro.yaml
collections/<collection>/collection.yaml
collections/<collection>/<folder>/<request>.req.yaml
environments/<name>.env.yaml
loadtests/<name>.load.yaml
```

## Team server

`pyro serve --team` turns the same binary into a shared server: people sign in, work in shared
projects, see each other's changes live, and run load tests on agents managed from the app.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/team-sign-in-dark.png">
  <img alt="The Pyro team server's sign-in page" src="docs/images/team-sign-in-light.png" width="720">
</picture>

Read [Team server](docs/guide/team-server.md) to set one up.

## Documentation

| | |
|---|---|
| [User guide](docs/guide/README.md) | How to use Pyro, from your first request to distributed load tests. Also inside the app under **Docs**. |
| [CLI reference](docs/guide/cli.md) | Every command and flag. |
| [REST API](docs/api.md) | The `/api/v1` endpoints, the event WebSocket and the team server API. |
| [Plugins](docs/plugins.md) | Plugin kinds, the ABI, the manifest, signing and catalogues. |
| [Load engine](docs/load-engine.md) | Executors, the flow format, metrics and thresholds. |
| [Architecture](docs/architecture.md) | Components, the send pipeline and technology choices. |
| [Roadmap](docs/roadmap.md) | What each phase delivered and what comes next. |
| [Security](SECURITY.md) | The threat model and how to report a vulnerability. |

## Develop

```sh
make dev-api      # terminal 1: the engine on :7878, without a token
make dev-ui       # terminal 2: Vite on :5173 with hot reload, proxying /api
make test         # go vet, go test, the UI typecheck
make build && (cd web && npx playwright install chromium && npm run e2e)   # browser tests
make dist         # release archives in dist/
```

| Path | What |
|---|---|
| `cmd/pyro` | The CLI: `serve`, `init`, `import`, `export`, `run`, `load`, `agent`, `mock`, `docs`, `plugin`, `admin`, `version` |
| `pkg/engine` | The engine, a library: send pipeline, scripts, assertions, runner, load engine, agents, metrics, reports, protocol drivers, importers and exporters, plugins |
| `internal/server` | The REST API under `/api/v1` and the embedded web app |
| `internal/team` | The team server: accounts, sign-in, workspaces, projects and agents |
| `internal/store`, `internal/history`, `internal/db` | Workspace files, history and reports, and the SQLite or PostgreSQL database |
| `web` | The React and TypeScript UI (Vite, Ant Design), embedded by `web/embed.go` |
| `plugins` | The Go plugin SDK, the JavaScript plugin runtime and example plugins |
| `deploy` | Docker Compose, systemd units and the signed plugin catalogue template |

Read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.

## License

Pyro is licensed under the [Apache License, Version 2.0](LICENSE). See [NOTICE](NOTICE) for
attribution.

It is built on open-source software, each part under its own license:

| Component | License |
|---|---|
| [wazero](https://github.com/tetratelabs/wazero), [cobra](https://github.com/spf13/cobra), [go-oidc](https://github.com/coreos/go-oidc), [go-jose](https://github.com/go-jose/go-jose) | Apache-2.0 |
| [goja](https://github.com/dop251/goja), [chi](https://github.com/go-chi/chi), [pgx](https://github.com/jackc/pgx), [go-ldap](https://github.com/go-ldap/ldap), [golang-jwt](https://github.com/golang-jwt/jwt), [minisign](https://github.com/aead/minisign), [expr](https://github.com/expr-lang/expr), [goldmark](https://github.com/yuin/goldmark), [ojg](https://github.com/ohler55/ojg), [hdrhistogram-go](https://github.com/HdrHistogram/hdrhistogram-go), [xpath and xmlquery](https://github.com/antchfx), [yaml.v3](https://github.com/go-yaml/yaml), [godotenv](https://github.com/joho/godotenv) | MIT |
| [bun](https://github.com/uptrace/bun) | BSD-2-Clause |
| [modernc sqlite](https://gitlab.com/cznic/sqlite), [excelize](https://github.com/xuri/excelize), [pflag](https://github.com/spf13/pflag), [golang.org/x](https://pkg.go.dev/golang.org/x) | BSD-3-Clause |
| [coder/websocket](https://github.com/coder/websocket) | ISC |
| [React](https://react.dev), [Ant Design](https://ant.design), [TanStack Query](https://tanstack.com/query), [zustand](https://github.com/pmndrs/zustand), [marked](https://github.com/markedjs/marked), [Hugeicons](https://hugeicons.com) (free set) | MIT |
| [yaml](https://github.com/eemeli/yaml) | ISC |
| [JetBrains Mono](https://www.jetbrains.com/lp/mono/) | OFL-1.1 |
| [chai](https://github.com/chaijs/chai) 4.5.0, vendored for `pm.expect` | MIT |

The full list is in [`go.mod`](go.mod) and [`web/package.json`](web/package.json).
