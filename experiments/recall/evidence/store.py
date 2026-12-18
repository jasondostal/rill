"""Private SQLite workspace. Only this experiment's files can be opened."""

import hashlib
import json
import os
import sqlite3
from contextlib import contextmanager
from dataclasses import asdict, dataclass
from datetime import datetime, timezone
from pathlib import Path

from .compare import Link
from .drafts import Draft, compact
from .index import Index, Note
from .repeats import distinct
from .terms import lexical

_SCHEMA = """
PRAGMA application_id=1380535372;
PRAGMA user_version=1;
CREATE TABLE revision(seq INTEGER NOT NULL);
INSERT INTO revision VALUES(0);
CREATE TABLE notes(
    id INTEGER PRIMARY KEY AUTOINCREMENT, recorded TEXT NOT NULL,
    body TEXT NOT NULL, project TEXT NOT NULL, rev INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE enrichment(
    source INTEGER PRIMARY KEY REFERENCES notes(id) ON DELETE CASCADE,
    draft TEXT,
    edges TEXT NOT NULL
);
CREATE TABLE inputs(
    source INTEGER REFERENCES enrichment(source) ON DELETE CASCADE,
    input INTEGER REFERENCES notes(id) ON DELETE CASCADE,
    PRIMARY KEY (source,input)
);
CREATE INDEX impacted ON inputs(input);
CREATE TABLE vectors(k TEXT PRIMARY KEY, v BLOB NOT NULL);
"""
_ID = (1380535372, 1)


def now():
    return datetime.now(timezone.utc).isoformat(timespec="microseconds")


def timestamp(raw):
    value = datetime.fromisoformat(raw)
    if value.tzinfo is None:
        raise ValueError("timestamps must have a time zone")
    return value.astimezone(timezone.utc).isoformat(timespec="microseconds")


def validate_body(body):
    if (
        not isinstance(body, str)
        or not body.strip()
        or len(body) > 200000
        or "\x00" in body
    ):
        raise ValueError("a note needs 1 to 200000 characters without NUL bytes")


@dataclass(frozen=True)
class Packet:
    source: int
    prior: list[int]
    digest: str
    data: dict

    @property
    def letters(self):
        return {chr(65 + i): n for i, n in enumerate(self.prior)}


class Store:
    def __init__(self, path: Path, *, writable=False, create=False):
        self.writable = writable or create
        if create:
            fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            os.close(fd)
        uri = path.resolve().as_uri() + ("?mode=rw" if self.writable else "?mode=ro")
        self.db = sqlite3.connect(uri, uri=True, timeout=5, isolation_level=None)
        try:
            self.db.execute("PRAGMA foreign_keys=ON")
            self.db.execute("PRAGMA trusted_schema=OFF")
            if create:
                self.db.executescript(_SCHEMA)
            identity = tuple(
                self.db.execute(f"PRAGMA {s}").fetchone()[0]
                for s in ("application_id", "user_version")
            )
            if identity != _ID:
                raise ValueError("not a compatible recall experiment database")
        except Exception:
            self.db.close()
            raise

    @contextmanager
    def transaction(self, write=False):
        if write and not self.writable:
            raise PermissionError("this snapshot is read-only")
        self.db.execute("BEGIN IMMEDIATE" if write else "BEGIN")
        try:
            yield
            if write:
                self.db.execute("UPDATE revision SET seq=seq+1")
            self.db.commit()
        except BaseException:
            self.db.rollback()
            raise

    def version(self):
        return self.db.execute("SELECT seq FROM revision").fetchone()[0]

    def context(self):
        return {}

    def reference(self, key):
        return {}

    def vectors(self):
        return self.db.execute("SELECT k,v FROM vectors")

    def load(self, notes):
        with self.transaction(write=True):
            if self.version():
                raise ValueError("only import into a new database")
            for n in notes:
                validate_body(n.body)
                if type(n.id) is not int or n.id <= 0 or not isinstance(n.project, str):
                    raise ValueError("invalid note id or project")
                self.db.execute(
                    "INSERT INTO notes(id,recorded,body,project) VALUES(?,?,?,?)",
                    (n.id, timestamp(n.recorded), n.body, n.project),
                )

    def remember(self, body, project=""):
        """Commit the unaltered string. No reading, embedding, or model request."""
        validate_body(body)
        with self.transaction(write=True):
            row = self.db.execute(
                "INSERT INTO notes(recorded,body,project) VALUES(?,?,?)",
                (now(), body, project),
            )
            return row.lastrowid

    def note(self, key):
        row = self.db.execute(
            "SELECT id,body,recorded,project FROM notes WHERE id=?", (key,)
        ).fetchone()
        if not row:
            raise KeyError("note not in this workspace")
        return Note(*row)

    def change(self, key, body=None):
        """An explicit edit or removal invalidates every derived item that saw it."""
        with self.transaction(write=True):
            self.note(key)
            self.db.execute(
                "DELETE FROM enrichment WHERE source IN (SELECT source FROM inputs WHERE input=?)",
                (key,),
            )
            self.db.execute("DELETE FROM vectors")
            if body is None:
                self.db.execute("DELETE FROM notes WHERE id=?", (key,))
            else:
                validate_body(body)
                self.db.execute(
                    "UPDATE notes SET body=?,rev=rev+1 WHERE id=?", (body, key)
                )

    def pending(self):
        return [
            i
            for (i,) in self.db.execute(
                "SELECT id FROM notes WHERE id NOT IN (SELECT source FROM enrichment) ORDER BY recorded,id"
            )
        ]

    def packet(self, key, prior):
        # Hash the actual input versions. Matching text alone misses an edit and revert.
        if len(prior) > 4 or len(set([key, *prior])) != 1 + len(prior):
            raise ValueError("expected at most four distinct earlier inputs")
        src = self.note(key)
        records = sorted(
            [self.note(i) for i in prior], key=lambda n: (n.recorded, n.id)
        )
        if any((r.recorded, r.id) >= (src.recorded, key) for r in records):
            raise ValueError("context must predate the new note")
        manifest = []
        for n in [src, *records]:
            rev = self.db.execute(
                "SELECT rev FROM notes WHERE id=?", (n.id,)
            ).fetchone()[0]
            manifest.append([asdict(n), rev])
        digest = hashlib.sha256(
            json.dumps(manifest, sort_keys=True).encode()
        ).hexdigest()
        data = {
            "earlier": {chr(65 + j): n.body for j, n in enumerate(records)},
            "new": src.body,
        }
        return Packet(key, [n.id for n in records], digest, data)

    def apply(self, source, prior, digest, draft, comparisons):
        """Validate external, tentative search hints against the current raw notes."""
        with self.transaction(write=True):
            p = self.packet(source, prior)
            if p.digest != digest:
                raise ValueError("inputs changed during processing")
            src = self.note(source)
            hint = None
            if draft is not None:
                hint = json.dumps(asdict(Draft.check(draft, src.body, p.letters)))
            if not isinstance(comparisons, dict) or not set(comparisons) <= set(
                p.letters
            ):
                raise ValueError("unknown inputs")
            edges = []
            for letter, data in comparisons.items():
                link = Link.check(data, self.note(p.letters[letter]), src)
                if link:
                    edges.append(asdict(link))
            self.db.execute(
                "INSERT OR REPLACE INTO enrichment VALUES(?,?,?)",
                (source, hint, json.dumps(edges)),
            )
            self.db.executemany(
                "INSERT INTO inputs VALUES(?,?)",
                [(source, n) for n in [source, *prior]],
            )

    def filings(self, project=None, before=None, *, predecessors_of=None):
        """Scan original visible notes in filing order, including repeated text."""
        sql = "SELECT id,body,recorded,project FROM notes WHERE 1=1"
        args = []
        if project is not None:
            sql += " AND project=?"
            args.append(project)
        if before:
            sql += " AND recorded<?"
            args.append(timestamp(before))
        if predecessors_of is not None:
            sql += " AND (recorded,id)<(?,?)"
            args.extend([predecessors_of.recorded, predecessors_of.id])
        for row in self.db.execute(sql + " ORDER BY recorded,id", args):
            yield Note(*row)

    def snapshot(self, project=None, before=None, *, predecessors_of=None):
        """Apply filters before ranking. Suppress identical copies in the search view."""
        with self.transaction():
            seq = self.version()
            selected = {}
            latest = {}
            for n in self.filings(project, before, predecessors_of=predecessors_of):
                key = (n.project, compact(n.body))
                # Keep the latest filing of a repeated statement. Otherwise
                # A, then B, then an exact restatement of A would lose the last change.
                if key in latest:
                    del selected[latest[key]]
                selected[n.id] = n
                latest[key] = n.id
            # Filter handoff copies before checking dependencies. A draft
            # must disappear if any of its sources left the search view.
            selected = {n.id: n for n in distinct(list(selected.values()))}
            deps = {}
            for src, n in self.db.execute("SELECT source,input FROM inputs"):
                deps.setdefault(src, set()).add(n)
            drafts, links = {}, []
            for src, draft, edges in self.db.execute(
                "SELECT source,draft,edges FROM enrichment"
            ):
                if src not in selected or not deps[src] <= selected.keys():
                    continue
                if draft:
                    drafts[src] = Draft(**json.loads(draft))
                links.extend(Link(**x) for x in json.loads(edges))
            return seq, list(selected.values()), drafts, links

    def close(self):
        self.db.close()


class Workspace:
    """A single local MCP session. Rebuild on changes from any other session."""

    def __init__(self, store, model=None):
        self.store = store
        self.model = model
        self.cache = None
        self.index = None
        self.key = None
        self.links = []

    def _reset(self, *, keep_vectors=False):
        if self.index is not None:
            self.index.close()
        if not keep_vectors and self.cache is not None:
            self.cache.close()
            self.cache = None
        self.index, self.key, self.links = None, None, []

    def view(self, project=None, before=None, text_only=False):
        if self.key == (self.store.version(), project, before) and (
            text_only or self.index.model is self.model
        ):
            return self.index, self.links
        seq, notes, drafts, links = self.store.snapshot(project, before)
        # After a pure append, encode only new texts. Rebuild the lexical
        # index and document frequencies over the entire visible snapshot.
        # Drop the local cache on edits, removals or a different filter.
        keep = False
        if self.index is not None and self.key[1:] == (project, before):
            visible = {n.id: n for n in notes}
            keep = all(
                visible.get(i) == n for i, n in self.index.notes.items()
            ) and all(drafts.get(i) == d for i, d in self.index.drafts.items())
        self._reset(keep_vectors=keep)
        if not text_only and self.cache is None:
            self.cache = self._vectors()
        idx = Index(notes, None if text_only else self.model, drafts, self.cache)
        self.key = (seq, project, before)
        self.index = idx
        self.links = links
        return idx, links

    def _vectors(self):
        cache = sqlite3.connect(":memory:")
        cache.execute("CREATE TABLE vectors(k TEXT PRIMARY KEY,v BLOB NOT NULL)")
        if self.model:
            cache.executemany(
                "INSERT INTO vectors VALUES(?,?)",
                self.store.vectors(),
            )
            cache.commit()
        return cache

    def warm(self):
        """Persist rebuildable vectors only on an explicit maintenance command."""
        if not self.model:
            raise ValueError("warming requires local models")
        self.view()
        with self.store.transaction(write=True):
            if self.store.version() != self.key[0]:
                raise ValueError("source changed while indexing")
            self.store.db.executemany(
                "INSERT OR REPLACE INTO vectors VALUES(?,?)",
                self.cache.execute("SELECT k,v FROM vectors"),
            )

    def prepare(self, key):
        src = self.store.note(key)
        # Build the prefix itself so later notes cannot affect IDF or candidate ranks.
        seq, old, _, _ = self.store.snapshot(predecessors_of=src)
        cache = self._vectors()
        idx = Index(old, self.model, cache=cache)
        try:
            if self.model and old:
                from .drafts import neighbors

                v = self.model.encode([src.body])[0]
                ids = neighbors(idx.db, idx.body, idx.ids, src.body, v)
            else:
                ids = list(lexical(idx.db, src.body))[:4]
        finally:
            idx.close()
            cache.close()
        with self.store.transaction():
            if seq != self.store.version() or self.store.note(key) != src:
                raise ValueError("source changed while preparing")
            return self.store.packet(key, ids)

    def close(self):
        self._reset()
        self.store.close()
