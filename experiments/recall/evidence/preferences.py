"""Order short accounts of the same choice without collapsing them."""

import re

from .terms import tokens
from .titles import same_scope


# A large handoff can describe many different decisions. Do not attach
# one time or exception cue to an entire page of unrelated instructions.
def _short(text):
    return (
        len(text) <= 350
        and len(text.split()) <= 48
        and "\n\n" not in text
        and len(re.findall(r"[.!?](?:\s|$)", text)) <= 2
    )


_TENTATIVE = re.compile(
    r"\?|\b(?:maybe|propos\w+|tentative\w*|draft|suggest\w*|unclear|undecided|"
    r"pending|unconfirmed|consider\w*|might|could|awaiting|wonder\w*|unsure|"
    r"no (?:final )?(?:decision|approval)|idea|discussion)\b|"
    r"(?:\bnot|n['’]t) (?:approved|decided|agreed|final)\b",
    re.I,
)
_UPDATE = re.compile(
    r"\b(?:now|changed|instead|switch(?:ed)?|moved|replac\w+|again|back (?:to|as)|"
    r"restored|resum\w+|revert\w+|no longer|stopped|supersed\w+|revers\w+|"
    r"decided|correction|updated|adopted|settled|picked|chose)\b",
    re.I,
)
# A later filing alone is too weak to challenge an earlier interpretation.
# Look for explicit replacement language, excluding ordinary additions.
_REPLACEMENT = re.compile(
    r"\b(?:correction|from now on|instead|no longer|supersed\w*|stopped|"
    r"replaced|reversed|reverted|restored|resumed|now (?:prefers?|wants?|uses?)|"
    r"(?:switch(?:ed)?|chang(?:e|ed)|mov(?:e|ed))\b[^.!?\n]{0,80}\b(?:to|from))\b",
    re.I,
)
_NARROW = re.compile(
    r"\b(?:exceptions?|special case|except|unless|if|only (?:for|on|at|in|the)|still|remain\w*|stay\w*)\b|"
    r"\b(?:for|on|at|in)\b.{1,55}\bonly\b|"
    r"^For \w+ the\b",
    re.I,
)
_HISTORY = re.compile(
    r"\b(?:original(?:ly)?|initially|at first|first (?:ask\w*|want\w*|prefer\w*)|first\b.{1,35}\bfor)\b",
    re.I,
)
_SKIP = re.compile(
    r"\b(?:why|suggest\w*|ideas?|options?|propos\w+|draft|consider\w*|possible|"
    r"discuss\w*|whether|who|earlier|might|could|history|timeline|rumou?rs?|"
    r"candidate|pending|version|release)\b|\bv?\d+\.\d|\b20\d\d\b",
    re.I,
)
_COMMON = set(
    "some any every now current currently original originally first initial default latest use uses keep still ask preference preferences want wants changed instead project exceptions exception".split()
)


def _words(s):
    return {w.removesuffix("s") for w in tokens(s) if len(w) >= 3 and w not in _COMMON}


def _owner(text):
    marker = re.search(
        r"\b([A-Z][\w-]+) (?:now |also |still )?(?:prefers|wants|likes|chose|picked|decided)\b",
        text,
    )
    return marker[1] if marker else None


def check_earlier_sources(index, query, hits):
    """Find earlier accounts the leading hit may have updated.

    This never changes the source ranking. Only the server knows which
    records appeared in a published finding's actual input manifest.
    """
    if len(hits) < 2 or _SKIP.search(query) or _HISTORY.search(query):
        return []
    lead = index.notes[hits[0].id]
    if (
        not _short(lead.body)
        or not _REPLACEMENT.search(lead.body)
        or _TENTATIVE.search(lead.body)
        or _NARROW.search(lead.body)
    ):
        return []
    position = index.position[lead.id]
    topic = _words(query)
    subject = _words(lead.body)
    owner = _owner(lead.body)
    names = {w.casefold() for w in re.findall(r"\b[A-Z][a-zA-Z0-9]+\b", query)}
    lead_tokens = set(tokens(lead.body))
    earlier = []
    for hit in hits[1:5]:
        prev = index.notes[hit.id]
        if (
            prev.project != lead.project
            or prev.recorded >= lead.recorded
            or not _short(prev.body)
            or _TENTATIVE.search(prev.body)
            or _NARROW.search(prev.body)
        ):
            continue
        prior_tokens = set(tokens(prev.body))
        prior_owner = _owner(prev.body)
        people = {p.casefold() for p in (owner, prior_owner) if p}
        # The same person and one generic word are insufficient. Keep a
        # requested name that occurs in only one account out of this path.
        if not people <= lead_tokens & prior_tokens or names & (
            lead_tokens ^ prior_tokens
        ):
            continue
        shared = (subject & _words(prev.body)) - people
        if len(shared) < 2 or not shared & topic:
            continue
        if index.head[position] @ index.head[index.position[prev.id]] >= 0.4:
            earlier.append(prev.id)
    return earlier


def preference_order(index, query, ranked, via, scores):
    """Move at most one already selected note. Preserve every source."""
    if len(ranked) < 2 or _SKIP.search(query):
        return ranked, via
    top = ranked[0]
    body = {
        i: index.notes[i].body
        for i in ranked[:5]
        if i in scores and _short(index.notes[i].body)
    }
    if top not in body or len(body) < 2:
        return ranked, via
    q = _words(query)
    # Protect a named person, place or project without interpreting a
    # sentence-initial verb as a proper name.
    titles = {
        word.casefold() for word in re.findall(r"\b[A-Z][a-zA-Z0-9]{1,}\b", query)
    } & set(tokens(body[top]))
    owner = _owner(body[top])
    anchor = _words(body[top])
    group = {}
    for i, text in body.items():
        common = _words(text) & anchor
        if (
            len(common) < 2
            or not common & q
            or not same_scope(index, top, i)
            or not titles <= set(tokens(text))
            or (owner and _owner(text) not in (None, owner))
        ):
            continue
        a, b = index.position[top], index.position[i]
        if index.head[a] @ index.head[b] >= 0.4:
            group[i] = text
    if top not in group or len(group) < 2:
        return ranked, via

    assertions = {i for i, s in group.items() if not _TENTATIVE.search(s)}
    if not assertions:
        return ranked, via
    narrow = {i for i in assertions if _NARROW.search(group[i])}

    def requested(i):
        others = set().union(*(_words(group[j]) for j in assertions if i != j))
        return bool(q & (_words(" ".join(tokens(group[i])[:6])) - others))

    matched = [i for i in narrow if requested(i)]
    if _HISTORY.search(query):
        pick = min(assertions, key=index.position.get)
        route = "earlier account"
    elif matched:
        pick = max(matched, key=index.position.get)
        route = "possible exception"
    else:
        eligible = assertions - narrow
        if not eligible:
            return ranked, via
        pick = max(eligible, key=index.position.get)
        if top in eligible and not _UPDATE.search(group[pick]):
            return ranked, via
        route = "possible current choice"
    if pick == top or scores[pick] < -6:
        return ranked, via
    # A new note about the same object may answer a different question.
    # Preserve very strong direct answers unless the match is close or
    # the first hit explicitly describes a tentative or narrower rule.
    if (
        top in assertions - narrow
        and scores[top] >= 6 > scores[pick]
        and scores[top] - scores[pick] > 2.5
    ):
        return ranked, via
    return [pick] + [i for i in ranked if i != pick], via | {pick: (route, None)}
