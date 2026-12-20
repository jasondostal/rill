# Explore Rill's memory

Start with a question in **Search**, a name in **Graph**, or a claim in **Dreams**. On a phone, the menu in the upper left opens navigation. The project selector applies across these screens. Choose **All projects** to follow connections across the archive.

## Why did this come back?

Run an automatic search and open **How Rill searched**. Counts show candidates before duplicates are combined. A route that failed appears separately from a working route that found zero matches.

Expand **Why this result?** on an original to see its ranks and the route behind a graph or review match. The fusion score expresses relative rank. It cannot tell you the probability that a claim is true. Open a reviewed finding's evidence to compare the wording and follow **Inspect in Dreams** or **See in Graph**.

Open any memory to start in the other direction. **Graph** shows direct mentions, stored links and reviewed relationships that cite this original. **Expand to full graph** keeps the selected node. **Trace in Dreams** distinguishes a quotation from background context and reports whether the current revision has been reviewed, is waiting, or stays local. A note with no links or published findings can still be useful in search.

## Follow a relationship

1. Open **Graph** and press `/` or tap the search box. Look up a name or alias. **Neighbors** starts on a well-connected node. Use the arrows below the map to page through large neighborhoods.
2. Select a node to make it the center. Select the line or verb to see the subject, direction, object and evidence. A count after a verb indicates more relationships with the same neighbor. The inspector lists them individually.
3. Use **Whole graph** for the overall shape or **List** for keyboard navigation. Pan by dragging the background. Pinch, use the zoom buttons or hold Ctrl or Command while scrolling. The center zoom control resets the map.
4. Use **Find a path** to select a destination. Rill follows the fewest visible links in either direction. Inspect each step to check the actual direction and sources. A path alone establishes neither causality nor permission.

Solid lines are stored relationships. Dashed lines are projections of published findings. An amber dashed line flags a disagreement. **Saved** and **Dreams** isolate the two layers. **Filters** can limit the map to a particular relationship or links touching one type of node. **Include history** adds closed relationships and earlier accounts.

The dashboard counts current **Saved links** across all projects. An entity page also lists older links. Select a verb in its edge list to open the exact relationship in Graph, including its source when available. The entity card is built when you open the page. It can omit dormant projects and older notes to keep the summary short.

Names and aliases are matched after normalizing case, spacing and Unicode. Only a single exact match attaches a phrase to a stored entity. In **Dreams**, choose **Both**, **One** or **Neither** to see which ends of a relationship match stored entities. Select the same filter again to clear it. Use **Neither** to inspect disconnected phrases. Dates and preferences can be useful even without a named entity.

Unmatched phrases use separate nodes within their own project. The graph never changes stored identities or writes back an inferred relationship. Unsourced links are global. Forgotten sources and withdrawn interpretations are excluded.

## What did dreaming do?

**Dreams** opens on current published findings. Filter for changes, preferences, decisions, conflicts or earlier accounts. Sort by publication time or by the date of the evidence. A late review can describe something that happened much earlier.

- Open a finding to compare supporting, earlier, exceptional or contrary evidence. Automatic findings show quotations. A curated briefing can cite originals without quoting them.
- Open **Inspect review** for its inputs, model, reported cost and disposition. Inputs include revisions used as context even when the model did not cite them. Rejected proposals count toward the totals without becoming published claims.
- Open **Background review** for coverage, spending limits, failures and retry times. These totals cover all projects and count automatic reviews. Curated briefings are separate. Local-only notes remain searchable. Opening the explorer never requests generative inference.
- Administrators can hide a review after confirmation and restore it in **Hidden** while evidence remains current. The action affects the whole review and can suppress dependent summaries. Originals remain intact. A changed source can invalidate the entire review, including claims that did not cite that particular source.

This is a view of what Rill can use now. It omits stale drafts, retired wording and invalidated pages. See [background review](background-review.md) for policy, revisions and recovery.

## Data and tests

`GET /api/graph` returns the recorded nodes, links, source references and dates without note bodies. `GET /api/dreams/activity` returns published reviews, handoffs, curated briefings and their surviving findings. The optional `source` parameter adds a coverage explanation for that revision. The client filters the returned entries by source. Both routes require read access, return `Cache-Control: no-store` and use the same evidence checks as the rest of Rill. Administrative review actions additionally require admin access.

Run the standalone checks from `frontend` with Node 22 and Chromium.

```sh
npm ci
npx playwright install chromium
npm run test:explorer
```

These tests run the built app on loopback with synthetic API responses. To repeat the browser checks in WebKit, install it with `npx playwright install webkit` and run `npx playwright test --config=playwright.explorer.config.ts --browser=webkit` without a Chromium executable override. The packaged-server check in `deploy/pilot/test-clients.py` also exercises the embedded app against a disposable database. Neither suite needs a model key.
