# Security

## Reporting a vulnerability
Please report vulnerabilities privately through GitHub's
[private vulnerability reporting](https://github.com/codeen15/pyro/security/advisories/new),
not in public issues. Include the version (`pyro version`), what you did and what happened.
Fixes go into the latest release; there are no long-term support branches yet.

## What Pyro protects against
Pyro sends requests on your behalf, runs scripts from collections, loads plugins and can
generate a lot of traffic. Its defences, by boundary:

**The local server (`pyro serve`)**
- Binds to `127.0.0.1` by default and requires the random session token it prints on every
  API call, as a header (so cross-site forms can't call it). The event WebSocket checks the
  token and rejects cross-origin connections.
- When listening on loopback, it answers only requests addressed to a loopback name or
  address, so a web page that rebinds its domain to 127.0.0.1 (DNS rebinding) can't reach
  it, even with `--no-token`.
- `--no-token` is refused unless bound to loopback. Binding elsewhere (`--host 0.0.0.0`)
  keeps the token mandatory; anyone with it has full access, so use it only on trusted
  networks.

**The team server (`pyro serve --team`)**
- Accounts sign in with a password (argon2id hashes).
  - They get a 15-minute access token (a JWT signed with HS256) and a 14-day refresh token
    (random; the database keeps only its SHA-256 hash).
  - Browsers hold both in HttpOnly, SameSite=Lax cookies (Secure behind https), so page
    scripts can't read them.
  - Tokens are checked for signature, algorithm (HS256 only, never `none`), issuer and
    expiry. Every request also checks the account isn't disabled and the token wasn't issued
    before the user's last password change or sign-out-everywhere.
  - The signing key comes from `PYRO_JWT_SECRET` or `<data>/jwt.secret` (mode 0600). Anyone
    with it can forge tokens, so protect the data directory and the environment.
- **LDAP:** Pyro never sends an empty password (servers treat that as an anonymous bind),
  escapes the username in the search filter, and refuses ambiguous matches. Use `ldaps://` or
  `startTLS`, and keep the service account read-only.
- **OpenID Connect:**
  - sign-in uses the authorization code flow with PKCE (S256), a random state and nonce
    carried in a short-lived signed cookie, and full ID token verification (signature,
    issuer, audience, expiry, nonce);
  - an SSO sign-in takes over an existing account with the same email only if the provider
    marks the email verified, or the provider is set to `trustEmail`;
  - `allowedDomains` limits who can sign in.
- **Personal access tokens:** `pyro_pat_` plus 256 random bits, stored as SHA-256 hashes.
  They can expire and be revoked, and stop working when the account is disabled. Password
  reset links are single-use, hashed, and expire after 1 hour (emailed) or 24 hours
  (admin-made). "Forgot password" answers the same way for every address.
- State-changing requests authenticated by cookie need the `X-Pyro-CSRF` header and a
  same-origin `Origin`, so other sites can't act with a member's cookie. Bearer-token
  requests are exempt, because a browser never adds that header on its own. The server
  sends no CORS headers.
- Failed sign-ins are rate-limited per account and per IP. Unknown emails cost the same time
  as wrong passwords.
- Every project route has a minimum role (viewer, editor, owner, or server admin for plugins),
  checked on every call. A test fails if a route has no entry. Non-members get 404.
- Invite tokens are random 32-byte values. Only their SHA-256 hash is stored, and they expire
  (at most 30 days). Email invites work once and only for that address. Owners can revoke
  them. Anyone holding a link invite can join until it expires, so share it like a password.
- Sign-up is invite-only by default. The first account becomes the administrator, so create
  it before exposing the server.
- Members make the **server** send requests and run collection scripts. Anyone with access to
  a project can reach whatever the server's network can reach (SSRF by design), including
  internal services and cloud metadata addresses. Run it in a network segment that matches
  what your team is allowed to test.
- Uploaded project archives are size-limited (200 MB expanded). Their paths are checked so
  no file lands outside the new project folder, and symlinks are skipped.
- Request bodies never read files outside their project. Mock servers are disabled. Load
  tests are capped server-wide (`--max-loads`).
- Serve it over HTTPS (`--tls-cert`/`--tls-key` or a reverse proxy with `--public-url
  https://…`). Over plain HTTP, passwords and cookies can be read on the network.
- Cookies and OAuth 2.0 tokens fetched while sending requests are shared by a project's
  members.
- Keep the PostgreSQL password in the environment or an untracked `.env` (the repository
  ignores `.env`), and use `sslmode=require` (or stricter) when the database is on another
  machine. Pyro removes the password from connection errors it prints.

**Workspace content (imported collections, cloned repositories)**
- Scripts run in an embedded JavaScript engine (goja) with no file system, process or
  environment access; `pm.sendRequest` can make HTTP requests only.
- Request bodies can only read files inside the workspace (symlinks followed) unless
  `allowFilesOutsideWorkspace: true` is set in `pyro.yaml`.
- Load tests ask before sending traffic to hosts that aren't loopback or listed in
  `loadAllowHosts`.
- Workspace paths are checked so files can't be read or written outside the workspace.
- Treat a collection like code: sending its requests sends whatever it contains to wherever
  its URLs point.

**Plugins**
- WebAssembly modules run in wazero's sandbox: no file system, no environment, and network
  access only through host functions that check the hosts the manifest declares.
- A plugin is unusable until you approve its capabilities; a new version asking for more
  needs approval again. Calls are time-limited; a crash or timeout discards the instance.
- Index downloads must use https (plain http only for localhost), and every archive must
  match its sha256 in the index.
- Approving `network: ["*:*"]` lets a plugin connect anywhere; approve only plugins you trust.
- Catalogue plugins are signed per plugin with minisign (Ed25519) by the source's key. A valid
  signature proves the holder of the source's key approved exactly these bytes, with this name,
  version and author. It does not cover the index's title, description, kinds or repository
  (unsigned metadata), and it does not vouch for the code beyond whatever review that source's
  maintainers did before signing.
- Unsigned plugins (local folders, sources with no key, archives not recognised from a source)
  are labelled as such and still need capability approval like any other.
- A signature that fails to verify is refused, never installed as unsigned. Listing checks the
  signed note: an entry that fails it is left out of the listing (and the source reported).
  Install checks the archive's signature again, and a bad archive signature fails the install,
  so a tampered index or download fails.
- An upload made while a keyed source can't be reached can't be matched to that source, so it
  installs as Unsigned and the response names the source (`unchecked`); install it from the
  catalogue once the source is back to record its signer. On the CLI, an `<archive>.minisig`
  whose key no configured source has is not checked (with a warning) and the archive installs
  as Unsigned unless a source lists it; a `--sig` file must verify.
- Replacing a plugin whose signature was verified with one from a different signer, or with an
  unsigned one, asks for confirmation (API: `409 signer_changed`) and then needs capability
  approval again, even when the permissions are the same. Any signer change resets approval,
  including Unsigned to signed (which needs no confirmation).
- The recorded signer is the source's name from the configuration, not something in the key or
  the archive. Keep the same sources configuration (names and keys) for every process that
  shares a plugins folder (the CLI, `pyro serve`, the team server, agents), or the same plugin
  shows a different signer, or none, depending on who installed it.
- The official source is built in but stays inert until its URL and keys are filled in (a
  release build with an invalid URL or key fails at startup rather than dropping it); other
  sources come from `PYRO_PLUGIN_SOURCES`, `PYRO_PLUGIN_OFFICIAL` and `PYRO_PLUGIN_INDEX`
  (the environment, so only whoever runs the server adds one). An install with no source named
  fails closed if a higher-priority source can't be reached, rather than falling through.
- A keyed source can sign its whole index (`index.json.minisig`, trusted comment
  `pyro-index signed=… expires=…`). Once a plugins folder has accepted a signed index from a
  source (recorded per source name and index URL in `sources.json`), that source's index must
  stay signed, unexpired and no older than the newest one accepted, or the source is reported
  unreadable. This stops a mirror or an attacker on the hosting from replaying an old snapshot
  (to keep a revoked or vulnerable version installable) or freezing the catalogue, for as long
  as the record lasts; a new machine accepts any unexpired signed index, so the expiry (30 days
  in the registry template) bounds how stale it can be. A keyed source that has never signed
  its index is read as before.
- Revocations: a signed index's `revoked` list withdraws versions. They are not listed or
  installable, and an installed copy from that source stops running (`revoked` in
  `state.json`) after the next check (start and every 6 hours in `serve`, the team server and
  agents; on demand in the CLI and UI). A keyed source's revocations count only from a signed
  index, so someone who can change the index without the key can't switch plugins off. The
  same unsigned archive installed from a file, with no source recorded, isn't covered.
- Replacing a plugin with an older version needs confirmation (`409 downgrade`, `--force`).
- `PYRO_PLUGIN_REQUIRE_SIGNED` makes a process install and run only plugins a configured
  source's key verified. It is set by whoever runs the process, like the sources, and must be
  set on every process sharing a plugins folder.
- Known limits: whoever controls a higher-priority index, without its key, can drop an entry
  (or, for a source that doesn't sign its index, serve an older entry) so an install with no
  source named falls through to a lower-priority source or an older version; name the source
  (`--source`, or the source in the UI) to avoid that. Revocation and freshness are only as
  timely as the last successful check; a machine that can't reach the source keeps running
  what it has.
- Registry maintainers (`deploy/plugin-registry`): the signing key lives in a `plugin-signing`
  environment limited to `main`, and only the publish workflow's `sign` job uses it. That job
  signs the archives the `build` job hands over as an artifact and never runs plugin code; the
  build job and pull request jobs build and test plugins without any secrets.

**Distributed agents (`pyro agent`)**
- Require a bearer token (random if not given) and run one test at a time.
- A controller with the token can make an agent send load to any host and run the
  collection's scripts on it. Keep the token secret and the port reachable only from your
  controllers.
- Traffic is plain HTTP unless the agent is started with `--tls-cert`/`--tls-key`; use TLS
  on untrusted networks.
- Agents that connect out (`--connect`) present the controller's agent token; the
  controller's agent listener (`--agent-listen`) accepts only that token and is separate
  from the UI's listener. Put it behind TLS (e.g. a reverse proxy, then `--connect https://…`)
  across untrusted networks.

**Load agents on a team server**
- Only server administrators add, change, rotate or remove agents (`/api/v1/admin/agents`,
  CSRF-protected); each change is recorded in the server activity log. Anyone who can start
  load tests can pick from the agents, and the server sends them the plan, requests, variables,
  data rows and body files of the test. An agent is trusted with that data, so only
  administrators decide which machines are agents.
- Each agent has its own token. A **direct** agent's token (the server dials it) is stored
  encrypted with AES-256-GCM, under a key derived with HKDF from the server's JWT secret
  (`PYRO_JWT_SECRET`, or the `jwt.secret` file in the data directory). The server must present the token, so it can decrypt
  it: whoever has the database and the secret can read it, and changing the secret makes the
  stored tokens unreadable (re-enter them). A **connecting** agent's token is generated
  (256 bits), shown once and stored only as a SHA-256 hash.
- A connecting agent's token lets that machine register as the agent and run tests the server
  sends it; it grants no access to the web UI, API or data. A direct agent's token is only
  ever sent to its own address.
- `/agent/v1/connect` is on the server's main listener, outside sign-in and CSRF (it is a
  WebSocket authenticated by the agent token). Unknown tokens get `401`. After 5 failed
  attempts from one address in a minute, that address gets `429` for a minute. Only failures
  are limited, so a valid token always connects, also behind a proxy shared with other
  clients; guessing a 256-bit token is not feasible either way.
- Removing or rotating a token cuts the agent off at once, including connections that have
  not finished their handshake.
- `http://` and bare `host:port` agent addresses and a plain-HTTP server address send tokens
  and test data in clear text. In **Administration → Agents**, direct agents with such an
  address show a **not encrypted** tag, and the add/edit dialog notes it under the address;
  the dialog for a connecting agent notes it under the server address when that starts with
  `http://`. The table doesn't mark connecting agents (behind a proxy that ends TLS the server
  can't tell how they connected). Use `https://` on untrusted networks.
- An administrator who changes a direct agent's address without entering a token keeps the
  stored token, so it is sent to the new address. Administrators are trusted with every token;
  to move an agent to a new host, enter its token again (or give the new host its own).
- The command shown for a connecting agent takes the server address from `PYRO_PUBLIC_URL`;
  without it, from the request's Host header, which a client controls. So the address is used
  only when it is a plain `http(s)://host[:port]` URL, and every value is single-quoted for a
  POSIX shell. Set `PYRO_PUBLIC_URL`.
- Agents from `--agent` flags keep using the shared `--agent-token`, read from the flag or
  environment, not the database.

## Out of scope
Denial of service by someone who already holds a session or agent token or a team account; load tests you
point at systems you aren't allowed to test.
