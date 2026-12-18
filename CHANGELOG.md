# Changelog

All notable changes to Rill are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/), and the project aims to follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Breaking changes

- `remember` on MCP and REST now accepts only `{"memory":"…"}`. Upgrade the CLI, web app and macOS sidecar at the same time. Reconnect agents to refresh their tools.
- Old records remain readable. New notes keep the original text and a history of corrections. Back up the database and check the [upgrade guide](docs/DEPLOY.md#upgrade) before migrating.

### Added

- Task-specific Orient briefings, literal and keyword search, graph traversal with reciprocal rank fusion, and optional local semantic ranking.
- Explicit follow-ups, project-scoped notes, dated replay and a review step for interpretations that cite their sources.
- Packaged client tests for the CLI, MCP and web app, plus a macOS sidecar build check.

### Fixed

- Compose now uses the same namespace and database for auth, documents and memories. New application volumes are writable by the container user.
- The release workflow tests the packaged image before publishing. Pull requests and scheduled scans do not update published tags.

## [0.5.3] — MCP discovery

### Fixed
- Clients can discover tools with `server/discover` or negotiate a supported
  version with `initialize`. Rill preserves large numeric request IDs and
  returns a JSON-RPC error for unknown methods.

## [0.5.2] — MCP startup

### Fixed
- Rill now returns an empty HTTP 202 for MCP notifications. Codex can
  finish initialization and discover tools over Streamable HTTP.

## [0.5.1] — Loops: a "don't let me forget" list

Open loops were a bare flag: easy to set, nowhere to see, never closed. They
are now a small reminder list. This is not task tracking — there is no status,
assignee or priority.

### Added
- **Due dates.** `remember(due="YYYY-MM-DD")` opens a loop that stays out of
  orient until that date, then shows at the top as due.
- **Snooze and close.** `edit_memory(due=...)` moves the date;
  `edit_memory(outcome="what happened")` closes the loop and keeps how it
  ended. `closed_at` is recorded.
- **Loops page** in the web UI: Due, Open and Snoozed sections, quick add,
  close with an optional outcome, snooze presets, undo.
- `GET /api/memories?open=true`; `PATCH /api/memory/{id}` accepts `open`,
  `due` and `outcome`.

### Changed
- Orient's Open loops section lists due items first (most overdue first),
  then the newest undated ones, and counts snoozed loops instead of listing
  them.

## [0.5.0] — Writes land, orient stays small

Rill had become hard for agents to use: about one `remember` call in five was
rejected, and the boot blob had grown past what clients will accept. This
release changes both.

### Changed
- **`remember` repairs instead of rejecting.** An unknown `kind` is stored as
  `fact`; an entity with a missing or wrong type takes the type the graph
  already has for that name; an edge that names an undeclared entity declares
  it; an unusable edge is dropped. Each repair comes back in `notes`. A
  summary and an author are still required.
- **A name that exists under another type is reused, not refused.** Declaring
  `organization:Acme` when `project:Acme` exists links the memory to the
  existing node and returns an `entity_type_resolved` hint. `force_new` still
  creates a genuine homonym.
- **The "alternate form" check is a hint and needs real evidence.** It used to
  reject a write when a new name shared one uncommon word with an existing
  entity, which was wrong nearly every time ("Pirate Weather" vs "CARROT
  Weather"). It now needs two shared distinctive words, or one plus an
  initialism ("Acme CU" ~ "Acme Communities Credit Union"), and only adds an
  `entity_lexical_similar` hint; the entity is created either way.
- **`prefers` and `works_at` between other types are stored as generic
  assertions** instead of failing at the database. The edge result says so.
- **`owns` is no longer an exclusive predicate.** A new `owns` edge used to
  close the previous one.
- **Global orient is held to a size budget** (`orient.budget_chars`, default
  10000). Rules render as headlines (`orient.rule_chars`), the owner card is
  reduced to identity lines and a count, projects are listed by recency with
  the rest by name, and recent memories and open loops show the newest ten.
  On a 650-entity graph it went from about 58K characters to under 10K.
- **`list_entities` no longer returns cards.** A default call returned over
  200K characters. Use `get_entity` for one entity's card.
- The `remember` tool schema now describes entities and edges as typed objects
  with enums, and its description is a fraction of the length.

### Added
- **`find_entity`**: look a name up before writing. Returns the closest few
  entities with id, type, aliases and a one-line summary.
- **`list_memories(open=…)`** to list open loops.
- One log line per MCP tool call (tool, caller, outcome, duration), so a
  failure rate can be read from the server.
- The integration suite runs in CI.

### Fixed
- **Health checks are no longer audited, and the audit log is pruned after 90
  days.** The container healthcheck wrote a row every few seconds; on one
  install that was over a million rows and 97% of the database.
- Array parameters sent as a JSON-encoded string (`"entities": "[...]"`) are
  accepted.
- Entity hooks no longer cut inside names like `example.dev`.

## [0.4.2] — Security: OAuth consent, setup gate, client IPs

Three fixes from a code review. If you run Rill behind a reverse proxy with
OIDC enabled, or in local mode behind a trusted proxy, upgrade.

### Security
- **MCP OAuth now asks before it authorizes.** `/oauth/authorize` used to
  redirect straight to the OIDC provider. Client registration is open, so
  anyone could register a client with their own `redirect_uri` and send a
  signed-in person a link: a live SSO session completed the flow with no
  prompt and the authorization code went to the attacker. Rill now shows a
  consent page naming the client and the host the access is going to, and
  only an approval from that same browser (form token + `SameSite=Strict`
  cookie) continues to the provider. `/oauth/callback` refuses any request
  that was not approved.
- **`RILL_OAUTH_REDIRECT_HOSTS`** (new, optional): comma-separated hosts a
  client's `redirect_uri` may use, e.g. `claude.ai`. Enforced at registration
  and at authorize, so it also retires clients registered before it was set.
  Unset keeps the old behaviour (any HTTPS, non-loopback host).
- **Setup can only ever create the first user.** `POST /api/auth/setup` did
  not check whether an account already existed; it relied on the
  localhost-only gate alone.
- **Client IP no longer comes from the caller.** Behind a trusted proxy the
  source IP was read from the leftmost `X-Forwarded-For` entry, which is the
  part the client controls. Sending `X-Forwarded-For: 127.0.0.1` passed the
  setup gate, and any value dodged per-IP rate limits and wrote a false
  address to the audit log. The header is now read from the right, skipping
  trusted proxies.
- `/oauth/*` is rate-limited per IP.

### Fixed
- `/oauth/authorize` returned 500 on databases created before the
  `authentik_*` → `oidc_*` field rename: the old required
  `authentik_code_verifier` field was still defined, so the pending-auth
  insert was rejected. New MCP clients could not connect. The leftover fields
  are now removed on start.

### Upgrade notes
- Schema: three optional fields on `oauth2_pending_auths`, added on start;
  two obsolete ones removed.
- MCP clients that are already connected keep working (tokens and refresh are
  untouched). Connecting a new client now includes one Approve click.

## [0.4.1] — CLI parity

### Changed
- `rill doc <id>` now fetches the document proper (metadata header + full
  content, `--json` supported) instead of dumping the export.md rendering.
- `rill doc-put` uses PATCH for updates (`--id`) and POST for creates, and
  requires `--title` on both — matching the server's validation. Help text
  now recommends `--file`/stdin over shell-substituted content (the
  `$(cat ...)` corruption class).
- `rill doc-delete` help notes the admin-scope requirement.

### Removed
- `rill set-version` — same redundancy as the MCP tool removed in 0.4.0:
  `add-edge` with the exclusive `version_is` predicate covers it. The REST
  endpoint stays for the web UI.

## [0.4.0] — MCP surface trim

Tool-surface cleanup after an in-anger usage review: keep tools that are the
only way to do something; cut tools that overlap a better one.

### Removed
- **`discover` / `load` meta-tools** — rill's own progressive-disclosure layer
  predated harnesses doing deferred tool loading natively; now it's a second
  layer of indirection nothing invokes. `tools/list` always returns full
  definitions (standard MCP). The `RILL_COMPACT_TOOLS` modes are gone with it —
  a compact list with no `load` would strand clients.
- **`set_version`** — pure sugar over `add_edge` with the `version_is`
  predicate, which is exclusive and already supersedes correctly. The store
  function, REST surface, and remember-inline `version` field are unchanged.
- **`edit_notes`** — hand_notes is the human-curated voice; the web UI (and
  REST/CLI) is the right pen for it, not an agent tool.

## [0.3.0] — Orient v2

Four additions to `orient`, rill's boot-context render, aimed at making it a
sharper "what's going on" briefing instead of a static dump.

### Added
- **Open loops** — memories can be flagged `open` (via `remember(open:true)`
  or `edit_memory(open:...)`), and orient now renders a "## Open loops"
  section listing every active open memory, oldest concern first, with an
  `(opened YYYY-MM-DD)` marker. Closing a loop (`open:false`) retains its
  `opened_at` for the record.
- **Per-caller delta** — orient now resolves the calling identity and renders
  a "## Since last orient (Nd ago)" section right after the header: new
  memories, entities touched, edges opened/closed, and new rules since that
  caller's last orient. First-time callers get `_first orient for this
  caller_` instead. The delta is computed fresh on every call and spliced
  into the cached render — it never lives in the orient cache blob itself.
- **Map** — global orient gains a final "## Map" section: dormant/unsurfaced
  projects, every document title (with type), entity counts by type plus the
  top 10 by mention count, and a closing pointer to `get_entity` / `doc_get`
  / `recall` / `orient(project=...)`. Deliberately generous — it's the index
  of everything reachable but not rendered above the fold.
- **Focus** — `orient(project=X)` now assembles a focused subgraph instead of
  just filtering the global render: rules, the owner's identity card, the
  scoped delta, the project entity's full (untruncated) card, all of its
  1-hop edges with neighbor summaries, project-scoped document titles, open
  loops, and recent memories — plus a pointer back to the global map.

### Changed
- Schema: `memory.open` (bool) and `memory.opened_at` (option\<datetime\>)
  fields, applied idempotently; existing rows read as closed (`NONE` == false).

## [0.1.0] — Initial public release

The first public release of Rill: a fast, MCP-native memory server backed by a
single Go binary and one SurrealDB instance.

### Memory & graph
- Store, search, recall, and edit memories over MCP, REST, and the CLI
- Entities extracted from each memory and linked into a knowledge graph
- Hybrid retrieval — vector similarity fused with full-text search
- Entity-anchored search that traverses graph relationships
- Background curation: clustering, dedup, and aging of stale memories
- Document storage with markdown/PDF export

### Interfaces
- **Web UI** (SvelteKit) — memory browser with search, filters, and card/dense
  views; inline edit and delete; an Explore graph view; a dashboard with stats
  and growth charts; a Cmd-K command palette; full keyboard navigation
- **CLI** — single authenticated binary at full parity with MCP/REST
  (`orient`, `recall`, `remember`, `entities`, `merge-entity`, `set-version`,
  `doc-put`, `doc-delete`, …), cross-compiled for macOS arm64 and Linux amd64
- **MCP server** — meta-MCP `discover`/`load` pattern; works with Claude
  Desktop, LM Studio, and other MCP clients

### Theming
- Dark-first design with a runtime OKLCH theme engine — curated presets plus
  live tuning sliders, applied site-wide

### Auth & deployment
- Bearer-token (PAT) auth for agents and the CLI; create/list/revoke in the web UI
- Human auth via built-in local login or a trusted reverse proxy (SSO)
- Docker Compose deployment; reverse-proxy + TLS supported
- CI: lint, test, SAST, dependency and image vulnerability scanning
