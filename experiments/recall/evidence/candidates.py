"""Expand promising sources once and select a bounded reranking pool."""

import math
import re

import numpy as np

from .compare import Link
from .index import Index, order
from .support import subjects
from .terms import terms, tokens, versions
from .titles import literal


def adjacent(index: Index, seed: int):
    """Find other notes that use distinctive phrases found in a strong hit."""
    pos = index.position
    origin = index.topics[pos[seed]]

    def overlap(other):
        shared = (index.idf[t] for t in origin & other if isinstance(t, tuple))
        return min(
            1.0,
            math.fsum(sorted(shared, reverse=True)[:3])
            / (1.6 * math.log(len(pos) + 1)),
        )

    sim = index.head @ index.head[pos[seed]]
    phrase = np.asarray([overlap(other) for other in index.topics])
    weight = (phrase + np.maximum(sim, 0)) / 2
    weight[pos[seed]] = 0
    return [
        (index.ids[j], float(weight[j])) for j in order(weight, 3) if weight[j] >= 0.34
    ]


def related(index, link: Link):
    """A link is only a candidate. Downstream use still requires source evidence."""
    a, b = link.older, link.newer
    if (
        a not in index.position
        or b not in index.position
        or index.position[a] >= index.position[b]
    ):
        return False
    sim = index.head[index.position[a]] @ index.head[index.position[b]]

    def titles(i):
        return set(
            re.findall(
                r"\b[a-z][\w-]+\s+\d+(?:\.\d+)+\b", index.notes[i].lead.casefold()
            )
        )

    return sim >= 0.45 or bool(titles(a) & titles(b))


def trace_changes(index, ranked, via, links):
    """Keep three direct matches. Suggest up to two later, visible sources.

    An exception can be worth reading but does not carry the original scope
    forward. Never follow a chain through it or describe a link as a fact.
    """
    starts = ranked[:3]
    outgoing = {}
    for e in links:
        if e.relation in {"updates", "exception"} and related(index, e):
            outgoing.setdefault(e.older, []).append(e)
    suggestions = {}
    for seed in starts:
        direct = outgoing.get(seed, ())
        later = {e.newer: "possible later evidence" for e in direct}
        for e in direct:
            if e.relation == "updates":
                for second in outgoing.get(e.newer, ()):
                    later.setdefault(
                        second.newer, "possible later evidence (two links)"
                    )
        for item in sorted(later, key=index.position.get, reverse=True):
            if item not in starts:
                suggestions.setdefault(item, (later[item], seed))
                if len(suggestions) == 2:
                    break
        if len(suggestions) == 2:
            break
    return list(dict.fromkeys([*starts, *suggestions, *ranked])), via | suggestions


def product_versions(text):
    return {
        (name, version)
        for name, version in re.findall(
            r"\b([a-z][\w-]+)\s+(\d+(?:\.\d+)+)\b", text.casefold()
        )
        if name
        not in {
            "build",
            "release",
            "version",
            "from",
            "to",
            "on",
            "is",
            "and",
            "the",
            "for",
        }
    }


def include_version(index, query, ranked, via):
    """Give the most recent filing about an explicit product version one slot.

    The two best matches are protected. A release can have many older build
    reports that fit a status question better than the final update does.
    This is a retrieval clue, never an assertion that the latest was correct.
    """

    targets = product_versions(query)
    if not targets or len(ranked) < 3:
        return ranked, via
    leading = ranked[:2]
    anchors = [(i, targets & product_versions(index.notes[i].lead)) for i in leading]
    for key in reversed(index.ids):
        doc = index.notes[key]
        terms = product_versions(doc.lead)
        for seed, overlap in anchors:
            scope = index.notes[seed].project
            if not overlap & terms or (doc.project and scope and doc.project != scope):
                continue
            if key in leading:
                return ranked, via
            why = via | {key: ("same version, latest filing", seed)}
            return leading + [key] + [i for i in ranked[2:] if i != key], why
    return ranked, via


_SPECIFIC = re.compile(
    r"\b(why|when|how|earlier|first|original(?:ly)?|previous(?:ly)?|before|"
    r"introduced|added|initial(?:ly)?)\b|\b(?:what|which|where)\s+(?:did|was|were)\b|"
    r"\d\s+\(\d+\)",
    re.IGNORECASE,
)


def focus_version(index, query, ranked, via, scores):
    """Use the subject of a versioned question to balance relevance and date.

    A feature question can be answered in the first filing. A more recent
    note may only describe a different feature or an announcement poster.
    """
    if not ranked or len(targets := product_versions(query)) != 1:
        return ranked, via
    scope = index.notes[ranked[0]].project

    def matches(i):
        n = index.notes[i]
        if scope and n.project and scope != n.project:
            return False
        return bool(targets & product_versions(n.lead))

    same = [i for i in scores if matches(i)]
    if not same:
        return ranked, via
    if _SPECIFIC.search(query):
        choice = max(same, key=scores.get)
        reason = "same version, specific question"
    else:
        # Only raise the latest filing when it already earned a slot and
        # retains a distinctive part of the question if other hits do.
        choice = next(i for i in reversed(index.ids) if matches(i))
        if choice not in ranked[:3] or choice not in scores:
            return ranked, via
        words = {w for w in tokens(query) if len(w) >= 4}
        for name, version in targets:
            words.difference_update((name, version))
        topics = {i: index.topics[index.position[i]] for i in same}
        words -= set.intersection(*topics.values())
        specific = {i for i in ranked[:3] if i in topics and words & topics[i]}
        if specific and choice not in specific:
            return ranked, via
        reason = "same version, latest filing"

    if scores[choice] < 0 or choice == ranked[0]:
        return ranked, via
    return [choice] + [i for i in ranked if i != choice], via | {choice: (reason, None)}


def select(index, direct, links=(), *, neighbors=adjacent):
    seeds = direct[:2]
    base = {i: 1 / (4 + j) for j, i in enumerate(direct[:32])}
    bonus = {}
    via = {}

    def offer(i, points, route, seed):
        if i not in seeds and points > bonus.get(i, 0):
            bonus[i] = points
            via[i] = (route, seed)

    for j, i in enumerate(seeds):
        for t, w in neighbors(index, i):
            offer(t, 0.19 * w / (1 + 0.25 * j), "shared context", i)
        for e in links:
            if e.older == i and related(index, e):
                weight = (
                    0.23 if e.relation in {"updates", "exception", "conflict"} else 0.14
                )
                offer(e.newer, weight / (1 + 0.10 * j), "later evidence", i)
    pool = sorted(
        index.ids, key=lambda i: base.get(i, 0) + bonus.get(i, 0), reverse=True
    )
    return list(dict.fromkeys(seeds + pool)), via


def later_candidate(index, task, direct, pool, shown, *, neighbors=adjacent):
    """Find one omitted later note about a distinctive term in the task.

    A correction can share details with a strong match yet miss the five
    briefing slots. Require independent query relevance and avoid inferring
    that a later filing necessarily superseded the earlier one.
    """
    distinctive = {
        w for w in tokens(task) if len(w) >= 4 and index.idf.get(w, 0) > math.log(5)
    }
    if not distinctive:
        return None
    eligible = set(direct[:10]) - set(shown)
    offers = []
    for pos, seed in enumerate(pool[:3]):
        shared = distinctive & index.topics[index.position[seed]]
        if not shared:
            continue
        # The third source can itself be a neighbor. Only consider its
        # closest match to limit the effect of indirect associations.
        depth = 2 if pos < 2 else 1
        for target, score in neighbors(index, seed)[:depth]:
            if target not in eligible or index.position[target] <= index.position[seed]:
                continue
            old, new = index.notes[seed].project, index.notes[target].project
            if old and new and old != new:
                continue
            if shared & index.topics[index.position[target]]:
                offers.append((score, target, seed))
    if not offers:
        return None
    _, target, seed = max(offers)
    return target, seed


def cover_missing(index, task, scores, ids, via, *, unscoped=False):
    """Reserve one slot for another part of a request in the same context."""
    if len(ids) < 5:
        return ids, via
    scopes = {index.notes[i].project for i in ids[:2]} - {""}
    hints = set()
    if unscoped and not scopes:
        # Repeat a subject or a pair of words shared with a leading result.
        # This suggests another source, never a change to its filing label.
        pairs = {pair for pair in terms(task) if isinstance(pair, tuple)}
        hints = subjects(index, task) | (
            pairs
            & (
                index.topics[index.position[ids[0]]]
                | index.topics[index.position[ids[1]]]
            )
        )
    if not scopes and not hints:
        return ids, via
    missing = {w for w in tokens(task) if len(w) >= 4 and w in index.idf}
    for i in ids[:4]:
        missing -= index.topics[index.position[i]]
    if not missing:
        return ids, via
    candidates = {}
    for j in order(scores, 16):
        i = index.ids[j]
        shared = missing & index.topics[j]
        project = index.notes[i].project
        if shared and (project in scopes or (not project and hints & index.topics[j])):
            candidates[i] = scores[j] + math.fsum(index.idf[t] for t in shared) / 20
    if not candidates:
        return ids, via
    pick = max(candidates, key=candidates.get)
    return ids[:4] + [pick] + [i for i in ids[4:] if i != pick], via | {
        pick: ("additional task term", None)
    }


def rerank_pool(index, query, scores, k):
    """Search deeper when multiple release notes can share a version number."""
    direct = [index.ids[j] for j in order(scores, 32)]
    if k > 8 or versions(query):
        return direct[:24]
    ids, via = select(index, direct)
    ids, _ = cover_missing(index, query, scores, ids, via)
    # Keep a mix of complementary evidence and high direct relevance.
    return list(dict.fromkeys(ids[:5] + direct))[:8]


def keep_direct(index, task, features, direct, shown, via):
    """Rescue one strong direct result crowded out by related material."""
    if len(shown) != 5:
        return shown, via
    leaders = {}
    for signal in ("cos", "head", "overlap", "bm"):
        values = features[signal]
        for j in order(values, 2):
            i = index.ids[j]
            if values[j] > 0:
                leaders[i] = leaders.get(i, 0) + 1

    pick = next(
        (i for i in direct[:10] if i not in shown and leaders.get(i, 0) >= 2), None
    )
    if pick is None and direct[2] not in shown and direct[2] in leaders:
        pick = direct[2]
    if pick is None:
        return shown, via

    # Prefer keeping direct top-five matches, then more recent context.
    replaceable = [
        i
        for i in shown[2:]
        if i not in direct[:3] and "version" not in via.get(i, ("",))[0]
    ]
    if not replaceable:
        return shown, via
    drop = min(replaceable, key=lambda i: (i in direct[:5], index.position[i]))
    selected = [i if i != drop else pick for i in shown]
    uncovered = set(tokens(task)) & index.topics[index.position[drop]]
    for i in selected:
        uncovered -= index.topics[index.position[i]]
    if len(uncovered) >= 2:
        return shown, via
    return selected, via | {pick: ("strong direct match", None)}


def additional_matches(index, features, direct, shown, count):
    """Give the reader at most a few leads that several rankings favor."""
    votes = {}
    for name in ("raw", "bm", "cos", "head", "overlap"):
        values = features[name]
        for j in order(values, 7):
            if values[j] > 0:
                i = index.ids[j]
                votes[i] = votes.get(i, 0) + 1

    def supported(i):
        j = index.position[i]
        return (
            features["bm"][j] > 0
            or features["overlap"][j] > 0
            or max(features["cos"][j], features["head"][j]) >= 0.45
        )

    candidates = [
        i for i in direct if i not in shown and votes.get(i, 0) >= 2 and supported(i)
    ]
    return sorted(candidates, key=votes.get, reverse=True)[:count]


def on_topic(index, task, shown, extra):
    """Check optional previews against a recurring subject. Keep the primary notes."""
    if not extra:
        return extra
    names = subjects(index, task, include_filed=True) | {
        n.name.casefold() for n in index.names if re.search(literal(n.name), task, re.I)
    }
    # A working name can contain one of the recurring opening words.
    full = {s for s in names if not any(s != t and s in t.split() for t in names)}
    if len(full) != 1:
        return extra
    label = re.compile(literal(next(iter(full))), re.I)
    matches = {
        i
        for i in shown + extra
        if label.search(index.notes[i].body) or label.search(index.notes[i].project)
    }
    anchors = matches.intersection(shown)
    if len(matches) < 2 or not anchors:
        return extra

    def close(i):
        a = index.position[i]
        for seed in anchors:
            b = index.position[seed]
            if (
                max(index.head[a] @ index.head[b], index.body[a] @ index.body[b])
                >= 0.42
            ):
                return True
            common = index.topics[a] & index.topics[b]
            if any(
                isinstance(x, tuple) and index.idf[x] > math.log(50) for x in common
            ):
                return True
        return False

    return [i for i in extra if i in matches or close(i)]


def cover_question(index, query, direct, ranked, via):
    """On a compound question let a strong direct hit supply an omitted part."""
    if (
        len(ranked) < 4
        or versions(query)
        or not re.search(
            r"[?.!]\s+\w|\b(?:and|but|versus|plus|also|as well as)\b", query, re.I
        )
        or any(i in via for i in ranked[:3])
    ):
        return ranked, via

    def topic(i):
        return index.topics[index.position[i]]

    covered = topic(ranked[0]) | topic(ranked[1])
    missing = {w for w in tokens(query) if len(w) >= 3 and not w.isdigit()} - covered
    if len(missing) < 2 or topic(ranked[2]) & missing:
        return ranked, via
    # Keep the first two and only reconsider candidates already on the
    # first page. The added evidence must share a phrase with a leader.
    for i in direct[:3]:
        if (
            i in ranked[3:5]
            and len(topic(i) & missing) >= 2
            and any(isinstance(t, tuple) for t in topic(i) & covered)
        ):
            return list(dict.fromkeys(ranked[:2] + [i] + ranked)), via | {
                i: ("additional part of question", None)
            }
    return ranked, via
