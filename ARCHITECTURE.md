# Rill — Architecture

## Overview

Rill is an MCP-native memory server. A single Go binary serves MCP tools over HTTP. SurrealDB provides document storage, graph relationships, and vector search in one database. A SvelteKit frontend provides a web console.

MCP clients and REST clients use the same memory store. The CLI uses REST for ordinary reads and writes. Server-side maintenance commands such as reindexing open the store directly.

## Code map

| Location | Responsibility |
| --- | --- |
| [cmd/rill](cmd/rill) | Server startup, CLI, dream runner and maintenance commands |
| [internal/server](internal/server) and [internal/mcp](internal/mcp) | HTTP routing, REST handlers, MCP protocol and tool definitions |
| [internal/auth](internal/auth) | Authentication, access checks and audit records |
| [internal/memory](internal/memory) | Capture, graph operations, retrieval, orientation, review and replay |
| [internal/embedding](internal/embedding) | OpenAI-compatible embedding client |
| [internal/db](internal/db) | Database connection and embedded schema |
| [internal/document](internal/document) | Document storage and export |
| [frontend](frontend) and [sidecar](sidecar) | Web console and macOS menu-bar client |
| [experiments/recall](experiments/recall) | Optional local search worker and offline evaluation tools |

## Capture and provenance

MCP and REST use [one capture contract](docs/freeform-capture.md#agent-contract). [Capture](internal/memory/capture.go) writes an original `memory_event` and a searchable note in the same transaction. The server records the authenticated caller separately from the client's model, harness and project headers. The recording time is known. The time of the event described in a note may be unknown.

Editing and forgetting append events. Forgetting hides a note from ordinary retrieval and keeps the journal. Historical records with summaries, details, entities and edges remain readable. The writer supplies the note without selecting a type, comparing duplicates or constructing a graph.

## Dreaming and orientation

`dream_run` records the input revisions for one scope. An external agent can submit an attributed report, pattern, relationship, change, correction or unresolved conflict. Each finding has a scope and separates current support, earlier accounts, exceptions and conflicting evidence. Duplicate inputs remain in the manifest for invalidation but reach the agent only once. The server checks the citations against the input and stores the draft in `dream_output`. A reviewer decides whether the evidence supports the interpretation. Publication exposes individual `dream_finding` records through the scope’s `dream_head`. A changed input invalidates the run for retrieval.

The `orient` briefing combines general context, optional project context, and live material such as follow-ups and notes outside the snapshot. With a task, Orient also selects relevant source excerpts. Targeted recall searches independently of the briefing.

## Targeted recall

[Recall](internal/memory/recall.go) builds ranked lists before selecting the requested number of results.

1. Build direct candidate lists from the available search methods. The optional offline worker ranks passages with local models. The standard build uses the database text index. Remote embeddings require an explicit opt-in. Literal and keyword-only searches skip expansion.
2. Find entities named in the question or mentioned by leading hits. [Graph traversal](internal/memory/recall_graph.go) follows current relationships one hop in either direction and uses `mentions` to reach notes. A relationship backed by an excluded memory cannot connect the results.
3. [Look up reviewed findings](internal/memory/retrieval.go) by text or shared supporting notes. Rank support, relevant exceptions and unresolved conflicts together. Earlier accounts stay attached for inspection. Keep the interpretation separate from the records.
4. Fuse lists by reciprocal rank with one vote per note per list. When local ranking is active, protect up to three leading direct matches from broad graph expansion. Exact entity and alias lookups let the graph compete at every rank. Attach the entities mentioned by the selected results.

Use `rill recall "topic" --explain` to inspect a result. See [retrieval and freshness](docs/freeform-capture.md#retrieval-and-freshness) for limits, filters and the difference between a recording date filter and replay.

## Storage and deployment

The server applies the [embedded SurrealDB schema](internal/db/schema.surql) at startup. Both database connections must address the same namespace and database. Some definitions use `OVERWRITE`. Run experiments in a separate database. See the [deployment guide](docs/DEPLOY.md) for authentication and service configuration.
