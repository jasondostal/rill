"""Rank sources, without returning generated claims as evidence."""

import re
from collections import deque
from dataclasses import dataclass

from .candidates import (
    adjacent,
    cover_question,
    focus_version,
    include_version,
    related,
    rerank_pool,
    trace_changes,
)
from .history import milestones
from .index import order, plausible
from .passages import detail
from .terms import lexical
from .titles import exact_build, former_subject, named_release, origin_sources
from .preferences import preference_order
from .revisions import prioritize_change


# Ordinary task briefings can show complete primary notes. Limit a large
# pasted log, and give additional leads a short preview with a source ID.
TASK_CHARS = 20_000
TASK_HITS = 8
PRIMARY = 5
PREVIEW = 600


@dataclass(frozen=True)
class Result:
    id: int
    recorded: str
    excerpt: str
    via: str
    related_to: int | None = None
    start: int | None = None


def literal_matches(filings, query, k, budget):
    """Scan the raw visible filings. Center each excerpt on a verbatim match."""
    if not 1 <= k <= 12 or not isinstance(budget, int) or budget < 120 * k:
        raise ValueError("expected 1 to 12 notes and at least 120 characters per note")
    pattern = re.compile(re.escape(query), re.IGNORECASE)
    found = deque(maxlen=k)
    for n in filings:
        if match := pattern.search(n.body):
            found.append((n, match.start()))
    if not found:
        return {}, []
    size = budget // len(found)
    if size < len(query):
        raise ValueError(
            "increase the budget or reduce the result count to fit the matching text"
        )
    hits = []
    for n, at in reversed(found):
        start = max(0, min(at - (size - len(query)) // 2, len(n.body) - size))
        hits.append(
            Result(
                n.id, n.recorded, n.body[start : start + size], "literal", start=start
            )
        )
    return {n.id: n for n, _ in found}, hits


def ranks(index, features, links=(), cues=False, nearby=True):
    """Take at most one hop. A boosted record never votes for another."""
    z = features["raw"].copy()
    why = {}
    if cues:
        for i in index.cue_ids:
            j = index.position[i]
            hint = features["cue"][j]
            if hint > z[j]:
                why[i] = ("search hint", None)
            z[j] = 0.58 * z[j] + 0.42 * hint
    votes = z.copy()
    for j, p in enumerate(order(z, 3)):
        seed = index.ids[p]
        prior = 1 / (1 + 0.25 * j)

        def nominate(target, value, route):
            slot = index.position[target]
            if value > votes[slot]:
                votes[slot] = value
                why[target] = (route, seed)

        if nearby:
            for t, w in adjacent(index, seed):
                nominate(
                    t,
                    0.6 * z[index.position[t]] + 0.4 * z[p] + 0.22 * prior * w,
                    "shared context",
                )
        for edge in links:
            if edge.older != seed or not related(index, edge):
                continue
            factor = 0.65 if edge.relation in {"supports", "alias"} else 1
            nominate(
                edge.newer,
                0.4 * z[index.position[edge.newer]]
                + 0.6 * z[p]
                + 0.18 * prior * factor,
                "later evidence",
            )
    return [index.ids[p] for p in order(votes)], why


def clip(source, limit, *, briefing=False):
    if len(source) <= limit:
        return source
    if briefing:
        at = limit - 1
        for j in range(at, limit * 7 // 10, -1):
            if source[j].isspace():
                at = j
                break
        return source[:at] + "…"
    prefix = source[: limit - 1]
    end = prefix.rfind(" ")
    return (prefix[:end] if end >= limit * 0.7 else prefix) + "…"


def pack(index, ids, why, k=3, budget=2600, *, focus=None, briefing=False):
    """Max-min allocation of space. Short notes give unused room to longer notes."""
    if not 1 <= k <= 12 or not isinstance(budget, int) or budget < 120 * k:
        raise ValueError("expected 1 to 12 notes and at least 120 characters per note")
    ids = ids[:k]
    lengths = {i: len(index.notes[i].body) for i in ids}
    if briefing:
        for i in ids[PRIMARY:]:
            lengths[i] = min(lengths[i], PREVIEW)
    # When space is tight, give the strongest three results a larger
    # share. Short notes donate their unused space up to the preview cap.
    weighted = briefing and len(ids) >= PRIMARY and budget >= 120 * (len(ids) + 2)
    units = {i: (3 if j < 3 else 2) if weighted else 1 for j, i in enumerate(ids)}
    left, remaining = budget, sum(units.values())
    caps = {}
    for i in sorted(ids, key=lambda i: lengths[i] / units[i]):
        caps[i] = min(lengths[i], left * units[i] // remaining)
        left -= caps[i]
        remaining -= units[i]
    if focus is not None:
        parts = [detail(index.notes[i], focus, caps[i]) for i in ids]
        return [
            Result(p.id, p.recorded, p.text, "detail", start=p.start) for p in parts
        ]
    return [
        Result(
            i,
            index.notes[i].recorded,
            clip(index.notes[i].body, caps[i], briefing=briefing),
            *why.get(i, ("direct", None)),
        )
        for i in ids
    ]


def dated_order(index, query, direct, scores):
    ids = index.by_time(query, scores)
    ids, why = include_version(index, query, ids, {})
    ids, why = focus_version(index, query, ids, why, scores)
    ids, why = prioritize_change(index, query, direct, ids, why, scores)
    return preference_order(index, query, ids, why, scores)


def recall(index, query, links=(), *, strategy="nearby", k=3, budget=2600):
    hits, _, _ = scored_recall(index, query, links, strategy=strategy, k=k, budget=budget)
    return hits


def scored_recall(index, query, links=(), *, strategy, k, budget):
    """Expose the same model pass to the reader's relevance check."""
    query = query.strip()
    f, best = None, None
    if not 1 <= len(query) <= 2000:
        raise ValueError("expected a question or task of 1 to 2000 characters")
    if not index.ids:
        return [], None, None
    why = {}
    if strategy in {"text", "detail"} or index.model is None:
        ids = list(lexical(index.db, query))
    else:
        f = index.features(query)
        if not plausible(index, query, f):
            return [], f, None
        if strategy in {"dated", "changes"}:
            direct = [index.ids[j] for j in order(f["raw"], 32)]
            ids = rerank_pool(index, query, f["raw"], direct)
            scores = index.cross(query, ids)
            best = max(scores.values(), default=None)
            ids, why = dated_order(index, query, direct, scores)
            ids, why = named_release(index, query, direct, ids, why, lookup=True)
            event = (
                milestones(index, query, direct, ids, why, lookup=True)
                if k >= 3
                else None
            )
            if event:
                ids, why = event
            elif k >= 3 and (origin := origin_sources(index, query)):
                witness, choices = origin
                ids = list(dict.fromkeys([witness, *choices, *ids]))
                # The design and naming source can both be outside the
                # reranking pool. Include their scores in the relevance check.
                missing = [i for i in (witness, *choices) if i not in scores]
                if missing and (best is None or best < 0):
                    scores.update(index.cross(query, missing))
                    best = max(scores.values())
                why[witness] = ("naming source", None)
                for target in choices:
                    if target != ids[0]:
                        why[target] = ("earlier design under prior name", witness)
            elif (
                k >= 3
                and ids
                and (naming := former_subject(index, query, require=ids[0]))
            ):
                witness, choices = naming
                if ids[0] in choices:
                    ids = list(dict.fromkeys([ids[0], witness, *choices, *ids]))
                    why[witness] = ("naming source", None)
            if k >= 3:
                ids, why = cover_question(index, query, direct, ids, why)
            build = exact_build(index, query, direct)
            if build is not None:
                ids = list(dict.fromkeys([build, *ids]))
                why[build] = ("exact build", None)
            if strategy == "changes":
                ids, why = trace_changes(index, ids, why, links)
            # A wider client window should show more leads without
            # replacing the ranking pool used for the first page.
            if k > len(ids):
                ids = list(dict.fromkeys([*ids, *direct]))
        elif strategy in {"nearby", "linked", "enriched", "raw"}:
            ids, why = ranks(
                index,
                f,
                links if strategy in {"linked", "enriched"} else (),
                cues=strategy == "enriched",
                nearby=strategy != "raw",
            )
        else:
            raise ValueError("unknown search strategy")
    why = {
        i: route for i, route in why.items() if route[1] is None or route[1] in ids[:k]
    }
    hits = pack(
        index, ids, why, k, budget, focus=query if strategy == "detail" else None
    )
    return hits, f, best
