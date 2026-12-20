"""Private child of the experimental Go server. All transport is over pipes.

The server chooses the visible rows. Only one-based positions inside that
view or scores for supplied passages go back to Go. No provider calls, file
names from queries or record IDs.
"""

import argparse
import json
import os
import sqlite3
import sys
from pathlib import Path

from .client import rank_sources
from .index import Index, Note, encode
from .models import MiniLM
from .preferences import check_earlier_sources
from .repeats import distinct
from .search import TASK_CHARS


class Worker:
    def __init__(self, model):
        self.model = model
        # General recall and task context each have one additional slot
        # for filtered reads. Only the server chooses the visible rows.
        self.indexes = [None] * 4
        self.views = [None] * len(self.indexes)
        self.vectors = sqlite3.connect(":memory:")

    def close(self):
        for index in self.indexes:
            if index is not None:
                index.close()
        self.vectors.close()

    def handle(self, req):
        mode, view = req["mode"], req["view"]
        reply = {"seq": req["seq"], "view": view, "hits": []}
        if mode == "compare":
            # An ephemeral batch of already eligible text. Never retain
            # the query or turn the interpretations into indexed originals.
            passages, query = req["passages"], req["query"]
            if (
                not isinstance(query, str)
                or not 1 <= len(query.strip()) <= 2000
                or not isinstance(passages, list)
                or not 1 <= len(passages) <= 8
                or not all(isinstance(p, str) and 1 <= len(p) <= 4096 for p in passages)
            ):
                raise ValueError("invalid comparison")
            reply["scores"] = [float(s) for s in self.model.rerank(query, passages)]
            return reply
        if mode == "prepare":
            # Cache by text only. This must never append to an index or
            # confer a position in any project or historical search view.
            note = Note(0, req["body"], "")
            encode(self.model, [note.body, note.lead], self.vectors)
            return reply
        slot = req.get("slot", 0)
        if not isinstance(slot, int) or not 0 <= slot < len(self.indexes):
            raise ValueError("invalid slot")
        index = self.indexes[slot]
        if mode == "load":
            notes = [Note(i, **r) for i, r in enumerate(req["rows"], 1)]
            fresh = Index(distinct(notes), self.model, cache=self.vectors)
            if index is not None:
                index.close()
            self.views[slot], self.indexes[slot] = view, fresh
            return reply

        if index is None or view != self.views[slot]:
            raise ValueError("unknown view")
        query = req["query"]
        if not 1 <= len(query.strip()) <= 2000:
            raise ValueError("invalid query")
        strategy = "dated" if mode == "recall" else "nearby"
        hits, names, weak, only = rank_sources(
            index,
            (),
            query,
            mode,
            req.get("scoped", False),
            strategy,
            TASK_CHARS,
            req["k"],
        )
        reply["hits"] = [h.id for h in hits]
        if only:
            reply["topic_only"] = True
        if mode == "recall" and weak:
            reply["weak"] = True
        source = next((h.id for h in hits if h.via == "naming source"), None)
        if source is not None and mode == "orient":
            reply["naming"] = source
        for hit in hits:
            if (
                hit.via == "shared application identifier"
                and hit.related_to is not None
            ):
                reply["identifier"] = [hit.id, hit.related_to]
                break
        if mode == "recall" and "identifier" not in reply:
            earlier = check_earlier_sources(index, query, hits)
            if earlier:
                reply["check_earlier"] = earlier
        if names:
            reply["unfamiliar"] = True
        return reply


def main():
    args = argparse.ArgumentParser(description=__doc__)
    args.add_argument("--models", type=Path, required=True)
    options = args.parse_args()
    os.umask(0o077)
    worker = Worker(MiniLM(options.models))
    try:
        for line in sys.stdin.buffer:
            out = worker.handle(json.loads(line))
            print(json.dumps(out), flush=True)
    finally:
        worker.close()


if __name__ == "__main__":
    main()
