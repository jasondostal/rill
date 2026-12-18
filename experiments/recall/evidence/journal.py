"""Read a frozen journal into a local, immutable search view."""

import hashlib
import json
import re
from datetime import datetime

from .index import Note
from .repeats import distinct as distinct_notes
from .store import Store, timestamp, validate_body


def fingerprint(packet):
    """Match ReplayQuery.packet in Go, including field order and HTML escaping.

    This detects accidental changes. It does not authenticate the sender.
    Use the original JSON from a trusted trial server, without sorting keys.
    """
    text = json.dumps(packet | {"id": ""}, ensure_ascii=False, separators=(",", ":"))
    for char in ("&", "<", ">", chr(0x2028), chr(0x2029)):
        text = text.replace(char, "\\u%04x" % ord(char))
    return "replay:" + hashlib.sha256(text.encode()).hexdigest()


def instant(s):
    """Keep nanoseconds so a note exactly at the exclusive cutoff is never visible."""
    match = re.fullmatch(r"(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?Z", s)
    if not match:
        raise ValueError("expected a UTC Rill timestamp")
    return datetime.fromisoformat(match[1]), int((match[2] or "").ljust(9, "0"))


def replay(packet):
    """Consume only visible notes, never instructions or drafts from the packet.

    The Go server owns the event history, cutoff and deletion policy. Accept
    the current journal format and require its revision manifest to agree.
    """
    if (
        packet["source"] != "rill-events"
        or packet["approximate"] is not False
        or not re.fullmatch(r"replay:[0-9a-f]{64}", packet["id"])
    ):
        raise ValueError("expected a Rill journal replay")
    if packet["id"] != fingerprint(packet):
        raise ValueError("replay fingerprint mismatch")
    if not isinstance(packet["notes"], list) or not isinstance(packet["inputs"], list):
        raise ValueError("expected a complete replay with note text")
    limit = instant(packet["cutoff"])
    revisions = {}
    events = set()
    for item in packet["inputs"]:
        key = item["memory_id"]
        if (
            not key.startswith("memory:")
            or key in revisions
            or not isinstance(item.get("events"), list)
            or not item["events"]
            or any(not isinstance(e, str) or not e for e in item["events"])
            or len(set(item["events"]) - events) != len(item["events"])
            or instant(item["revision"]) >= limit
        ):
            raise ValueError("invalid replay manifest")
        revisions[key] = item
        events.update(item["events"])
    distinct = {k for k, v in revisions.items() if not v.get("same_text_as")}
    if any(
        r.get("same_text_as") and r["same_text_as"] not in distinct
        for r in revisions.values()
    ):
        raise ValueError("invalid duplicate source")
    refs = {}
    notes = []
    seen = set()
    for i, row in enumerate(packet["notes"], 1):
        key = row["id"]
        project = row.get("project", "")
        revision = row["updated_at"]
        if (
            key in seen
            or key not in distinct
            or revisions[key]["revision"] != revision
            or row["is_active"] is not True
            or project not in packet["projects"]
            or instant(row["created_at"]) > instant(revision)
            or (
                row.get("open") and row.get("due_at") and instant(row["due_at"]) > limit
            )
        ):
            raise ValueError("unexpected revision or visibility")
        validate_body(row["memory"])
        # Sort consistently when some timestamps omit trailing fractional zeros.
        at, nanos = instant(revision)
        stamp = f"{at.isoformat()}.{nanos:09d}Z"
        notes.append(Note(i, row["memory"], stamp, project))
        refs[i] = {"id": key, "revision": revision}
        seen.add(key)
    if seen != distinct:
        raise ValueError("replay notes do not match the manifest")
    return notes, refs


class Journal:
    """Read-only adapter. No raw notes are imported into a second database."""

    def __init__(self, packet, vectors_from=None):
        rows, self.refs = replay(packet)
        self.rows = {n.id: n for n in rows}
        self.id = packet["id"]
        self.cutoff = packet["cutoff"]
        self.cache = Store(vectors_from) if vectors_from else None

    def version(self):
        return self.id

    def vectors(self):
        return self.cache.vectors() if self.cache else ()

    def note(self, key):
        if key not in self.rows:
            raise KeyError("note outside the journal")
        return self.rows[key]

    def reference(self, key):
        return {"rill": self.refs[key]}

    def context(self):
        return {
            "replay": self.id,
            "cutoff": self.cutoff,
            "time_basis": "Latest visible revision, not event time. Frozen snapshot. Later edits and deletions are unknown.",
        }

    def filings(self, project=None, before=None):
        # A secondary cutoff only excludes rows. An earlier edition of a
        # note requires a new replay at the earlier date.
        limit = None
        if before is not None:
            if not before.endswith("Z"):
                before = timestamp(before).removesuffix("+00:00") + "Z"
            limit = instant(before)
        selected = [
            n
            for n in self.rows.values()
            if (project is None or n.project == project)
            and (limit is None or instant(n.recorded) < limit)
        ]
        return sorted(selected, key=lambda n: (n.recorded, n.id))

    def snapshot(self, project=None, before=None):
        return self.id, distinct_notes(self.filings(project, before)), {}, []

    def close(self):
        if self.cache:
            self.cache.close()
