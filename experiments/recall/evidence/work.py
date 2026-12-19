"""Short work briefings. Protect direct matches before adding other evidence."""

import re
from functools import cache

from .candidates import (
    adjacent,
    additional_matches,
    cover_missing,
    include_version,
    keep_direct,
    later_candidate,
    on_topic,
    select,
)
from .history import milestones
from .index import order, plausible
from .search import PRIMARY, TASK_CHARS, TASK_HITS, dated_order, pack
from .support import named_context, references_project, subjects, title_in_sources
from .terms import lexical, terms, tokens
from .titles import exact_build, add_naming, former_subject, named_release, origin_sources


def sufficient(index, task, features):
    """Avoid injecting weak matches. This gate never applies to explicit search.

    The numeric cutoffs are experimental with these CPU models. Relative
    rankings alone can be very high even on a completely unrelated question.
    """
    words = set(tokens(task))
    subject = references_project(task, index.projects) or bool(subjects(index, task))
    strong = any(len(topic & words) >= 4 for topic in index.topics)
    if not plausible(index, task, features) and not (subject and strong):
        return False
    similarity = max(features["cos"].max(), features["head"].max())
    if subject or strong or similarity >= 0.52 or named_context(index, task, features):
        return True
    if not any(len(w) >= 4 and w not in index.vocabulary for w in words):
        if len(words) <= 2 or similarity >= 0.40:
            return True

    # Plain notes need no project label. A shared name is useful evidence
    # for finding them even if it never appeared in a project field.
    top = [index.topics[j] & words for j in order(features["raw"], 5)]
    for title in re.findall(r"\b[A-Z][A-Za-z0-9]{2,}\b", task):
        if sum(title.lower() in group for group in top) >= 2:
            return True
    return features["raw"].max() >= 0.85 and sum(len(g) >= 2 for g in top) >= 2


_QUESTION = re.compile(
    r"^(?:who|what|when|where|which|how|why|can|are|is|do|does|did|will|has|have|should)\b|"
    r"\b(?:current|currently|latest|status)\b|\?",
    re.I,
)


def weak_question(index, task, features, ids, best):
    """A common topic can mask a missing name in an unscoped question.

    The scores are logits from the small local reranker, not probabilities.
    Automatic context can abstain. In a broad explicit search the
    result is a warning only, so the caller can check all the leads.
    """
    if best >= 0:
        return False
    # A verb in the question may be missing even when the leading note
    # names the actual subject. Conversely, scattered words from a title
    # are poor evidence, even if all of them exist in the vocabulary.
    title = title_in_sources(index, task, ids)
    # The quantized scorer varies with the candidate batch. Require
    # corroboration across a band of low scores for both search paths.
    weak = best <= -6
    if title is True and not weak:
        return False
    if weak:
        similarity = max(features["cos"].max(), features["head"].max())
        # A negative rerank and weak semantic similarity can mean a
        # shared project name hid the absence of the question's subject.
        # An exact phrase or a complete keyword match still deserves a look.
        wanted = set(tokens(task))
        if similarity < 0.55 and (similarity < 0.45 or len(wanted) >= 3) and (
            title is not True
            and not any(wanted <= set(tokens(index.notes[i].body)) for i in ids)
        ):
            return True
    if references_project(task, index.projects) or subjects(index, task):
        return False
    if title is False:
        return True
    # A question can include ordinary action words missing from the
    # notes, even when a phrase and the semantic match agree on its topic.
    if not weak and max(features["cos"].max(), features["head"].max()) >= 0.55:
        phrases = {term for term in terms(task) if isinstance(term, tuple)}
        if any(index.topics[index.position[i]] & phrases for i in ids[:3]):
            return False
    present = set().union(*(tokens(index.notes[i].body) for i in ids))
    # Pronouns beside an unfamiliar verb give little evidence of a name.
    missing = {
        w
        for w in tokens(task)
        if len(w) >= 4
        and w not in {"these", "those", "them", "someone", "everyone"}
        and not w.endswith(("self", "selves"))
    } - present
    if len(missing) < 2:
        return False
    words = re.findall(r"\b[A-Za-z][A-Za-z0-9]*\b", task)
    for a, b in zip(words, words[1:]):
        pair = {a.casefold(), b.casefold()}
        if pair <= missing and (
            weak or not pair <= index.vocabulary or a.istitle() and b.istitle()
        ):
            return True
    return False


def lead_answer(index, task, ids, features, scoped, *, via=None, fixed=False):
    """Rank a question's primary evidence and omit weak filler.

    Score previews in the same pass. A preview cannot legitimize an
    otherwise weak answer or displace a dated decision. Preserve both
    sides of explicit links regardless of their individual wording.
    """
    if len(ids) < 2 or not _QUESTION.search(task) or len(tokens(task)) < 3:
        return ids
    scores = index.cross(task, ids)
    primary = ids[:PRIMARY]
    best = max(scores[i] for i in primary)
    if not fixed:
        if not scoped and weak_question(index, task, features, primary, best):
            return []
        ordered, _ = dated_order(index, task, primary, {i: scores[i] for i in primary})
        if ordered and ordered[0] in primary:
            ids = [ordered[0]] + [i for i in ids if i != ordered[0]]

    # Logits are specific to this model. Keep credible alternatives
    # even behind a standout match, and don't stretch a weak lead into
    # a full page. Explicit recall still exposes the wider search.
    floor = min(-2, max(-6, best - 5))
    keep = {ids[0]}
    for i in ids:
        route, seed = (via or {}).get(i, ("direct", None))
        if route in {
            "naming source", "possible naming match", "later evidence",
            "related later filing", "matching title and version", "exact build",
            "project milestone", "shared application identifier",
        }:
            keep.add(i)
            if seed is not None:
                keep.add(seed)
    return [i for i in ids if i in keep or scores[i] >= floor]


def brief(index, task, links=(), *, k=TASK_HITS, budget=TASK_CHARS, scoped=False):
    """Return candidates and whether they must be withheld from the agent.

    Even rejected leads can identify a shared project with no evidence
    about the requested topic. Check that before considering reviews.
    """
    task = task.strip()
    if not task or len(task) > 2000:
        raise ValueError("supply a task of 1 to 2000 characters")
    if not index.ids:
        return [], False
    if index.model is None:
        return pack(
            index,
            list(lexical(index.db, task)),
            {},
            min(k, PRIMARY),
            budget,
            briefing=True,
        ), False
    f = index.features(task)
    origin = origin_sources(index, task) if k >= PRIMARY else None
    naming = origin or (former_subject(index, task) if k >= PRIMARY else None)
    if not sufficient(index, task, f):
        if not naming:
            return [], False
        return pack(index, *add_naming([], {}, naming), k, budget), False
    direct = [index.ids[j] for j in order(f["raw"], 32)]
    neighbors = cache(adjacent)
    pool, paths = select(index, direct, links, neighbors=neighbors)

    def finish(ids, via):
        ids, via = cover_missing(index, task, f["raw"], ids, via, unscoped=True)
        return include_version(index, task, ids, via)

    ids, via = finish(pool, paths)
    if k >= PRIMARY and len(ids) > PRIMARY:
        extra = later_candidate(
            index, task, direct, pool, ids[:PRIMARY], neighbors=neighbors
        )
        if extra:
            target, seed = extra
            updated = pool[:3] + [target] + [i for i in pool[3:] if i != target]
            ids, via = finish(updated, paths | {target: ("related later filing", seed)})
        ids, via = keep_direct(index, task, f, direct, ids[:PRIMARY], via)
    if k >= PRIMARY:
        build = None
        if not naming:
            ids, via = named_release(index, task, direct, ids, via)
            build = exact_build(index, task, direct)
            if ids and build is not None:
                ids = list(dict.fromkeys([build, *ids]))[:PRIMARY]
                via[build] = ("exact build", None)
        # An outcome under the name in the request takes precedence over
        # expanding that name to notes about the initial design.
        if event := milestones(index, task, direct, ids, via):
            ids, via = event
        elif naming:
            ids, via = add_naming(ids, via, naming, first=origin is not None)
        if not event and len(ids) == PRIMARY and k > PRIMARY:
            extra = additional_matches(index, f, direct, ids, k - PRIMARY)
            if not scoped:
                extra = on_topic(index, task, ids, extra)
            via.update({i: ("additional match", None) for i in extra})
            ids.extend(extra)
        selected = lead_answer(
            index, task, ids, f, scoped, via=via,
            fixed=bool(naming or event or build is not None),
        )
        if ids and not selected:
            return pack(index, ids[:PRIMARY], {}, PRIMARY, budget, briefing=True), True
        ids = selected
        via = {
            key: route
            for key, route in via.items()
            if route[1] is None or route[1] in ids
        }
    return pack(index, ids, via, k, budget, briefing=True), False
