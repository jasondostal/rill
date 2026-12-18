<div align="center">

<img src="docs/brand/banner.png" alt="rill — a tiny stream, flowing memory" width="640">

</div>

> Fast, MCP-native memory server. One database for documents, graph relationships, and vector search. Built for multi-agent teams tired of context waste.

[![CI](https://github.com/jasondostal/rill/actions/workflows/ci.yml/badge.svg)](https://github.com/jasondostal/rill/actions/workflows/ci.yml)
[![Go 1.26](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go)](https://go.dev/)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

Rill gives your agents a memory that survives between sessions — one place for the things worth remembering, the entities they're about, and how everything connects. Stand it up with a single Go binary and one database, point any MCP client at it, and browse it all in a fast dark-first web UI.

![Rill dashboard — memory growth over time, totals for memories, entities, documents and relations, and a breakdown by memory kind](docs/images/dashboard.png)

## Quick Start

This branch uses one string for capture. Run `python3 scripts/test-capture.py` to try the CLI and MCP with a temporary database. You need Docker, Go and Python 3. See the [pilot guide](deploy/pilot/README.md) for the build with local semantic search.

For development, start a **disposable** database and server from this checkout. The database below lives in memory and loses its contents on exit. Use separate credentials and storage for a persistent instance.

```bash
# Terminal 1
surreal start --bind 127.0.0.1:8000 --user root --pass root memory

# Terminal 2
go build -o rill ./cmd/rill
export RILL_PORT=9090 RILL_BIND=127.0.0.1 RILL_AUTH_MODE=local
export SURREAL_DB=rill RILL_SURREAL_DB=rill RILL_SURREAL_URL=http://127.0.0.1:8000
export RILL_DATA_DIR="$(mktemp -d)"
./rill serve

# Terminal 3
cd frontend && npm ci && npm run dev
```

Open http://localhost:5173/ for the web UI. The server writes the first bootstrap token to `initial-admin-token` in its data directory. Use a personal token for ongoing access.

### Docker Compose

For a local, disposable demo, use this file in the checkout root. The root Dockerfile embeds the web UI and uses keyword search by default. Replace the demo credentials before connecting any persistent store.

```yaml
services:
  surrealdb:
    image: surrealdb/surrealdb:v3.3.5
    command: start --bind 0.0.0.0:8000 --user root --pass root memory
    healthcheck:
      test: ["CMD", "/surreal", "is-ready", "--endpoint", "ws://localhost:8000"]
      interval: 5s
      retries: 5

  rill:
    image: rill:local
    build: .
    ports: ["127.0.0.1:8080:8080"]
    environment:
      RILL_PORT: "8080"
      RILL_AUTH_MODE: local
      SURREAL_URL: ws://surrealdb:8000
      SURREAL_DB: rill
      RILL_SURREAL_URL: http://surrealdb:8000
      RILL_SURREAL_DB: rill
    depends_on:
      surrealdb:
        condition: service_healthy
```

Run `docker compose up -d --build`. Get the initial token with `export RILL_TOKEN="$(docker compose exec -T rill cat /app/initial-admin-token)"` and set `RILL_HOST=http://127.0.0.1:8080`.

## Using Rill

**Web UI** — capture, search and edit notes, inspect linked entities and manage follow-ups. Press Cmd-K or Ctrl-K to search across memories.

**CLI** — set `RILL_HOST` and `RILL_TOKEN` in the client environment.

```bash
rill remember --project atlas "For Atlas exports we picked CSV because the importers already accept it."
rill orient --project atlas --task "Implement the export format"
rill recall "Why CSV?" --explain
rill recall "Atlas exports" --strategy literal
```

The CLI also accepts a file or standard input. Use `--text` to preserve a literal JSON document as note text. Use `rill edit-memory <id> --open` to track a follow-up. Older records retain their original fields. New notes support wording corrections and keep the original text.

**[Mac sidecar](sidecar/README.md)** — open the menu-bar app with ⌥Space and save with ⌘↵. The app uses the same REST contract as the CLI and web UI.

**MCP server** — connect an agent using the following configuration. Reconnect existing clients so they discover the new tools. The entire input to `remember` is `{"memory":"…"}`. See the [capture and retrieval guide](docs/freeform-capture.md) for examples.

```json
{
  "mcpServers": {
    "rill": {
      "url": "https://rill.example.com/mcp",
      "headers": {
        "Authorization": "Bearer rill_your_token_here"
      }
    }
  }
}
```

Manage tokens via the web UI at `/settings`. See [DEPLOY.md](docs/DEPLOY.md) for auth modes, proxy setup, and recovery procedures.

## Architecture

| Layer | Choice | Why |
|-------|--------|-----|
| Language | Go 1.26 | Single binary, fast concurrency, small footprint |
| Database | SurrealDB 3.3.5 | Documents + graph + vectors in one engine |
| Frontend | SvelteKit 2 | Dark theme, OKLCH colors, instant HMR |
| Auth | Bearer tokens + RILL_AUTH_MODE | PATs for agents, local login or SSO for humans |

Rill ranks memories using full-text search, optional vector similarity and links in the entity graph. Run `rill recall "your question" --explain` to see which signals contributed to each result. The [free-form capture experiment](docs/freeform-capture.md) also uses citations from reviewed findings and presents interpretations separately from the original notes.

## Documentation

- [ARCHITECTURE.md](ARCHITECTURE.md) — package structure, data flows, schema
- [ROADMAP.md](ROADMAP.md) — feature milestones
- [CHANGELOG.md](CHANGELOG.md) — release history

## License

MIT — see [LICENSE](LICENSE).
