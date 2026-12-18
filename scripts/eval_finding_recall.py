"""Offline replay experiment comparing note vectors with semantic finding votes.

Use a checked replay draft, local model directory and private probes. This is
a vector-only comparison, independent of the live keyword and graph indexes.
"""

import argparse
from collections import Counter
import json
import os
from pathlib import Path

from dream_evidence import ROLES


def rank(query, rows):
    # Vectors are unit length. Preserve input order on ties.
    return sorted(((key, float(vector @ query)) for key, vector in rows.items()),
                  key=lambda item: -item[1])


def compare(notes, findings, query, targets):
    raw = rank(query, notes)
    ranked = rank(query, {i: vec for i, (_, vec) in enumerate(findings)})
    best, score = ranked[0]
    finding = findings[best][0]
    current = list(dict.fromkeys(finding["sources"] + finding.get("exceptions", []) +
                                 finding.get("contrary", [])))
    linked = set(current + finding.get("earlier", []))
    # Test whether the strongest interpretation beats the best raw note,
    # stands apart from its runner-up and has independent retrieval support.
    # With no runner-up we cannot measure separation.
    top = {key for key, _ in raw[:3]}
    selective = (len(ranked) > 1 and score > max(0, raw[0][1])
                 and score - ranked[1][1] > raw[0][1] - raw[2][1]
                 and bool(top.intersection(current)))
    for method, use in (("notes", False), ("nearest", True), ("selective", selective)):
        votes = {key: 1 / (60 + i) for i, (key, _) in enumerate(raw)}
        if use:
            for i, key in enumerate(current):
                votes[key] += 1 / (60 + i)
        hits = sorted(votes, key=votes.get, reverse=True)[:3]
        result = {"method": method, "hits": hits, "finding": best + 1 if use else None}
        if targets:
            reachable = set(hits) | (linked if use else set())
            result.update(complete=targets.issubset(hits), reachable=targets <= reachable,
                          unrelated=use and not targets.intersection(linked))
        else:
            result.update(unwanted=use)
        yield result


def evaluate(packet, draft, probes, encode):
    if not packet["id"].startswith("replay:") or probes["packet_id"] != packet["id"]:
        raise ValueError("expected probes for this replay fingerprint")
    notes = {n["id"]: n["memory"] for n in packet["notes"]}
    findings = draft["findings"]
    cases = probes["cases"]
    if len(notes) < 3 or not findings or not cases:
        raise ValueError("need at least three notes, a finding and a probe")
    for f in findings:
        if not f["sources"] or any(key not in notes for role in ROLES for key in f.get(role, [])):
            raise ValueError("draft cites a note outside this replay")
    for case in cases:
        if not case["query"].strip() or not set(case["expected"]).issubset(notes):
            raise ValueError("invalid question or unknown target ID")
    # Separate embedding batches. The probes and answer key cannot
    # influence the representations of the notes or findings.
    note_vectors = dict(zip(notes, encode(list(notes.values())), strict=True))
    texts = [f["scope"] + ". " + f["text"] for f in findings]
    pairs = list(zip(findings, encode(texts), strict=True))
    questions = encode([case["query"] for case in cases])
    totals = {}
    rows = []
    positions = {key: i for i, key in enumerate(notes, 1)}
    for i, (case, q) in enumerate(zip(cases, questions, strict=True), 1):
        for result in compare(note_vectors, pairs, q, set(case["expected"])):
            counts = totals.setdefault(result["method"], Counter())
            for key, value in result.items():
                if isinstance(value, bool):
                    counts[key] += int(value)
            result.update(case=i, hits=[positions[key] for key in result["hits"]])
            rows.append(result)
    positives = sum(bool(case["expected"]) for case in cases)
    return {"positive": positives, "negative": len(cases) - positives,
            "totals": totals, "results": rows}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("packet", "draft", "probes", "model-dir"):
        parser.add_argument("--" + name, type=Path, required=True)
    args = parser.parse_args()
    if not args.model_dir.is_dir():
        parser.error("--model-dir must be an installed Sentence Transformers directory")
    os.environ.update(HF_HUB_OFFLINE="1", TRANSFORMERS_OFFLINE="1", HF_HUB_DISABLE_TELEMETRY="1")
    from sentence_transformers import SentenceTransformer

    model = SentenceTransformer(str(args.model_dir.resolve()), local_files_only=True, trust_remote_code=False)

    def encode(texts):
        return model.encode(texts, normalize_embeddings=True, show_progress_bar=False)

    data = [json.loads(path.read_text()) for path in (args.packet, args.draft, args.probes)]
    print(json.dumps(evaluate(*data, encode), indent=2))


if __name__ == "__main__":
    main()
