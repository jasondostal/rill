"""Shared lexical routines. Values never become SQL syntax."""

import re

import numpy as np

_STOP = frozenset(
    """
a all am an and any are as at be been before by can did do does for from had has
have how i if in into is it its me my of on or other our should so such than that
the their then this to was we were what when where which who whose why will
with would you your up
""".split()
)
_TOKEN = re.compile(r"[a-z][a-z0-9]*|\d+(?:\.\d+)*")


def tokens(s):
    return [t for t in _TOKEN.findall(s.casefold()) if len(t) > 1 and t not in _STOP]


def terms(s):
    seq = tokens(s)
    return set(seq) | set(zip(seq, seq[1:]))


def lexical(db, query, table="corpus", before=None):
    # FTS5 otherwise treats the entire question as a conjunction.
    if table not in ("corpus", "cues", "parts"):
        raise ValueError("unknown index")
    words = [
        w
        for w in re.findall("[a-z0-9]+", query.casefold())
        if len(w) > 1 and w not in _STOP
    ]
    match = " OR ".join('"' + t + '"' for t in list(dict.fromkeys(words))[:80])
    if not match:
        return {}
    clause = "" if before is None else " AND rowid < ?"
    params = (match,) if before is None else (match, before)
    stmt = f"SELECT rowid, -bm25({table}) FROM {table} WHERE {table} MATCH ?{clause} ORDER BY 2 DESC, 1"
    return dict(db.execute(stmt, params))


def normalized(values):
    a = np.asarray(values, dtype=np.float64)
    if not len(a):
        return a
    return (a - a.min()) / (np.ptp(a) or 1.0)


def versions(text):
    """Complete dotted versions only. Never let 1.2 match 1.20 or 1.2.1."""
    return set(re.findall(r"\b[\w-]+\s+\d+(?:\.\d+)+\b", text.casefold()))
