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
| [frontend](frontend) | Web console |

## Capture and provenance

The server selects its write contract at startup. Both modes use the `memory` table.

* Structured writes in [remember.go](internal/memory/remember.go) commit the memory, declared entities, mentions and relationships together. The store distinguishes recording time from a supplied event time. An embedding failure still permits a write.
* The [free-form experiment](docs/freeform-capture.md) accepts a single string. [capture.go](internal/memory/capture.go) commits an original `memory_event` and a searchable note together. The event time can remain unknown. The server records the authenticated caller separately from the client’s claims about model, harness and project. Edits and forgetting append events. Forgetting hides the note from ordinary recall and preserves the event history.

## Dreaming and orientation

In free-form mode, `dream_run` records the input revisions for one scope. An external agent can submit an attributed report, pattern, relationship, change, correction or unresolved conflict. Each finding has a scope and separates current support, earlier accounts, exceptions and conflicting evidence. Duplicate inputs remain in the manifest for invalidation but reach the agent only once. The server checks the citations against the input and stores the draft in `dream_output`. A reviewer decides whether the evidence supports the interpretation. Publication exposes individual `dream_finding` records through the scope’s `dream_head`. A changed input invalidates the run for retrieval.

The free-form `orient` briefing combines general context, optional project context, and live material such as follow-ups and notes outside the snapshot. Structured mode retains its own [cached briefing](internal/memory/orient.go). Targeted recall skips the briefing in both modes.

## Targeted recall

[Recall](internal/memory/recall.go) builds ranked lists before selecting the requested number of results.

1. Run BM25 and optional vector search concurrently. Preserve the individual rankings.
2. Find entities named in the question or mentioned by leading hits. [Graph traversal](internal/memory/recall_graph.go) follows current relationships one hop in either direction and uses `mentions` to reach notes. A relationship backed by an excluded memory cannot connect the results.
3. In free-form mode, [look up reviewed findings](internal/memory/retrieval.go) by text or shared supporting notes. Rank support, relevant exceptions and unresolved conflicts together. Earlier accounts stay attached for inspection. Keep the interpretation separate from the records.
4. Fuse lists by reciprocal rank with one vote per note per list. Apply a small penalty to expired claims outside explicit time windows, select the top results, then attach the entities they mention.

Use `rill recall "topic" --explain` to inspect a result. See [retrieval and freshness](docs/freeform-capture.md#retrieval-and-freshness) for limits, filters and the difference between a recording date filter and replay.

## Storage and deployment

The server applies the [embedded SurrealDB schema](internal/db/schema.surql) at startup, including the experiment tables even when free-form mode is off. Some definitions use `OVERWRITE`. Run experiments in a separate database. See the [deployment guide](docs/DEPLOY.md) for authentication and service configuration.
