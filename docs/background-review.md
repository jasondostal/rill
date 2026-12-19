# Background review and session context

A writer saves a single note. The original becomes searchable immediately. The optional background worker compares eligible notes with earlier evidence and proposes short claims with citations. An agent can inspect a claim, follow the relationship and read the original wording. Reading and writing work with the worker disabled.

## Choose the right view

| Call | What it should answer |
| --- | --- |
| `orient()` | Who am I working with, how do we work together, and what general reminders are due? |
| `orient(project="museum")` | What are we trying to accomplish, what is on hold, and what changed? |
| `orient(task="Can we print the program?")` | Which evidence bears on this question? |
| `recall(query="program approval", explain=true)` | Which original accounts and interpretations match, and how did they get here? |
| `recall(query="exact wording", strategy="literal")` | Which visible originals contain this text? |

A blank session includes the configured owner if known, a reviewed introduction if available, current rules, general reminders that have reached their due date and any explicitly enabled recent project names. It leaves the agenda open. An undated commitment stays in the open list. A pin is a bookmark. Use a project briefing to see its ongoing work. Task searches can cross projects unless a project is supplied.

Omit `task` until the user has described work or asked a question. Some clients repeat the opening request in that field. Rill treats simple standalone requests such as “Can you orient?” and “Starting a new session” as a start, keeping any explicit project. Adding a subject such as “Can you orient me on the launch?” requests evidence. Use `recall` to search for the wording of a startup request.

A familiar name can make unrelated notes score well. For example, a museum newsletter is poor evidence for the date of a museum costume parade. When a project or recurring name dominates a search, the local ranker checks the remaining details in sources about that subject. It looks for shared words in a single note and can use the local embeddings to recognize a paraphrase. If only the name matches, Rill withholds the passages and related interpretations from the task briefing. Direct entity lookups can still follow a verified link. A search may miss a useful analogy, so try the original wording or a broader question.

When answering a direct question, the briefing can return just one source. The local model scores the main passages and optional previews together. Rill omits weak alternatives and preserves explicit links, such as an original design and the record of a name change. For a conditional question, it checks which cited passages mention the condition. Two excerpts from different originals cannot combine to satisfy that check.

When a single report cites only the first original, the task briefing can omit the summary. It does this if the summary would repeat at least half the length of the original. Changes, exceptions, possible updates, historical labels and open commitments retain their context. Explicit recall still includes matching interpretations. A passage can cover several subjects, so a detailed question needs support in the interpretation itself.

For an explicit version lookup, a later announcement about a different numbered release of the same product can remain in search without displacing the requested release. The check applies to release reports. It preserves explicit corrections, holds and questions about permission. Dates, names and version labels can be incomplete. Confirm important choices against the original.

Explicit search keeps additional leads. A `caution` can flag weak matches or a possible change since a review. Absence of that warning is no guarantee of relevance. Keyword and literal lookups remain direct searches. Interpretations are separate from originals. In particular, a plan or an old permission cannot grant authority to act.

## Limit retrieval on a mixed archive

An operator can mount a private JSON file read-only and set `RILL_RETRIEVAL_FILTER_FILE` to its path. For example, `["private studio", "hr"]` excludes those whole terms, ignoring ASCII case. A phrase also matches joined words or separators such as a dot, hyphen or underscore. Use 1 to 128 literal entries of up to 100 ASCII letters, digits and internal spaces each. Restart after changes. An unreadable or malformed configured file prevents startup. Leaving the variable unset preserves the full view.

The service tests projects and record contents, including the original capture and its project, before ranking, limiting results or warming the local model. A direct ID, graph link, document lookup or explicit project cannot restore an excluded note. An edit or new capture containing an excluded term is rejected. Existing originals remain in the database. Remote embeddings are disabled. Background inference also requires the independent review policy below. Passing the retrieval filter grants no permission to send data.

The entity browser requires a visible mention. Relationships require a visible source and endpoints. Entity popularity and dates reflect the full archive. Graph editing, combined cards, hand notes and version histories require a full view. Visible memories and documents remain editable. A locally approved digest may describe a global routing rule without including its original wording. When a matching rule has no current digest, the briefing directs the agent to the owner. Review any pre-existing published introductions and digests before enabling the filter.

This is a search aid for an existing archive. It can miss unmarked material, confuse two meanings of a term, or leave indirect hints such as aliases. Use separate databases and credentials for different trust boundaries. Keep sensitive or uncertain material off external providers even when search returns it.

## Prepare an introduction locally

This works without a model key. Use `rill memories --json` to find active records. Select a small set of originals for the same scope. Explicit selection can include structured records from before single-field capture. Treat the resulting packet and any draft as private.

```sh
umask 077
work=$(mktemp -d)
rill dream prepare --source "$identity" --source "$rule" > "$work/packet.json"
```

Use the packet's run ID and exact source IDs. Write a draft as described in the [capture guide](freeform-capture.md#prepare-and-review-a-dream). A general `report` in `identity` or `working_relationship` becomes part of the introduction. A selected `rule_digest` is a short report of the cited rules, with a maximum of 512 characters per finding. Cite only rules for that section and preserve their limits. Unselected rules keep their original headlines. A stale input invalidates the whole selection and restores the original headlines.

```sh
rill dream submit "$run_id" < "$work/draft.json"
rill dream inspect "$run_id" --evidence
rill dream publish "$run_id"
rill orient
```

Publication requires an administrator. The selection replaces the previous operator publication for that scope. Keep the previous run ID to restore it if still current. An empty draft with current inputs can replace an obsolete publication. The automatic worker has no permission to edit this profile or rewrite a rule.

## Enable review in stages

Without `RILL_DREAM_POLICY_FILE`, the server performs no automatic review. Start with an isolated database, no model key and `RILL_DREAM_PAUSED=1`. Use a private file readable by the service. The following policy allows display of one project name, with **zero** records authorized for outbound processing.

```json
{
  "daily_cents": 10,
  "lifetime_cents": 50,
  "exclude": "restricted|confidential|internal use",
  "approved_sha256": [],
  "show_projects": ["museum"]
}
```

The numbers are example spending limits in US cents. Supply exclusions specific to your installation. A regular expression cannot reliably classify private material. Keep mixed or uncertain sources local. Keep keys, policies, packets and personal patterns outside the repository and image.

1. Inspect an individual source locally with `rill dream fingerprint "$memory_id"`. It prints the text, outcome, project, revision and digest. This read grants no permissions. To authorize that exact record, add its digest to `approved_sha256` in the private policy. An edit or project move invalidates it.
2. Mount the file read-only in the application container. Set `RILL_DREAM_POLICY_FILE` to the path **inside** the container. With the worker paused, restart only the application. Check `rill dream status --json` against the expected count. This mode still serves previously reviewed material allowed by the current policy.
3. To allow inference, supply a separate read-only file containing the OpenRouter key, set `RILL_DREAM_KEY_FILE` to its path and remove `RILL_DREAM_PAUSED`. Restart the application, then check the state and charge. A policy file disables external embeddings in the free-form server. The optional local ranker needs no provider key.
4. The service reads files at startup. Recreate only the application after changing a policy or replacing a mounted file. With Compose on a running database, use `docker compose up -d --force-recreate --no-deps rill`. Check the effective configuration before allowing any new material.

### Optional future captures

For a dedicated personal channel, an operator can additionally configure all three of `personal_senders` (authenticated `auth_token:` record IDs), `since` (RFC 3339 UTC) and `personal` (exact project names mapped to case-insensitive Go regular expressions). An empty project name addresses unscoped captures. The sender ID is a database identifier. Never put a bearer credential in the policy.

All three checks must match a new unedited free-form note with no outcome. The positive expression must match the entire note, including any final newline. A single matching line cannot authorize surrounding content. Test ordinary captures and mixed-topic examples while paused. Keep the expressions specific. A wildcard such as `.*` can defeat the purpose of a full match. A file label, author name or model header alone cannot authorize a note. Use exact revision approvals for an archive, a shared channel or text that needs human review. Do not enable automatic routing for sources that might mix sensitive data with allowed topics.

An optional `personal_exclude` expression can hold a new capture for individual review even if it matches a personal topic. For example, `"personal_exclude": "tentative|awaiting review"` reserves these notes for an exact revision decision. The global `exclude` expression and built-in checks apply even to approved digests. Rules, inactive or unavailable notes, overlong input, common credentials and suspect text are withheld. An exclusion can also prevent a derived statement from being published. The same checks apply to prior evidence in comparison packets. Displaying a project name and authorizing outbound inference are independent settings.

## What the worker does

- Capture records original wording and transport provenance. A background scan compares current revisions with stored review inputs. It runs on startup, after writes and periodically, so a restart can recover missed work.
- A batch contains up to six new records and six relevant prior originals from the same scope. A second pass can prepare a handoff from a bounded window of up to 36 originals when a scope has at least three eligible records. Windows are limited by text size. A recent handoff need not cover every earlier decision.
- Each proposal names the subject, predicate and object, its scope and salience, and the roles of numbered passages. The server attaches the original passage text. It checks membership, quantities, duplicates and citation roles. Another model call checks support for the statement and the relationship separately. The same model performs both calls and can make correlated errors.
- A correction can retire an earlier interpretation while retaining the original. An exception can coexist with a general preference. An unresolved conflict remains visible with contrary evidence. A later retelling is insufficient to resolve a conflict. Each relationship stays tied to its review. Hand-entered graph edges retain their provenance.
- Reads check input revisions and visibility again. A project handoff expires when its eligible window changes. Recent unreviewed evidence can precede older interpretations. A task briefing checks leading direct matches for later changes on the same subject, including local-only notes. It can show these originals above the earlier interpretation. Recall links them through `newer_evidence` and `possible_update`. These are hints based on dates, topic and wording. A later note can be unrelated, and a differently worded correction can be missed. Compare the sources before acting. The comparison happens locally and cannot authorize a provider call.

The provider receives numbered passages, recording dates and applicable state, plus draft statements and eligible earlier claims for verification. Database identifiers, authentication metadata and the rest of the journal are excluded from the packet. Text itself can contain identifying information. An operator must consider that before granting access.

The configured route is `deepseek/deepseek-v4.1-flash-1214` via OpenRouter, limited to `deepinfra/fp8` with data collection denied, zero data retention required, no fallbacks and price ceilings. See [the provider request](../internal/dream/provider.go) and [OpenRouter routing options](https://openrouter.ai/docs/guides/routing/provider-selection). A missing or unavailable route leaves new evidence in the journal. A remote request already sent cannot be recalled by editing or hiding the note.

## Check, pause and recover

| Operation | CLI | HTTP |
| --- | --- | --- |
| Check progress and limits | `rill dream status --json` | `GET /api/dreams/status` |
| Inspect active or withdrawn reviews | `rill dream reviews --project museum` | `GET /api/dreams/reviews?project=museum` |
| Withdraw a review | `rill dream hide "$review_id"` | `POST /api/dreams/{id}/visibility` with `{"hidden":true}` |
| Restore a current review | `rill dream restore "$review_id"` | Same route with `{"hidden":false}` |
| Clear malformed reply holds | `rill dream retry` | `POST /api/dreams/retry` with `{}` |

Status requires read access. The other operations in the table require read and admin access. The web Orient page shows status and lets administrators inspect evidence and withdraw or restore reviews. Withdrawing a primary review can suppress dependent interpretations. Direct lookup of an original remains possible. Forgetting hides the original and invalidates dependent reviews. Original events and prior review receipts still exist in storage and backups.

`current_sources` counts current non-rule records. `local_only` counts those outside the current inference policy. `reviewed` measures coverage, including reviewed notes with no supported finding. It does not measure accuracy. Check pending records, last publication, conflicts, rejected claims, withdrawals and deferred batches. A blocked worker leaves capture and direct search available.

The meter reserves the maximum expected charge before each request. A timeout, a crash or an unverifiable bill retains the reservation. JSON expenditure fields use integer microdollars. The daily limit resets at UTC midnight. The optional cumulative limit persists across restarts. A retry cannot clear the spending ledger or a provider cooldown. Pause the worker before investigating repeated failures. Remove the policy and recreate the application to disable the automatic view as well. Keep the database, event history and spending records when rolling the application back.
