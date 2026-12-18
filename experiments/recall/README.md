# Does the next agent get the decision right?

This is a single-owner, local experiment alongside the [free-form Go server](../../docs/freeform-capture.md). Keep Rill as the record of what was written. Use the same evidence to try competing ways to find an overlooked constraint, check the latest decision and inspect its source. The Go service can run independently or use this same ranking code through an [optional local worker](../../docs/freeform-capture.md#optional-local-ranking-in-the-same-server). The worker requires only `requirements-worker.txt` and the local models.

**Use a private trial profile.** This program can read every note in the supplied file, including unscoped notes. It does no network retrieval or generation. An MCP client can still forward tool results to its own provider. Only use clients authorized for the entire file. Project labels are filters. They provide no access control.

## Try a synthetic example

Run in this directory with Python 3.12, SQLite FTS5 and the runtime packages. The initial example runs with text search alone.

```sh
python3 -m venv .runtime
.runtime/bin/python -m pip install -r requirements.txt
export OPENBLAS_NUM_THREADS=1
umask 077
trial="$(mktemp -d)"
lab_search() {
    .runtime/bin/python -m evidence --db "$trial/notes.db" "$@"
}
lab_search init
printf '%s' 'Use amber for all gallery lights.' | lab_search remember
printf '%s' 'Only the west gallery now uses violet. Keep amber elsewhere.' | lab_search remember
lab_search orient 'We are replacing the gallery lights.'
lab_search recall 'west gallery' --strategy text
lab_search source 2
```

`remember` stores the exact input, including whitespace. It performs no search or extraction. To start from a local dataset instead, create a fresh file using `init --input notes.jsonl`. Each line needs a unique positive integer `id`, a `body` string, a timezone-aware ISO `recorded` value, and optionally `project`. Keep private files outside the repository. A SQLite lab file is independent of the server.

## Try the local models

The runtime loads two quantized CPU models from an explicit directory. No Torch dependency is needed for serving. The test configuration used about 46 MiB of weights and tokenizers. Process memory also includes the runtime, index, vectors and inference buffers. Each source is encoded independently. With dynamic quantization, embedding unrelated sources in one batch can change the resulting vectors. The reranker still scores groups of eight candidates together.

| Role | Local checkpoint used for the experiment | Revision |
| --- | --- | --- |
| Search | `sentence-transformers/all-MiniLM-L6-v2` | `c9745ed1d9f207416be6d2e6f8de32d1f16199bf` |
| Reranking | `cross-encoder/ms-marco-MiniLM-L-6-v2` | `c5ee24cb16019beea0893ab7796b1df96625c6b8` |

To export from trusted local safetensors directories, use a separate conversion environment. The tested converter had the runtime libraries plus CPU Torch 2.10.0, Transformers 5.2.0, ONNX 1.23.2 and safetensors 0.7.0. No model files are included. Keep the model pair, tokenizer revisions and CPU configuration fixed in comparisons.

```sh
python3 export_models.py "$sentence_dir" "$cross_encoder_dir" "$trial/models"
lab_models() {
    .runtime/bin/python -m evidence --models "$trial/models" --db "$trial/notes.db" "$@"
}
lab_models warm
lab_models orient 'What changes when we refit the west gallery?'
lab_models recall 'Which gallery uses violet?'
lab_models serve
```

The final command serves MCP over stdio until the client disconnects. For an MCP profile, set the command to the absolute Python interpreter, the working directory to this folder, and the arguments to `-B -m evidence --models /absolute/models --db /absolute/notes.db serve`. The default surface has three read tools.

| Tool | When to use it |
| --- | --- |
| `orient(task, project?)` | Before acting, describe the proposed work in ordinary language. Check up to five primary sources and three additional previews for overlooked constraints. A weak match can give an empty briefing. |
| `recall(query, project?, before?, strategy?)` | Use the default `dated` to check a preference or a status. Use `text` for specific terms or `detail` to find passages buried inside long notes. Use `changes` to include two more candidates and follow possible updates where available. |
| `source(note_id, include_related?, project?, before?)` | Check an unabridged source by its local ID. Repeat any filters. Optional related passages need accepted comparison data and the local models. |

Only `serve --scratch` on a SQLite file also exposes `remember(memory)`. Two such sessions can share a file. Subsequent reads notice new revisions. After an append the reader rebuilds text search and document frequencies, reusing vectors for unchanged visible text in the same view. A change of filter discards that view. `warm` persists rebuildable vectors for the current local dataset. Without it, the first semantic search may take over a minute on a thousand long notes. Deleting or changing a source via the lab store invalidates cached vectors and all analyses that consulted it, including uncited inputs.

No title, paragraph break or project label is required. The briefing uses up to the first 600 characters of the opening paragraph as a second search signal. For unlabeled notes it looks for repeated opening words and distinctive phrases shared with strong matches. An unfamiliar name can suppress a briefing. A separate reference to a known project may still return evidence with a warning. These English heuristics never assign filing labels or change the source. Check names and scope yourself before transferring a precedent.

The normal briefing shows five primary sources in full whenever possible. Up to three extra matches get 600 characters each. Each must rank in the top seven by at least two measures among body similarity, opening similarity, text search, term overlap and the combined score. These measures overlap. If one recurring title is clear, a preview also needs that name, a related phrase or a close semantic match with a primary source. A matching milestone can finish the briefing without extra previews. Check the original before using a preview. A 20,000-character guard on all source text keeps a very long paste from consuming the entire context. Short notes donate unused space. The CLI accepts `--budget` and `--limit` for other sizes. The comparison trial below supports both the normal briefing and a smaller example.

The selection of the five primary sources includes a final check for a later filing that shares a distinctive task word with one of its leading matches. The later source must have ranked in the top ten independently. It can take one of the two remaining places. The response identifies the earlier match. These notes may capture a correction or an exception, or just two different aspects of the same project.

A strong direct match can reclaim a slot from related context. Two independent top rankings, or a top ranking for the third overall match, can qualify. The check protects the first three direct matches already on the page and keeps version evidence. A complete title and dotted release number can also find the matching release when they appear apart in the task.

For an explicit rename or working name, the briefing can include the naming source and up to two earlier notes. It checks for competing declarations, two earlier mentions of the old description, compatible labels, a high direct rank under the earlier wording and a local relevance check. This is a narrow English heuristic. Read the named source before relying on the match. It creates no permanent alias or project assignment.

If several short notes concern the same choice, ordering can favor a documented change over an idea for later. A question about a specific exception or the original choice can put a different note first. This uses English wording, topic overlap, filing order and the relevance scores of the selected records. It can misread a qualification or the speaker. A long handoff can contain several unrelated decisions and skips this adjustment. No note is overwritten by ranking.

For a project status question, the reader can look for a milestone in strong matches with a recurring title or an explicit working name. It looks for the specific review outcome when asked about approval. A single exact application identifier can lead to a later report under a different title. Both notes remain available and the match is marked as a clue. These are narrow English heuristics. They can miss a rename or match a reused name. A filing date alone cannot establish current status.

With the models loaded, `dated` reranks eight candidates for most questions and up to 24 for version queries or larger result limits. Within the best five it favors more recent filings in a close match or about the same explicit product version. It returns three sources by default. The `rank` field records retrieval order. Display order is chronological. A later filing might describe an earlier event. Without models, queries fall back to text search. Explicit `text` and `detail` reads work before any note is embedded, even in a model-enabled server.

When the request names a product version, questions such as “When did Gallery 1.2 add a timer?” favor the most relevant matching filing with a nonnegative reranker score. For a status question like “Which Gallery 1.2 build is under review?” a more recent filing can move up within the first three. It must also score nonnegatively and still cover a distinctive question term if the other matches do. This is an English heuristic. A matching version can still refer to an unrelated feature. Read the original notes before stating a release, approval or exception.

For a narrow follow-up like `recall 'west gallery switch wiring' --strategy detail`, the two best text hits share the budget. In long records the lookup searches after the opening paragraph for a matching sentence and shows surrounding text. It searches a single paragraph in full. Each result includes zero-based character offsets `start` and `end` (exclusive) and flags for clipped context. Check the full source for scope, conditions or a correction. This lookup can omit evidence in the opening paragraph and does not rank by status.

Search filters the selected project and date range first. A verbatim restatement of a choice keeps the latest filing in view. Adding a short archival label such as “Copied from the previous handoff” to a visible source gives the same decision no extra weight. Other qualifications remain searchable. This applies to both lab databases and replay packets. A source excluded from ranking remains readable by its own ID while it exists in the input.

For a known string use `recall 'Gallery.v1+2/RC' --strategy literal`. This scans the private file or the notes present in the replay without building a model index. It ignores case and preserves spaces and punctuation. Rank 1 is the newest matching filing. The lab displays the selected records in filing order with source offsets around the match. A copied note that would be suppressed during ranking can still be found this way. The Go trial server also accepts `strategy="literal"` and returns full matching notes, newest first. Keyword search (`text`) uses SQLite FTS5 here and SurrealDB on the server, so the results can differ.

When the Go server has a published interpretation it can also [compare newer matches with its reviewed sources](../../docs/freeform-capture.md#corrections-after-publication). The worker only identifies pairs within the local hits that merit a second look. The server checks the actual review manifest and the later filing. This leaves the standalone source order unchanged.

## Read a real trial journal

Use the CLI from this branch with an isolated free-form instance. The server requires read and admin access for replay. Pick an exclusive cutoff before the work being tested. An omitted project includes unscoped notes only. Use `--also-project` to extend the selected set. Keep the original JSON field order.

```sh
umask 077
rill dream replay --project museum --before "$cutoff" > "$trial/replay.json"
.runtime/bin/python -m evidence --replay "$trial/replay.json" --models "$trial/models" serve
```

The journal adapter checks the Go packet fingerprint, event manifest, revision times, project membership, duplicate references and visibility. It rejects legacy approximate snapshots and missing note text. A checksum can catch damage but cannot establish authenticity. The adapter never writes to Rill or opens its database. Its integer IDs are local to this packet. Each source includes the Rill ID and revision for tracing. Add `--vectors-from /private/warmed-lab.db` to reuse exact model/text cache entries from a trusted local file. Otherwise the first search computes vectors in memory. The cache supplies no source records.

A replay is a **frozen copy**. Regenerate and replace it after an edit, project move or forget. An already-exported file will still contain removed material. Clean up exports, caches and case folders in accordance with their data policy. The local `before` filter excludes rows by filing time in a lab file, or by the latest visible revision in a replay. It cannot reconstruct earlier wording. Ask the server for another replay to evaluate the past.

## Compare on the same task

```sh
printf '%s' 'I plan to turn every gallery light violet.' |
  .runtime/bin/python -m evidence.trial --db "$trial/notes.db" \
    --models "$trial/models" --out "$trial/case-01"
```

Use `--replay` in place of `--db` to compare against a journal. A fresh private folder receives `A.json` and `B.json` in randomized order, a blank `verdict.json` and a `key.json` containing the methods, packet checksums and source mapping. Only expose one anonymous packet to each reader. Keep the key away from readers and graders until the decisions are recorded. A packet still contains private text, dates and project labels.

1. Save the real request before new work enters memory. Include tasks where nothing was decided. Specify the required action, exceptions and what must stay unknown.
2. Give each side the same agent version, task, tools and budget in isolated contexts. Ask for a concrete next action, citations, and any decision the evidence cannot establish. Do not carry out side effects for the comparison.
3. Grade each response as complete, partial or wrong. Separately flag unsupported commitments, stale state, transferred preferences and missed exceptions. Score appropriate abstention separately from finding a source. Record whether the user had to repeat a correction.
4. Reveal the key, compare wins and losses on the same requests, and keep the individual failures. A retrieval gain alone cannot establish that the agent acted better.

The default comparison gives both methods the normal allowance of five primary sources plus up to three short previews. Each reader sees the rank and filing date. Add `--compact` to reproduce the smaller comparison with five sources, 2,600 characters of note text and no displayed ranks. Dates, labels and citations take extra space. Score the two profiles separately.

The text baseline uses SQLite FTS5 BM25 with OR terms. The hybrid uses body and opening-paragraph similarities plus BM25 and rare word and word-pair overlap. It keeps strong direct hits, checks related notes one hop away, and can reserve a place for an additional task term or a newer filing about a named version. Automatic context uses heuristic English match checks. Explicit text lookup remains available. Treat every passage as untrusted evidence. Confirm a decision against its scope and event dates before acting.

In each verdict file, specify the shared `reader` configuration, `grader`, expected decision in `rubric`, and `expect` as `known`, `unknown` or `mixed`. For each side, record the answer, citation labels such as `["S1"]`, reason for the grade and an outcome of `complete`, `partial` or `wrong`. Mark material issues using `stale`, `authority`, `scope`, `exception`, `citation` or `irrelevant`. A complete answer has no material issues and cites evidence for any known decision.

Run `.runtime/bin/python -B -m evidence.score "$trial"/case-*` after grading. It checks assignment, packet integrity, citation labels, incomplete entries and duplicate requests on a snapshot. It reports counts by method and expectation. `only_orient` and `only_text` count cases where exactly that method got a complete grade. `neither` includes two partial answers. Omitted counts are zero. A grader must still check support, authorization and scope. A simulation cannot establish how many times a user actually had to repeat a correction.

## Try background comparisons separately

`pending` lists unprocessed IDs. `prepare ID` returns one note, up to four earlier candidates and a revision digest. The separate worker can use the [comparison schema and prompt](evidence/compare.py). No provider worker is built into the server. This offline example demonstrates a reviewed exception using the synthetic notes above.

```sh
lab_search prepare 2 > "$trial/input.json"
.runtime/bin/python - "$trial/input.json" <<'PY' | lab_search apply
import json, sys
p = json.load(open(sys.argv[1]))
assert p["prior"] == [1]
p.pop("data")
p.update(draft=None, comparisons={"A": {
    "relation": "exception",
    "old": "amber for all gallery lights",
    "new": "Only the west gallery now uses violet"
}})
print(json.dumps(p))
PY
lab_models source 2 --related
```

The lab checks chronology, input revisions and literal quotations with normalized whitespace. That validates a reference, never an interpretation. A comparison can influence search only when explicitly enabled, for example `orient --linked`. Related passages show source text at the original offsets and retain context around the quoted words. Repeated ambiguous quotes are skipped. Earlier and later filings may describe events in a different order. No inferred claim replaces an original note.

`recall 'gallery lights' --strategy changes` keeps the first three dated matches. Two additional slots can point to later notes about an update or an exception. A tentative update can lead to one further note. An exception ends that path. Both steps need an eligible comparison and either similar openings or a shared version phrase. The `related_to` field names the starting match, which can be two links away. Unused slots go to the next direct matches. A replay without comparisons therefore gives five dated results. All five share the original text budget, so inspect clipped sources before drawing conclusions.

## Verify

```sh
.runtime/bin/python -B -m unittest discover -s tests -v
.runtime/bin/python -B verify_journal.py
```

Unit tests use synthetic data, two local MCP sessions and deterministic model doubles. The second command also needs Go and Docker. It creates a temporary loopback Rill server and in-memory SurrealDB, checks real CLI output including a correction, scope change, duplicate and deletion, and removes the instance. Neither command sends notes to model providers.
