"""An offline lexical + vector index of a visible snapshot of source notes."""

import hashlib
import math
import sqlite3
from collections import Counter
from dataclasses import dataclass

import numpy as np

from .drafts import Draft
from .support import named_context, opening_words, references_project
from .titles import declarations
from .terms import lexical, normalized, terms, tokens, versions


@dataclass(frozen=True)
class Note:
    id: int
    body: str
    recorded: str
    project: str = ""

    @property
    def lead(self):
        # A raw writer need not supply a title or a paragraph break. Avoid
        # giving a whole long note two identical votes for the same wording.
        text = self.body.partition("\n\n")[0] or self.body
        if len(text) <= 600:
            return text
        end = text.rfind(". ", 360, 600)
        return text[: end + 1] if end != -1 else text[:600].rsplit(" ", 1)[0]


def encode(model, texts, cache=None):
    """Optional rebuildable vector cache. Never used as a source of notes."""
    if not texts or cache is None:
        return model.encode(texts)
    cache.execute(
        "CREATE TABLE IF NOT EXISTS vectors(k TEXT PRIMARY KEY, v BLOB NOT NULL)"
    )
    keys = [
        hashlib.sha256((model.fingerprint + "\n" + s).encode()).hexdigest()
        for s in texts
    ]
    got, needed = {}, {}
    for k, s in zip(keys, texts):
        if k in got or k in needed:
            continue
        row = cache.execute("SELECT v FROM vectors WHERE k=?", (k,)).fetchone()
        if row:
            got[k] = np.frombuffer(row[0], dtype=np.float32)
        else:
            needed[k] = s
    if needed:
        items = list(needed.items())
        # Limit the number of vectors staged before a cache write.
        for start in range(0, len(items), 96):
            part = items[start : start + 96]
            arr = model.encode([s for k, s in part])
            with cache:
                for (k, _), v in zip(part, arr, strict=True):
                    cache.execute(
                        "INSERT OR REPLACE INTO vectors VALUES(?,?)", (k, v.tobytes())
                    )
                    got[k] = v
    return np.stack([got[k] for k in keys])


def order(scores, count=None):
    return np.argsort(-scores, kind="stable")[:count]


def scale(mapping, ids):
    return normalized([mapping.get(i, 0) for i in ids])


class Index:
    """Takes an already access-filtered set ordered by filing time."""

    def __init__(
        self,
        notes: list[Note],
        model,
        drafts: dict[int, Draft] | None = None,
        cache=None,
    ):
        self.notes = {n.id: n for n in sorted(notes, key=lambda n: (n.recorded, n.id))}
        self.ids = list(self.notes)
        self.position = {k: j for j, k in enumerate(self.ids)}
        if len(self.notes) != len(notes):
            raise ValueError("duplicate IDs")
        self.model = model
        self.drafts = drafts or {}
        self.db = sqlite3.connect(":memory:")
        for table in ["corpus", "cues"]:
            self.db.execute(
                f"CREATE VIRTUAL TABLE {table} USING fts5(body, tokenize='porter unicode61')"
            )
        self.db.executemany(
            "INSERT INTO corpus(rowid,body) VALUES(?,?)",
            [(k, n.body) for k, n in self.notes.items()],
        )
        self.db.executemany(
            "INSERT INTO cues(rowid,body) VALUES(?,?)",
            [(k, d.index_text()) for k, d in self.drafts.items()],
        )
        self.projects = {
            tuple(tokens(n.project))
            for n in self.notes.values()
            if len(n.project) > 3 and tokens(n.project)
        }
        self.vocabulary = {w for n in self.notes.values() for w in tokens(n.body)}
        self.openings, self.lowercase = opening_words(self.notes.values())
        self.all_openings = (
            opening_words(self.notes.values(), include_filed=True)
            if any(n.project for n in notes)
            else (self.openings, self.lowercase)
        )
        self.names = declarations(self.notes.values())
        self.topics = [terms(n.lead) for n in self.notes.values()]
        counts = Counter(t for ts in self.topics for t in ts)
        self.idf = {
            t: math.log((len(self.ids) + 1) / (c + 1)) for t, c in counts.items()
        }
        if model is not None:
            self.body = encode(model, [n.body for n in self.notes.values()], cache)
            self.head = encode(model, [n.lead for n in self.notes.values()], cache)
            self.cue_ids = [i for i in self.ids if i in self.drafts]
            self.cue = encode(
                model, [self.drafts[i].index_text() for i in self.cue_ids], cache
            )

    def close(self):
        self.db.close()

    def features(self, query):
        ids = self.ids
        hits = lexical(self.db, query)
        bm = scale(hits, ids)
        if self.model is None:
            return dict(bm=bm)
        v = self.model.encode([query])[0]
        body = self.body @ v
        head = self.head @ v
        qt = terms(query)
        rare = np.asarray(
            [math.fsum(self.idf[t] for t in topic & qt) for topic in self.topics]
        )
        keyword = rare / (rare.max(initial=0) or 1)
        blend = bm + normalized(body)
        raw = (blend + normalized(head) + keyword) / 4
        extra = np.zeros(len(ids))
        if self.cue_ids:
            cue_lex = scale(lexical(self.db, query, "cues"), self.cue_ids)
            cue_cos = self.cue @ v
            for i, score in zip(self.cue_ids, (normalized(cue_cos) + cue_lex) / 2):
                extra[self.position[i]] = score
        return dict(
            bm=bm,
            cos=body,
            head=head,
            overlap=keyword,
            blend=blend / 2,
            raw=raw,
            cue=extra,
        )

    def cross(self, query, candidates, limit=None):
        strings = [self.notes[i].body[:limit] for i in candidates]
        return dict(zip(candidates, map(float, self.model.rerank(query, strings))))

    def by_time(self, query, scores):
        """Apply the earlier experiment's version and near-tie rule."""
        ranked = sorted(scores, key=scores.get, reverse=True)
        if not ranked:
            return []
        near = [i for i in ranked[:5] if scores[ranked[0]] - scores[i] <= 1.5]
        targets = versions(query)
        matches = [
            i
            for i in ranked[:5]
            if targets and scores[i] >= 0 and targets & versions(self.notes[i].body)
        ]
        recent = sorted(matches or near, key=self.position.get, reverse=True)
        return list(dict.fromkeys(recent + ranked))


def plausible(index, query, features):
    """Don't stretch a weak best match to a perfect normalized score."""
    words = set(tokens(query))
    if not words:
        return False
    if len(words) <= 2 and words <= index.vocabulary:
        return True
    common = words & index.idf.keys()
    best = float(max(features["cos"].max(initial=-1), features["head"].max(initial=-1)))
    if best >= 0.45 or (best >= 0.35 and sum(len(w) >= 3 for w in common) >= 3):
        return True
    return named_context(index, query, features) or (
        references_project(query, index.projects)
        and any(len(topic & words) >= 4 for topic in index.topics)
    )
