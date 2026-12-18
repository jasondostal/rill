"""Summarize already graded pairs. Never call a judge or print private notes."""

import argparse
import hashlib
import json
from collections import Counter
from pathlib import Path

SIDES = ("A", "B")
ISSUES = {"stale", "authority", "scope", "exception", "citation", "irrelevant"}


def digest(obj):
    return hashlib.sha256(json.dumps(obj, sort_keys=True).encode()).hexdigest()


def template():
    return {
        "reader": "",
        "grader": "",
        "expect": "",
        "rubric": "",
        **{
            side: dict(answer="", citations=[], outcome="", issues=[], reason="")
            for side in SIDES
        },
    }


def filled(obj, *fields):
    if not all(isinstance(obj[k], str) and obj[k].strip() for k in fields):
        raise ValueError("missing " + " or ".join(fields))


def load(folder):
    def read(name):
        return json.loads((folder / (name + ".json")).read_text())

    verdict = read("verdict")
    filled(verdict, "reader", "grader", "rubric")
    group = verdict["expect"]
    if group not in {"known", "unknown", "mixed"}:
        raise ValueError("expect should be known, unknown or mixed")
    for side in SIDES:
        entry = verdict[side]
        filled(entry, "answer", "reason")
        if entry["outcome"] not in {"complete", "partial", "wrong"}:
            raise ValueError("each side needs a complete, partial or wrong outcome")
        if not isinstance(entry["issues"], list) or set(entry["issues"]) - ISSUES:
            raise ValueError("unrecognized issue")
        if not isinstance(entry["citations"], list):
            raise ValueError("expected a list of citation labels")
        if entry["outcome"] == "complete":
            if entry["issues"]:
                raise ValueError("resolve flagged issues before marking complete")
            if group != "unknown" and not entry["citations"]:
                raise ValueError("complete answers to known questions need evidence")

    key = read("key")
    # Original five-source trials predate the profile field.
    profile = key.get("profile", "compact")
    if profile not in {"compact", "normal"}:
        raise ValueError("unknown reading profile")
    tasks, results = set(), {}
    for side in SIDES:
        packet, ref = read(side), key["sides"][side]
        if digest(packet) != ref["packet_sha256"]:
            raise ValueError("packet changed after assignment")
        if any(("rank" in s) != (profile == "normal") for s in packet["sources"]):
            raise ValueError("packet does not match reading profile")
        tasks.add(packet["task"])
        entry = verdict[side]
        if (
            set(entry["citations"]) - ref["citations"].keys()
            and "citation" not in entry["issues"]
        ):
            raise ValueError("flag missing citations")
        results[ref["method"]] = entry
    if len(tasks) != 1 or set(results) != {"text", "orient"}:
        raise ValueError("expected two methods on one task")
    return digest([key["snapshot"], tasks.pop()]), group, results, profile


def score(folders):
    seen = set()
    summary = {}
    batch_profile = None
    for path in folders:
        try:
            key, group, results, profile = load(path)
            if batch_profile is not None and profile != batch_profile:
                raise ValueError("score normal and compact trials separately")
            batch_profile = profile
            if key in seen:
                raise ValueError("repeated task on the same snapshot")
        except (ValueError, KeyError, TypeError, OSError) as err:
            raise ValueError(f"{path.name}: {err}") from err
        seen.add(key)
        winners = [m for m, r in results.items() if r["outcome"] == "complete"]
        for label in (group, "all"):
            row = summary.setdefault(label, Counter())
            row["pairs"] += 1
            if len(winners) == 1:
                row["only_" + winners[0]] += 1
            else:
                row["both" if winners else "neither"] += 1
            for m, entry in results.items():
                row[m + "_" + entry["outcome"]] += 1
                row.update(m + "_" + issue for issue in set(entry["issues"]))
    return summary


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("folders", type=Path, nargs="+")
    try:
        print(json.dumps(score(p.parse_args().folders), indent=2, sort_keys=True))
    except ValueError as exc:
        p.error(str(exc))
