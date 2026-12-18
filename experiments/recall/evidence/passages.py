"""Inspect exact passages around query terms or a proposed connection."""

import re
import sqlite3
from dataclasses import asdict, dataclass

from .candidates import related
from .drafts import compact
from .terms import lexical


@dataclass(frozen=True)
class Passage:
    id: int
    recorded: str
    start: int
    end: int
    text: str
    clipped_before: bool
    clipped_after: bool


def detail(note, query, cap):
    """Find a contiguous passage deeper in a long note, with exact offsets."""
    body = note.body
    start, end = 0, len(body)
    if end > cap:
        if cap < 120:
            raise ValueError("expected room for at least 120 characters")
        # A lead paragraph often repeats the search terms. Look beyond it
        # on this explicit path. A raw one-paragraph note needs no heading.
        split = re.search(r"\r?\n[ \t]*\r?\n", body)
        offset = split.end() if split else 0
        spans = []
        for s in re.finditer(r".+?(?:(?<=[.!?])\s+|\n+|\Z)", body[offset:], re.S):
            a, b = s.start() + offset, s.end() + offset
            # A long unpunctuated note still needs matches near either end.
            while b - a > cap:
                spans.append((a, a + cap))
                a += cap // 2
            spans.append((a, b))
        db = sqlite3.connect(":memory:")
        try:
            db.execute(
                "CREATE VIRTUAL TABLE parts USING fts5(t, tokenize='porter unicode61')"
            )
            db.executemany(
                "INSERT INTO parts(rowid,t) VALUES(?,?)",
                [(j, body[a:b]) for j, (a, b) in enumerate(spans, 1)],
            )
            best = next(iter(lexical(db, query, "parts")), None)
        finally:
            db.close()
        if best:
            a, b = spans[best - 1]
            start = max(offset, min((a + b - cap) // 2, len(body) - cap))
        end = min(start + cap, len(body))
        if start and not body[start - 1].isspace():
            space = body.find(" ", start, start + 32)
            if space != -1:
                start = space + 1
        if end < len(body) and not body[end].isspace():
            space = body.rfind(" ", end - 32, end)
            if space != -1:
                end = space
    return Passage(
        note.id, note.recorded, start, end, body[start:end], start > 0, end < len(body)
    )


_BOUNDARY = re.compile(r"""(?<=[.!?])\s+(?=[A-Z0-9“("'¶]|the owner\b)|\n\s*\n""")


def locate(body, quote):
    """Map the whitespace-normalized witness back into the unmodified source.

    Ambiguous fragments aren't safe identifiers. A witness may be only part
    of a word, so offsets must be measured on the original string.
    """
    witness = compact(quote)
    if not 4 <= len(witness) <= 300:
        raise ValueError("invalid witness length")
    parts = re.finditer(r"\S+", body)
    # Locate first, then resolve the two offsets. Avoid a backtracking regex
    # over arbitrary text supplied by a caller.
    clean = compact(body)
    left = clean.find(witness)
    if left < 0 or clean.find(witness, left + 1) >= 0:
        raise ValueError("missing or ambiguous witness")
    right = left + len(witness)
    pos = 0
    for item in parts:
        stop = pos + len(item[0])
        if pos <= left < stop:
            start = item.start() + left - pos
        if pos < right <= stop:
            return start, item.start() + right - pos
        pos = stop + 1
    raise ValueError("invalid offsets")


def expand(note, quote, *, flank=1):
    """Retain whole sentences around a unique match, including qualification."""
    if not 0 <= flank <= 2:
        raise ValueError("invalid context size")
    body = note.body
    start, end = locate(body, quote)
    boundaries = list(_BOUNDARY.finditer(body))
    left = [0] + [x.end() for x in boundaries if x.end() <= start]
    right = [x.start() for x in boundaries if x.start() >= end] + [len(body)]
    lo = left[max(0, len(left) - flank - 1)]
    hi = right[min(flank, len(right) - 1)]
    return Passage(note.id, note.recorded, lo, hi, body[lo:hi], lo > 0, hi < len(body))


def connections(index, links, key, *, limit=8):
    """One hop inside this snapshot. No generated statements or labels."""
    if index.model is None:
        raise ValueError("related passage review requires local models")
    notes = index.notes
    if key not in notes:
        raise KeyError("source outside this search view")
    nearby = [e for e in links if key in (e.older, e.newer) and related(index, e)]
    nearby.sort(
        key=lambda e: (index.position[e.newer], index.position[e.older]), reverse=True
    )
    pairs = []
    for e in nearby:
        try:
            older = expand(notes[e.older], e.old)
            later = expand(notes[e.newer], e.new)
        except ValueError:
            continue
        pairs.append({"earlier": asdict(older), "later": asdict(later)})
        if len(pairs) >= limit:
            break
    return pairs
