"""Reconsider a later, explicit change within an already relevant group."""

import math
import re

from .terms import tokens, versions
from .titles import same_scope

_CHANGE = re.compile(
    r"\b(?:rebranded|renamed|rebuilt|supersedes|superseding|replaces|reverses|"
    r"reversed|retracted|reverted|retired|exceptions?|correction|corrects|"
    r"now called|changed (?:his|her|their) mind)\b",
    re.I,
)
_UNCERTAIN = re.compile(
    r"\b(?:superseded|obsolete|historical|might|propos\w+|consider\w+|perhaps|"
    r"could|would|will|should|if|never|not|plans?|planning|planned|wants?|expect\w*|"
    r"may|maybe|requested|suggest\w*|without|denied)\b|n['’]t\b|"
    r"\bno\s+(?:(?:such|new|known|further|special)\s+)?$",
    re.I,
)
_EXCEPTION = re.compile(
    r"\b(?:exceptions?|special case|any|only|ever|always|every|allow(?:ed)?)\b", re.I
)
_CONTRAST = re.compile(r"\b(?:replaced|changed?|current|update\w*|instead)\b", re.I)
_HISTORY = re.compile(
    r"\b(?:why|initial(?:ly)?|original(?:ly)?|when|previous(?:ly)?|first|earlier|before)\b",
    re.I,
)


def change(note):
    head = note.lead[:190]
    hit = _CHANGE.search(head)
    if hit and not _UNCERTAIN.search(head[: hit.start()]) and "?" not in head:
        return hit[0].casefold()
    return None


def prioritize_change(index, query, direct, ranked, via, scores):
    """Find a possible update. Never rewrite or invalidate the earlier source."""
    if not ranked or versions(query) or _HISTORY.search(query):
        return ranked, via
    seed = ranked[0]
    pos = index.position[seed]
    terms = {
        t
        for t in tokens(query)
        if len(t) >= 3 and index.idf.get(t, 0) > math.log(5) and t in index.topics[pos]
    }
    if not terms:
        return ranked, via
    for target in sorted(direct[:5], key=index.position.get, reverse=True):
        j = index.position[target]
        if (
            target not in scores
            or j <= pos
            or not same_scope(index, seed, target)
            or not terms & index.topics[j]
        ):
            continue
        name = change(index.notes[target])
        if not name:
            continue
        # An exception or an explicit reversal can have low similarity to
        # the general rule it qualifies. Require the question to ask about
        # that distinction, or two similar accounts of the same change.
        requested = (
            name.startswith("exception")
            and _EXCEPTION.search(query)
            or name in ("rebuilt", "superseding", "rebranded", "renamed", "replaces")
            and _CONTRAST.search(query)
            or change(index.notes[seed]) == name
            and index.head[j] @ index.head[pos] > 0.65
        )
        if scores[target] < 0 and not requested:
            continue
        return [target] + [i for i in ranked if i != target], via | {
            target: ("possible change", seed)
        }
    return ranked, via
