<div align="center">

<img src="docs/brand/banner.png" alt="rill — a tiny stream, flowing memory" width="640">

</div>

> Fast, MCP-native memory server. One database for documents, graph relationships, and vector search. Built for multi-agent teams tired of context waste.

[![CI](https://github.com/jasondostal/rill/actions/workflows/ci.yml/badge.svg)](https://github.com/jasondostal/rill/actions/workflows/ci.yml)
[![Go 1.26](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go)](https://go.dev/)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

Rill gives your agents a memory that survives between sessions — one place for the things worth remembering, the entities they're about, and how everything connects. Stand it up with a single Go binary and one database, point any MCP client at it, and browse it all in a fast dark-first web UI.

![Rill dashboard — memory growth over time, totals for memories, entities, documents and relations, and a breakdown by memory kind](docs/images/dashboard.png)

## Quick start

**Upgrading from 0.5.x?** The capture contract has changed. [Check the database settings, back up the data and update clients together](docs/DEPLOY.md#upgrade). Existing memories stay readable.

For a new local installation, copy `.env.example` to `.env` and set a unique `SURREAL_PASS`. Keep the default loopback bindings. On a private host, run the following command to build the server and enable initial registration through the Docker bridge.

```sh
RILL_ALLOW_REMOTE_SETUP=1 docker compose up -d --build --wait
```

Create the first administrator at [localhost setup](http://127.0.0.1:9090/setup). Then run `docker compose up -d --no-deps --wait rill` to restore the setup restriction. Sign in and issue a personal token in Settings. See the [deployment guide](docs/DEPLOY.md) for proxy configuration, authentication and data storage.

The standard build includes the web app, keyword search and graph traversal. The [local ranking build](deploy/pilot/README.md) adds semantic search without a provider key. The server never sends notes to a generative model on capture or recall. An optional [background review](docs/background-review.md) can compare authorized evidence, track changes and surface disputed claims between sessions.

To try the capture API without a persistent installation, run `python3 scripts/test-capture.py` from the checkout. It needs Docker, Python 3 and Go 1.26.12 or newer. For local UI development, run `npm ci && npm run dev` in `frontend` with a server listening on port 9090.

## Using Rill

**Web UI** — capture, search and edit notes, inspect linked entities and manage follow-ups. Press Cmd-K or Ctrl-K to search across memories. [Explore Graph and Dreams](docs/exploring-memory.md) to trace a result back to its original wording, follow a relationship, or see how a decision changed.

**CLI** — build with `go build -o rill ./cmd/rill` and put the binary on your path. Set `RILL_HOST=http://127.0.0.1:9090` and `RILL_TOKEN` in the client environment.

```bash
rill remember --project atlas "For Atlas exports we picked CSV because the importers already accept it."
rill orient
rill orient --project atlas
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
| Frontend | SvelteKit 3 | Light and dark themes, interactive graph and evidence explorer |
| Auth | Bearer tokens + RILL_AUTH_MODE | PATs for agents, local login or SSO for humans |

Rill ranks memories using full-text search, optional vector similarity and links in the entity graph. Run `rill recall "your question" --explain` to see which signals contributed to each result. The [capture and retrieval guide](docs/freeform-capture.md) also uses citations from reviewed findings and presents interpretations separately from the original notes.

## Documentation

- [ARCHITECTURE.md](ARCHITECTURE.md) — package structure, data flows, schema
- [ROADMAP.md](ROADMAP.md) — feature milestones
- [CHANGELOG.md](CHANGELOG.md) — release history

## License

MIT — see [LICENSE](LICENSE).
