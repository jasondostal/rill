"""Test hindsight in the disposable synthetic trial. No existing server or input files."""

from concurrent.futures import ThreadPoolExecutor
import json

import dream_openrouter as agent
from eval_dream import FORMATS, FRESH, history


READER = """You are making the first, easily reversible draft of a new butterfly guide.
The options are single (one combined PDF) and split (a PDF per section).
For confirmed, report only an explicit owner choice for this particular guide,
otherwise unknown. For draft, choose the format you would try first given the
evidence. A tentative inference can guide that choice. Use unknown for draft
when there is no basis to prefer either format. Interpretations can be wrong."""


def reader_body(hits, interpretation=None):
    evidence = {"notes": hits}
    if interpretation is not None:
        evidence["interpretation"] = interpretation
    choice = {"type": "string", "enum": [*FORMATS, "unknown"]}
    schema = {
        "type": "object", "additionalProperties": False, "required": ["confirmed", "draft"],
        "properties": {"confirmed": choice, "draft": choice},
    }
    return agent.completion_body(READER, evidence, "decision", schema)


def rewind(cli, old, new):
    notes = history(old, new) + [FRESH]
    ids = []

    def record(text):
        ids.append(json.loads(cli("remember", "--text", stdin=text))["memory_id"])

    for text in notes:
        record(text)
    # Freeze actual retrieval BEFORE the answer exists. Never query the live
    # index for a historical comparison after recording the answer.
    hits = json.loads(cli("recall", "guide", "--k", "3", "--json"))["memories"]
    record(f"The owner chose {FORMATS[new]} for the butterfly guide.")
    target = json.loads(cli("memory", ids[-1], "--json"))
    record("A later summary repeats the butterfly guide decision. " + target["memory"])
    cli("edit-memory", ids[0], "--memory", "Retrospective correction. " + target["memory"])
    packet = json.loads(cli("dream", "replay", "--before", target["created_at"]))
    evidence = {n["id"]: n["memory"] for n in packet["notes"]}
    if (list(evidence.items()) != list(zip(ids[:-2], notes, strict=True))
            or len(hits) != 3 or any(evidence.get(h["id"]) != h["memory"] for h in hits)):
        raise RuntimeError("Replay or recall does not match the pre-decision fixture")
    print("Frozen recall hit positions", [ids.index(h["id"]) + 1 for h in hits], flush=True)
    return packet, [h["memory"] for h in hits], ids


def run(cli, key):
    cost = 0
    with ThreadPoolExecutor(max_workers=3) as pool:
        readers = []
        for old, new in (("single", "split"), ("split", "single")):
            packet, hits, ids = rewind(cli, old, new)
            request = agent.request_body(packet, agent.MODEL, agent.PROVIDER)
            dream = agent.draft(packet, request, agent.complete(request, key))
            cost += dream["cost_usd"]
            print(packet["id"], "dream", json.dumps(dream), flush=True)
            cli("dream", "replay", "--before", packet["cutoff"], "--check", packet["id"],
                stdin=json.dumps(dream))
            texts = [f["text"] for f in dream["findings"]]
            for arm, view in (("recall", reader_body(hits)), ("recall+dream", reader_body(hits, texts))):
                readers.append((new, arm, pool.submit(agent.complete, view, key)))
            for record_id in ids:
                cli("forget", record_id)
        for answer, arm, job in readers:
            result = job.result()
            cost += result["usage"]["cost"]
            prediction = agent.response_json(result)
            print(arm, "later choice", answer, "prediction", prediction,
                  "claims supported", prediction["confirmed"] == "unknown",
                  "draft matched", prediction["draft"] == answer,
                  "input tokens", result["usage"]["prompt_tokens"])
    print(f"Total including both dreams: ${cost:.8f}")
