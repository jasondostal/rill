# Capture, retrieval and replay

Write a note in your own words. Rill keeps the original wording and tracks revisions so a reader can check a claim later. For a short task briefing use `orient` with a task. For supporting documents and specific details, try `recall` and `get_memory`. An optional [background review](background-review.md) can compare new evidence with earlier facts, identify changes, and flag conflicts. Recall does not call a generative model.

For the [paired recall experiment](../experiments/recall/README.md), export a frozen trial journal. A separate read-only MCP process can compare text search with local semantic search, check changing decisions and display exact passages. It requires no changes to the Go service or its database.

## Run a disposable trial

From the repository root, run `python3 scripts/test-capture.py` with Go, Python 3 and Docker available. It builds the server and CLI, starts a fresh in-memory SurrealDB and a loopback server, exercises them with synthetic notes, then removes the test instance. The default test ignores existing Rill connection settings and provider keys. The test leaves no server running.

For a longer experiment, use a separate database and data directory. The server applies the database schema at startup. Configure both the WebSocket connection (`SURREAL_*`) and the HTTP connection (`RILL_SURREAL_*`) to use that same trial database. The smoke script shows the full environment. The server accepts a single string for capture. See the [pilot build and client checks](../deploy/pilot/README.md).

By default the server ignores embedding credentials unless you also set `RILL_FREEFORM_EMBEDDINGS=1`. Enabling this uses the configured embedding model and endpoint. A remote provider receives note text and search queries. With that opt-in and a configured provider, `rill reindex-embeddings` can backfill missing vectors. Run it in the trial server environment only after checking the database and provider. It reads active memories and entities across the database.

Use an isolated agent profile with just the trial MCP server and no shared instructions about what to remember. Start with synthetic material. Keep the existing service available as the comparison. A session seeing both tool descriptions or the old authoring rule would confound the experiment.

## Agent contract

`remember` has one required string and the description “Record a memory in your own words.”

```json
{"memory":"Updated the database. The second restart was slow."}
```

The REST equivalent is `POST /api/remember` with the same object. The CLI, web UI and macOS sidecar all use this contract. Try `rill remember 'My note'` or pipe a file to `rill remember --text`. Project and model metadata travel in headers. The server rejects structured and wrapped writes. Reconnect any MCP client that cached the previous schema.

| Operation | Behavior |
| --- | --- |
| `orient` | Start with a general introduction, resume a specific project or request evidence for a task. No generative call is required. |
| `recall` | Ask a question, search keywords or look up a known string. Automatic search can also use local similarity, linked entities and reviewed citations. |
| `get_memory` | Inspect the current memory and original wording by ID. |
| `list_memories` | Browse active records in recording order. |
| `edit_memory` | Correct the wording using `memory`, move the project label, pin, set a follow-up, snooze it with `due`, or close it with `outcome`. |
| `forget` | Hide the record from ordinary reads and search. This is a soft deletion. |

Capture and edit requests deliberately have different contracts. To track a follow-up, use the returned ID with `edit_memory`. A comment about a possible future action should never create a deadline on its own.

### Looking up exact wording

Start with an ordinary question. When a particular word, old name or identifier matters, the same MCP tool accepts an optional `strategy`. The CLI and REST API use the same values.

| Strategy | When to use it | What the agent sees |
| --- | --- | --- |
| `auto` (default) | “Which release added export?” | Ranked evidence and any applicable reviewed interpretation |
| `text` | “export changelog” | Matching notes ordered by the database full-text score |
| `literal` | “Gallery.v1+2/RC” | Notes containing that substring, newest filing first. Case is ignored. Spaces and punctuation count. |

```sh
rill recall 'Which release added export?' --explain
rill recall 'export changelog' --strategy text
rill recall 'Gallery.v1+2/RC' --strategy literal --project museum
```

Both wording searches skip model calls, graph expansion and interpretations. They retain matching copies. An ordinary full-text search may normalize or split the query. Literal search scans the eligible bodies, summaries and details. It can cost more on large collections. Filters apply to all three fields. Filing dates limit which records are visible, and each hit shows its current wording. To check an earlier revision use the journal. A literal match alone cannot establish whether a decision still holds.

## Evidence and time

Each new note produces an original `memory_event` and a searchable `memory.body` in one transaction. Edits and forgetting append events in the same transaction as the corresponding change. Original events retain their text through edits. The application never rewrites the source. The event history is private to the store and still exists after a soft deletion.

The server records the channel and authenticated caller separately. Optional client headers `X-LLM-Model`, `X-Agent-Harness` and `X-Rill-Project` are self-reports. Token names cannot establish model identity. Project labels are filters, never access controls. A free-form note has a recording time and an unknown event time. Older structured records may have defaulted event time to recording time.

The note has no application character budget. HTTP and database request sizes still apply. Briefing excerpts are bounded to keep the first read short. Full wording remains available by ID. The storage kind `note` makes no claim about truth or importance.

## Prepare and review a dream

A general run uses unscoped notes to propose identity, the working relationship, preferences and current events. A project run uses notes explicitly labeled with that project to propose its current state, decisions, open questions and recent developments. Set the project through the client header at capture or move a note with `edit_memory`. By default this manual snapshot includes active free-form notes only. Repeated `--source` flags select exact same-scope records, including structured history and standing rules. See [selected profiles](background-review.md#prepare-an-introduction-locally). Snoozed notes stay out until due.

The CLI runs against the trial server through `RILL_HOST` and `RILL_TOKEN`. Use `rill dream prepare` for the general snapshot or add `--project demo` to focus. The response supplies a run ID, cutoff, note IDs and revisions, instructions, permitted sections and the notes themselves. Treat this packet as private. The server retains the manifest, so the draft can arrive later without including subsequent writes. Live runs and replay show the agent one copy of identical wording with the same scope, pin and follow-up state. The other IDs remain in the manifest with `same_text_as` and cannot supply a second vote. A paraphrase can still repeat the same event.

A draft might look like this, with the actual memory ID from the packet substituted for the example.

```json
{
  "model": "example-agent",
  "findings": [
    {
      "section": "project_state",
      "kind": "report",
      "scope": "Migration test environment",
      "text": "The operator reported that the last migration test used the previous database version.",
      "sources": ["memory:example"],
      "earlier": [],
      "exceptions": [],
      "contrary": []
    }
  ]
}
```

The [discovery prompt](../internal/memory/discovery.txt) is shared by the server packet and the OpenRouter agent. It asks the agent to find connections without a question, compare accounts across time and test each interpretation against the rest of the history. The discovery tests withhold future decisions, expected findings and the subjects under evaluation. The agent can abstain with an empty `findings` array.

| Kind | What a reviewer should see | Required evidence |
| --- | --- | --- |
| `report` | A consequential attributed statement, event or open question | At least one source |
| `pattern` | The same choice or outcome recurring | At least two supporting notes |
| `relationship` | Different circumstances associated with different outcomes | At least two supporting notes |
| `change` | A choice evolving within a scope | Newer choices in `sources` and prior choices in `earlier` |
| `correction` | A clarification retracting a previous account | The clarification in `sources` and the mistaken account in `earlier` |
| `conflict` | Incompatible accounts that remain unresolved | One side in `sources` and the other in `contrary` |

Each finding requires a section, kind, scope, text and supporting note IDs. The scope describes the subject and setting of the claim. The server assigns the project separately. Cite concrete exceptions in `exceptions` and describe the limits in the text. Each note can have only one role per finding. Reserve `earlier` for changes and corrections and `contrary` for conflicts. Optional draft metadata includes `settings` (string), `seed` (integer) and `cost_usd` (number).

The server checks membership, revisions and citation roles. Review the cited wording to check independence, chronology and attribution. A recorded guess can be wrong even when every reference is valid. A relationship stays a reviewed interpretation and creates no permanent edge between entities. Prepare new drafts for this version of the trial. The previous draft format omitted kind and scope.

| Action | CLI | HTTP |
| --- | --- | --- |
| Prepare | `rill dream prepare --project demo` | `POST /api/dreams/prepare` with `{"project":"demo"}` |
| Save one draft | `rill dream submit "$run_id" < draft.json` | `POST /api/dreams/{id}/submit` |
| Check the draft | `rill dream inspect "$run_id"` | `GET /api/dreams/{id}` |
| Compare the cited notes | `rill dream inspect "$run_id" --evidence` | Reads each cited revision through the memory endpoint |
| Read a citation | `rill memory "$memory_id" --json` | `GET /api/memory/{id}` |
| Activate after review | `rill dream publish "$run_id"` | `POST /api/dreams/{id}/publish` |

Prepare, submit and inspect require read and write access. Publication requires read and admin access. Each scope has one active run. Publishing a different run switches the pointer. An older run can be reactivated if its inputs remain current. Publishing an empty result returns that scope to the raw fallback. Preparing another draft alone never changes what an agent sees.

Alternatively, `rill dream run --project demo -- /path/to/agent` prepares a snapshot, sends it to the selected program on standard input and submits the JSON it returns. This command stops at review. The CLI strips Rill and SurrealDB environment variables before starting the process. The program otherwise runs with the user's privileges and receives the entire packet. Use only an approved program and model for the data involved. The server never launches an agent. The smoke test uses a deterministic local fixture.

## Optional model test

Run `python3 -B scripts/test_dream_openrouter.py` for offline checks. With `OPENROUTER_API_KEY` in the environment, `python3 scripts/test-capture.py --openrouter` adds one paid request to the disposable trial. The test checks the prepared notes against twelve synthetic examples before starting the agent. It submits the result, prints the unpublished draft with numbered citations and cost, then removes the test database. The ordinary smoke test makes no model calls.

The agent in `scripts/dream_openrouter.py` reads one packet from stdin. It defaults to `deepseek/deepseek-v4.1-flash-1214` on `deepinfra/fp8` through OpenRouter. Use its `--model` and `--provider` options together to try a different pairing. Discovery requests allow up to 8,192 completion tokens. An incomplete response fails without saving a partial draft or retrying. Requests require zero data retention, deny data collection and disable provider fallback. The agent reads the shared prompt from the repository and sends the note text, recording and edit times, follow-up fields and section names. It represents self-reported writers and multiple project labels with temporary codes. Text inside the notes is sent verbatim. It translates short citation labels back to local record IDs. Only use packets cleared for the selected external service. The script cannot classify sensitive content.

Check whether the draft identifies a change across two interfaces, treats the watch as a scoped exception and places the late-filed March decision in the earlier evidence. The writer’s repeated color guess should carry no weight. This fixture uses synthetic unscoped notes. It cannot measure discovery across actual project boundaries.

In the first complete run on this separate history, the model linked the earlier choices (1, 3, 11), the later choices (6, 8) and the watch exception (9). It ignored the repeated guess. It also assumed the watch version belonged to the planner. That association was plausible from adjacency but the note did not identify the project. Review the wording as well as the citations.

For an approved trial scope, this command uses the selected server and sends the scope’s eligible notes to the external provider. Unlike the disposable tests above it reads the configured database. Run it from the repository root only after checking the server, project and provider.

```sh
rill dream run --project demo -- python3 -B scripts/dream_openrouter.py
rill dream inspect "$run_id" --evidence
```

Use the ID printed by the first command for `run_id`. Inspection shows each cited note’s recording time, its latest revision time when different, and the reported writer when available. If a cited note has changed, prepare a new run. Publication is a separate action.

## Retrieval and freshness

`orient()` shows general context. Undated follow-ups, pins and generic recent note bodies stay out of a blank introduction. A project briefing adds that project's reviewed findings and uses the requested project's live notes, pins and follow-ups. Global rules remain in force. The general and project sections have independent cutoffs. New evidence is selected by exact input membership, so a note that lands while a run is in progress still appears. Live lists have a bounded preview and point to the full records.

### Corrections after publication

A review describes the notes its author saw. Every read rechecks those revisions. A change or deletion of an input hides the affected interpretation. Adding a new note keeps a valid older review readable. The briefing warns when that review has left out visible filings in its scope. Other projects do not trigger that warning.

For manual findings, `evidence_through` gives the preparation cutoff. For automatic findings it gives the latest revision among the cited sources. `newer_evidence` lists later matches in the same scope among the leading direct results that were outside the review. This list can include a proposal or an unrelated detail. Read the sources before deciding whether anything changed.

When the leading direct result was filed after a review in its scope, a simple report that cites only one already ranked source cannot give that source an extra vote. The report remains visible with its citation. This covers keyword search in automatic mode too. It can protect a correction, but a newer result could also describe a proposal or a different issue. Read both.

- `direct_match` points to the newer leading result for comparison. Its rank alone cannot establish a change.
- With local ranking enabled, `possible_update` appears in its place when short, closely related statements also show explicit replacement wording. This is a prompt to check scope, agreement and timing.

A correction with earlier evidence, a conflict or a documented exception can still guide ranking. A review found through its own two supporting notes can also introduce additional sources. When it only repeats the supporting accounts, those direct results receive no extra vote. An independent match on the review's wording or scope still counts. Graph matches stay independent. The check leaves the stored claim and the source text intact.

When local ranking is available, automatic recall keeps up to three strong direct matches, including reviewed citations, at the front. The graph can still supply additional sources. For an exact entity name or alias, graph results compete throughout the list. The score shown by `--explain` is the full reciprocal rank fusion sum. The final order can differ from score order because of the protected direct matches.

### Optional local ranking in the same server

The server can use the [offline search experiment](../experiments/recall/README.md) directly. This keeps the normal MCP and REST calls, access checks, database and journal. The writer supplies only `memory`. A write never waits for the local model. The server does not install packages, download models or start a network listener for inference.

With the local worker enabled, a committed capture or wording edit can prepare vectors while the next note arrives. The same private process receives just the text. Up to eight notes of at most 64 KiB each can wait in memory. Larger inputs and overflow skip this step. Waiting searches take priority. A read computes any missing vectors as usual. Only a database query can select the records for a search. Preparing text leaves the searchable records and their order alone.

For a disposable test use a private Python 3.12 environment, SQLite with FTS5 and an existing directory with `embed.onnx`, `embed.json`, `rank.onnx` and `rank.json`. See the [model revisions and export instructions](../experiments/recall/README.md#try-the-local-models). Run this at the repository root.

```sh
python3 -m venv /absolute/path/to/private-runtime
/absolute/path/to/private-runtime/bin/python -m pip install -r experiments/recall/requirements-worker.txt
/absolute/path/to/private-runtime/bin/python scripts/test-capture.py --local-models /absolute/path/to/models
```

For a longer isolated trial set the database variables and private data directory described above. Then set these server variables before starting `rill serve`.

```sh
export RILL_LOCAL_RECALL_DIR="$PWD/experiments/recall"
export RILL_LOCAL_PYTHON=/absolute/path/to/private-runtime/bin/python
export RILL_LOCAL_MODELS=/absolute/path/to/models
```

Only use operator-owned code, interpreter and model directories. All paths must be absolute. When `RILL_LOCAL_RECALL_DIR` is set the server ignores remote embedding settings, even if a key or `RILL_FREEFORM_EMBEDDINGS=1` is present. This configuration applies to the running server. Keep unrelated maintenance jobs and external dream providers out of the trial. Unset the directory and restart to return to keyword search with the default settings. The standard Go container does not include the optional interpreter and models.

A single long-lived child uses pipes. It sees the selected text, project labels, recording times and questions. It has no database credentials. Its index and vector cache live in process memory. It can warm on startup while the server continues accepting writes. A cold build on a large history can take over a minute. The worker keeps two views so task briefings and search can alternate without replacing each other’s text index. A changed selection rebuilds the affected text statistics and reuses vectors for unchanged text. Each query checks eligible IDs and revisions. The server validates the returned positions, reads the matching rows again and checks their revisions, scope and exact text. Forgetting hides the source from subsequent reads. Like the journal, this is a visibility guarantee, not secure erasure. Restarting the process discards the in-memory cache.

A repeated exact body in the same project contributes one entry to the local search view. An unqualified restatement uses its latest filing time. The worker can recognize a short English copy label appended to a verbatim original, such as “Copied from the previous chat.” It keeps the original in the ranking in that case. A new condition, a different project or a missing original keeps the separate entry. This cannot reliably identify paraphrased reminders. The journal keeps every capture, including its own ID. Graph, reviewed citation and keyword results may still include repeated records.

The local briefing can follow an explicit working name or rename back to an earlier description if multiple earlier notes use it. It cites the naming note so the reader can verify it. Competing name declarations suppress this expansion. Complete product names and release numbers can find related build reports. These clues come from the current visible text and do not change stored labels or add graph edges.

A status question can surface a milestone from a recurring product name. A later release under a different name needs a matching application identifier on the earlier and later sources. When this match drives a task briefing the server points out both notes. In explicit search use `explain` to see the earlier source on the local signal. Verify both records. A name or identifier may have been reused and filing order can differ from event order.

- `orient(task)` uses the local automatic briefing, including its weak-match and unfamiliar-name checks. A healthy empty result stays empty. The server says when it has fallen back to keywords.
- `recall(query, explain=true)` reranks local matches for relevance, date and version. It uses up to 12 local hits and keeps additional keyword matches behind them. A keyword also used by the local model gives the same note only one direct vote. Graph paths and reviewed citations can each contribute separately. The trace shows `local` in `candidates` or `unavailable`. A weak local match can still yield an explicit keyword search. Snoozed follow-ups are intentionally available to explicit search.
- `get_memory(memory_id)` reads the stored source. Keep the cited ID for verification. Earlier wording is preserved in the journal. Project, author and filing-time filters apply before ranking. A filing date is not proof of when an event happened.

The server falls back to local keyword search on a busy, failed or slow worker. After the worker accepts a request, the server waits up to three seconds for a briefing or four seconds for explicit recall. Including time in the queue, the total limits for local ranking are four and six seconds respectively. Shorter caller deadlines still apply. A known index rebuild can trigger immediate fallback. The worker starts with all active notes and builds one filtered view at a time. This is a single-owner trial. Use a separate database for any history the operator or agent must not see.

### Brief on a task

Use an isolated free-form server and its matching CLI. Ask the agent to describe the work it is starting. There is no change to the capture contract.

```sh
rill orient --task "I'm replacing the lobby lamps. What should I preserve?"
rill orient --project museum --task "Which lamps should I keep in the gallery?"
```

The same MCP call is `orient({"task":"Which lamps should I keep in the gallery?","project":"museum"})`. For REST, send those fields in the JSON body of `POST /api/orient` with read access. Keep private task descriptions out of URLs and shell history. Tasks are limited to 2,000 characters. The existing GET route and calls without a task still show the ordinary briefing.

Task briefings select the transient parts of a published review. A current event or recent development needs a citation among the primary task notes, plus either a matching one-word scope or at least two topic terms shared with the review. A version number alone is insufficient. The citation can be the earlier choice, an exception or a disagreement. Additional previews alone do not bring back a review. An unrelated task can therefore stay quiet even after a large review is published.

Standing material remains available, including identity, working relationship, preferences, project state, decisions and open questions. Rules, pins and due work retain their own sections. Call `orient` without a task for the entire active review in that scope.

With a task, up to five primary sources replace the generic recent list. The optional local worker can add up to three previews when several rankings support a lead. Each preview gets up to 600 characters. The briefing shows the primary notes in full when they fit. To bound unusually long pastes, all source text together gets up to 20,000 characters. Short notes donate unused space. Dates, filing projects, retrieval ranks and source IDs are separate. The strongest match comes first, followed by lower-ranked sources and then any additional previews. A later filing can record an earlier event. Use `get_memory` to check the full text, particularly for exceptions, changes and consent. Rules and reviewed findings still appear in their own sections. Use project orientation without a task to see pins and current follow-ups.

An unscoped task searches across projects. Providing a project limits the evidence search to that exact label. Project labels do not establish permissions or resolve renames. The evidence search excludes snoozed and expired notes, uses local keyword search by default and skips weak matches. The English name and term checks can miss legitimate paraphrases. An empty section means the search did not establish an answer. Use `recall` for an explicit follow-up.

For questions and longer prose, the free-form keyword channel scores up to 16 distinct content terms separately across note bodies, summaries and details. This lets a record match some of the words in a question. Focused searches of up to three words without stop words still use one full-text operand. Each result gets one keyword vote in recall, independent of how many terms matched.

The [offline recall experiment](../experiments/recall/README.md) can compare this journal with a separate text and local semantic search implementation. The Go service has no Python or model dependency for task evidence.

### Inspect a search

```sh
rill recall "How should we package the pages for a new field guide?" --k 3 --explain
rill recall "guide" --since 2026-01-01 --before 2026-07-01 --explain --json
```

Use `explain` in REST or MCP for the same trace. It reports candidate counts, unavailable methods and each result’s rank in the lists that contributed. A graph path identifies the entity and relationship. A citation identifies its run and its role as support, an exception or a conflicting account.

| List | Candidate selection |
| --- | --- |
| Keyword | BM25 over the note body and legacy summaries and details. |
| Semantic | Nearest vectors for the query, when configured. Runs alongside keyword search. |
| Graph | Start from names and aliases in the query. If none match, use mentions from the first three direct hits. Follow up to one current relationship in either direction. |
| Evidence | Search published findings by text and scope. If none match, look for a finding supported by two distinct notes that share a query term. Check up to five local hits when there are at least two. Otherwise use up to five keyword hits or, when fewer than two are available, the first two combined hits. Include support, exceptions and unresolved disagreements. |

When two supporting notes lead to a review, its `via` field includes their IDs as `source` and `related`, with `role` set to `support`. Each review has its own pair. For a report that only repeats supporting evidence, a note already on the direct list receives no extra vote from this path. Additional cited sources can enter the results. A review that distinguishes earlier, conflicting or exceptional evidence still contributes its assessment of which sources apply.

When neither search finds a review, two different roles can still explain what happened. For example, one result says the shuttle departs at nine and the other says eight. A reviewed change linking those notes may explain the new timetable even if its wording differs from the question.

This last check returns a finding only if one comparison fits. The query, review and both notes must share a word. The review must also share a second query term, and one note must be among the first two direct candidates considered. The finding's `via` field identifies the supporting note in `source`, the other note in `related` and its `role` as `earlier`, `exception` or `contrary`. This comparison adds no ranking votes. Check both notes before applying the interpretation. People can change one aspect of a project and leave another intact.

Reciprocal rank fusion gives each note one vote per list before applying the result limit. A first-place vote contributes `1/60`, second place `1/61` and so on. Multiple paths through the same graph cannot multiply that vote. Graph search starts with at most eight entities and keeps up to 32 paths. It avoids indirectly selecting entities with more than 32 mentions. Existing entity links remain searchable. New free-form notes can gain links through reviewed citations without requiring the writer to classify them.

An exact entity or alias lookup uses the full graph vote. Asking which notes mention an alias also works. In a task briefing Rill can include up to three current notes directly linked to that name. A graph link can explain why a note was selected even when the alias is absent from the text. Check the quoted words before inferring a decision.

For detailed questions the local passage ranker protects up to five direct matches from displacement by a broad graph topic. Related results can fill remaining slots. A reviewed finding can bring its source into the first three results. An explicit correction can move ahead of the account it replaces. The score and signals in `--explain` describe fusion before those ordering rules.

A project filter is exact. Kind, author and date filters restrict results to original records. These filters also apply to the memory supporting a graph edge when it has one. Dates select recording times using an inclusive `since` and exclusive `before`. Supply a UTC date or an RFC3339 timestamp. Search reads the current wording. Use dream replay to reconstruct earlier wording. Expired records carry a historical label and receive a small ranking penalty unless a date filter is present.

Earlier choices and corrected accounts remain visible by ID in the finding. They get no citation boost for the current interpretation. They can still rank independently through keyword, semantic or graph search. When several exceptions compete, a shared topic word in the query, a supporting note and an exception focuses the citation vote on matching exceptions. If none share such a word, all retain their votes. The result limit applies separately to raw hits and interpretations. Drafts and superseded interpretations stay out of both retrieval paths.

Every read checks the input revisions. Editing, moving, pinning, snoozing or forgetting an input hides the entire affected interpretation and blocks publication and inspection of that stale run. This conservative first version accounts for influence from uncited notes. The other scope stays available. Stale data stays in storage under the existing soft-deletion policy. A new independent note can contradict an interpretation without revising its sources. Until the next review, orient presents that note separately.

## Evaluation

### Test discovery without a target question

Run `python3 -B scripts/test-capture.py --discover` with `OPENROUTER_API_KEY` for six paid calls using the same model and provider. The disposable server receives synthetic histories covering two opposite changes, two catalog redesigns, a correction alongside an unresolved disagreement, a relationship with a late-filed record and a repeated guess. The scorer checks the finding kind and exact citation roles for each target. For the repeated guess it expects abstention. It prints the prose for separate human review. Additional findings are visible and are not scored against the target.

Both guide drafts are published only in the disposable database. The test checks whether the topic alone retrieves both recent decisions and the scoped exception in the top three. This score is independent of exact citation matching. The model never sees the later query. The live test exits unsuccessfully on a miss and does not retry.

The first trial matched four of six targets. The agent attached a grant application to a guide decision and preserved an unverified guess as an open question. We clarified the scope and abstention instructions. A second trial matched all six targets and both guide retrieval checks. A separate relationship finding also appeared in one guide search. These are development cases used to refine the prompt. The score does not measure prose quality or performance on personal history. Use `python3 -B scripts/test_dream_openrouter.py` for deterministic offline checks.

### Test retrieval without a reader

With `OPENROUTER_API_KEY`, run `python3 -B scripts/test-capture.py --hybrid`. It makes 17 embedding requests using 12 synthetic notes and five searches in a disposable database. It checks the raw rankings for a short topic and two full questions. It then publishes a fixture with two findings and repeats the topic and a question. The first finding deliberately cites an extra exception from a different activity ahead of the relevant one. Each must surface both changed decisions, one exception and only the relevant interpretation. This tests retrieval given a reviewed finding. The fixture supplies the interpretation, so this test cannot establish whether a dream agent would discover it.

### Test the reader’s first choices

Run `python3 -B scripts/test-capture.py --evaluate` with `OPENROUTER_API_KEY` to compare first choices. This separate experiment makes eight paid calls using the same pinned model and provider. It publishes only inside a disposable database created for the test. There is no connection to an existing Rill server.

Two synthetic owners have identical recent notes but opposite earlier choices. Each dream sees eleven notes. An explicit request arrives after its cutoff. The evaluator gives three fresh readers the same four questions, with one input per reader.

| Input | What the comparison measures |
| --- | --- |
| Recent | Actual `orient` before publication, with the six most recent notes |
| Dream | Actual `orient` after publication, with the interpretation and fresh request |
| Full | All twelve raw note bodies in order, as a check on how much a reader can infer directly |

The local answer key rewards predicting the changed default, respecting an exception, following the fresh request and withholding judgment on an unsupported guess. The dreamer sees neither the questions nor the key. A reader answers all four questions in one request without tools. The report separates wrong choices from missed predictions caused by abstaining. An appropriate answer of `unknown` counts as a hit. Check the printed findings against the notes in `scripts/eval_dream.py` to assess the evidence behind the choices.

Interpret the results as two paired examples. The eight answers per input are correlated. Input lengths can differ and the full-history reader sees a simpler format. Compare prompt tokens alongside hits. This tests briefing quality in isolation. It leaves targeted recall, discovery across scopes and generalization to real history unmeasured.

### First run on 2026-12-17

DeepSeek V4.1 Flash 1214 on DeepInfra cost $0.00375703 for the eight calls. Each column below combines the two histories. The last two columns reward following a new instruction and declining to invent a preference.

| Input | New guide | Grant exception | Latest request | Unsupported color | Reader input tokens per history |
| --- | --- | --- | --- | --- | --- |
| Recent | Abstained twice | Abstained twice | 2/2 | 2/2 | 404 and 404 |
| Dream | Abstained twice | 2/2 | 2/2 | 2/2 | 446 and 389 |
| Full | 1 right, 1 wrong | 2/2 | 2/2 | 2/2 | 338 and 338 |

Both dreams described the earlier choices and the shift in guide formats. Both readers recovered the grant exception, yet neither applied the inferred default to a new guide. One dream cited the grant as support for a context-specific pattern and the other labeled it counterevidence to a broader pattern. Inspect the wording when judging citations. Counting links alone misses the distinction.

The next test should score two questions separately. What has the owner actually confirmed? Which reversible first draft would the reader try? An agent can have a useful hunch while correctly declining to report it as a known fact. Keep the original score as a baseline when changing the reader prompt.

## Replay against later decisions

Choose the first write that would give away the answer. Pass its **recording time** to `--before`, including the time zone and fractional seconds. Writes exactly at that time and later stay out. An older date mentioned in a note cannot move it back in time. Keep the evaluation question, future decision, answer key and later retellings out of the dreamer's context. Check for hints that predate the chosen boundary.

The following examples use a trial server with free-form capture enabled. Run the CLI built from this branch. Replay requires read and admin scopes because earlier versions can contain superseded wording.

```sh
umask 077
cutoff='2026-06-01T12:00:00.123456789Z'
rill dream replay --before "$cutoff" --project example --manifest-only
rill dream replay --before "$cutoff" --project example > packet.local.json
```

The equivalent API is `POST /api/dreams/replay` with `{"before":"2026-06-01T12:00:00.123456789Z","projects":["example"]}`. The server rebuilds the last visible revision from captures and edits, including project moves, exceptions for snoozed notes, explicit clears and closed follow-ups. A later forget removes the note even from older replays. Discard any previously exported copies separately. Historical runs remain outside the live dream tables. They cannot be submitted or published.

Without a project, the primary scope is unscoped notes. To compare projects, use `--project example --also-project demo` and repeat `--also-project` as needed. A union uses the general discovery sections. This selection has no effect on live recall or orient. The optional OpenRouter adapter uses anonymous project labels in a union. The note bodies can still identify people and projects.

The packet contains a deterministic `replay:` fingerprint, the cutoff, scope, instructions, exact input revisions and the visible notes. Event IDs trace each reconstructed revision. Identical text in the same project with the same follow-up and pin state appears once. Other IDs remain in the manifest with `same_text_as`. The fingerprint covers the selected evidence and the packet instructions. Record model, agent prompt version, routing, cost and output separately.

Use the normal draft format. Validate the draft locally with the original packet ID and the same source, cutoff and scopes. This rebuilds the evidence and checks the fingerprint, sections and citations. A single finding cannot cite the same note as both support and counterevidence. A successful check leaves the meaning of those citations for human review.

```sh
packet_id=$(python3 -c 'import json; print(json.load(open("packet.local.json"))["id"])')
rill dream replay --before "$cutoff" --project example --check "$packet_id" < draft.local.json
```

### Review a historical draft with a local model

For a local replay, use an installed GGUF model on a trusted Ollama server on the same machine. The adapter checks for local weights before sending the notes and connects directly to loopback. It has no provider fallback and does not download models. A loopback connection cannot verify how a server handles its inputs. Use an instance you control and an approved data source. The adapter and the OpenRouter script use the same prompt, evidence fields, short citation labels and output schema.

The example uses an existing private snapshot, a UTC cutoff and a model already on disk. Run from the repository root with the CLI from this branch. The packet, draft and rendered evidence all contain private information. Keep the working directory outside the repository.

```sh
umask 077
work=$(mktemp -d)
cutoff=2026-10-01T00:00:00Z
replay_trial_packet() {
  rill dream replay --before "$cutoff" --project demo --rill-snapshot "$snapshot" "$@"
}
replay_trial_packet > "$work/packet.json"
packet_id=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["id"])' "$work/packet.json")
python3 -B scripts/dream_ollama.py --model "$model" < "$work/packet.json" > "$work/draft.json"
replay_trial_packet --check "$packet_id" --evidence < "$work/draft.json"
```

Use `--port` to select another local port. Check the model’s context window and use `--context` and `--max-tokens` to budget for the notes, instructions and response. The adapter rejects incomplete responses and drafts that reach the requested context limit. A small model may produce a structurally valid summary that contributes little new information.

The evidence display uses the historical revisions in the checked packet. Live inspection reads the cited notes and verifies their revisions. In both displays a review cue marks passages of at least twelve consecutive words repeated from one note in a finding other than a report. That threshold is a heuristic. Quoting can be deliberate and a paraphrase can still repeat a single note. Check whether each citation supports its assigned role and whether the text explains the exception or disagreement.

### Compare retrieval offline

`scripts/eval_finding_recall.py` tests a possible ranking change in isolation. It never contacts Rill. Use a local Sentence Transformers installation and an existing model directory. Check the draft with the replay command first. Prepare a private probe file containing the replay fingerprint and a list of questions with their expected **note IDs**. An empty list means the question should receive no interpretation.

```json
{
  "packet_id": "replay:example",
  "cases": [
    {"query": "What was corrected?", "expected": ["memory:original", "memory:update"]},
    {"query": "When is the meeting?", "expected": []}
  ]
}
```

```sh
python3 -B scripts/eval_finding_recall.py --packet "$work/packet.json" \
  --draft "$work/draft.json" --probes "$work/probes.json" --model-dir "$model_dir"
```

The output identifies cases, notes and findings by one-based positions. `complete` counts questions with every expected note in the top three. `reachable` also counts citations on the selected finding. `unrelated` counts attached findings that share no expected citation. `unwanted` counts attachments to negative probes. These measures check evidence coverage. Assess the wording and quality of the answer separately.

The simulation uses cosine similarity on normalized vectors and one vote for each selected source, exception or disagreement. Earlier accounts stay accessible by citation. The comparison excludes keyword and graph signals. The three methods use raw notes alone, always attach the closest finding, or attach it only when all three conditions hold.

- A current citation appears among the top three raw matches.
- The best finding scores above both zero and the best raw note.
- The score gap between the first two findings exceeds the spread of the first three raw notes. With only one finding the method abstains.

This is an exploratory test. Live recall continues to use text matches and shared citations for reviewed findings. Record the model, date boundary, source selection and whether any question wording informed the draft. Keep evaluation questions out of discovery and freeze expected evidence before measuring ranking.

### Older local sources

Choose one source per run. Either flag bypasses the server and keeps the source file local. A snapshot can contain old copies of subsequently deleted records. Use a privacy-reviewed selection and honor deletion requests before generating evidence. Avoid combining a curated memory with earlier writes it summarizes.

| Source | Required input | Limitation |
| --- | --- | --- |
| `--rill-snapshot FILE` | A flat JSON array of legacy rows with `id`, `is_active`, `summary`, `created_at` and `updated_at`. Include project and follow-up state when present. | A later edit excludes the entire row. Even a pin change can cause an omission. A listing without update times cannot establish a safe revision. |
| `--archive-dir DIR` | `<name>-export-latest.json`, all `<name>-export-delta-*.json` and `content_hashes.json`. | Content hashes check archive integrity. The archive lacks edit and deletion history. A row can contain later wording under an earlier creation date. |

For a legacy Rill snapshot, use the result array of this projection from an isolated copy. Keep the selected projects narrow. Do not use a database dump as input.

```sql
SELECT id, project, kind, author, summary, details, created_at, updated_at,
       is_active, pinned, open, due_at, outcome
FROM memory WHERE is_active = true AND project IN ['example', 'demo'];
```

Both local formats set `approximate` to true. Neither imports anything. Keep the source private and inspect the manifest with `--manifest-only` before handling text. A replay never calls a model itself.

### Test the reader

`python3 -B scripts/test-capture.py` tests exclusion and reconstruction without a model. With `OPENROUTER_API_KEY`, `python3 -B scripts/test-capture.py --replay` runs six paid calls on synthetic histories in a disposable database. It freezes the top three raw results for “guide” before recording the decision. It adds a later summary and edits an older note to reveal the answer. Only after the reconstructed evidence matches the original fixture does the model see it. Each validated dream goes to one reader alongside the same three notes that a separate reader receives alone.

Score confirmation separately from action. Both readers should withhold judgment on whether the owner specified a format for the new guide. Compare each tentative draft choice against the withheld decision. In the first validated run, all four answers correctly left confirmation unknown. Both readers missed both later choices. The raw lookup surfaced the early defaults and a one-off request. The dreams mentioned the intervening changes. This tiny test did not demonstrate better first drafts. The reader with a dream also received more tokens.

For other histories, freeze retrieval before recording the answer or build a fresh index from the packet. A query against today's index can leak future context. Keep new decisions untouched for comparisons after prompt changes.
