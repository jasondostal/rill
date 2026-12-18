"""Select distinct filing text for the live search view only."""

import re

# A short label appended during copying can make the same old decision look
# like several new ones. Recognize only a narrow metadata vocabulary after
# an independently visible, verbatim source. All other tails are evidence.
_LABEL = re.compile(
    r"\s+(?:archived|captured|copied|filed|imported|included|logged|"
    r"recap|recorded|repeated|saved|transcribed)\b",
    re.IGNORECASE,
)
_CONTEXT = set(
    "agent archive chat conversation handoff log notes session transcript".split()
)
_FILLER = set(
    "a an and at by close during earlier end for from in last next of on previous prior the this work".split()
)


def _copy(text, originals, project):
    for label in _LABEL.finditer(text, max(0, len(text) - 120)):
        if (project, text[: label.start()]) not in originals:
            continue
        tail = text[label.end() :].lower().strip()
        if not re.fullmatch(r"[a-z ,.-]+", tail):
            continue
        words = set(re.findall("[a-z]+", tail))
        if words & _CONTEXT and words <= _CONTEXT | _FILLER:
            return True
    return False


def distinct(notes):
    """One search representative per project and exact body, in filing order.

    A later unqualified restatement can reverse an intervening change. An
    explicit copy label by itself does not move the old decision forward.
    Every original remains individually readable and editable by ID.
    """
    last = {(r.project, r.body): r.id for r in notes}
    return [
        r
        for r in notes
        if last[r.project, r.body] == r.id and not _copy(r.body, last, r.project)
    ]
