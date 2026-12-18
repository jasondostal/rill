"""Blind discovery tests for test-capture.py's disposable database."""

from dataclasses import dataclass
import json

import dream_openrouter as agent
from dream_evidence import ROLES
from eval_dream import FRESH, history


COLLECTIONS = [
    "January. In the stamp catalog, the owner picked the mockup with every stamp attribute visible in each row.",
    "February. The garden log now exports CSV files.",
    "March. For the record collection, the owner chose to show all twelve fields in the list.",
    "June. The volunteer roster moved to a new server.",
    "August. Back in the stamp catalog, the owner asked to show just the year and name until a row is opened.",
    "September. Someone suggested switching the garden log to a document database. No decision yet.",
    "October. In the record collection, the owner moved everything except title and artist to a side panel.",
    "November. The owner rejected a side panel for the stock audit. Staff compare every quantity across rows.",
    "December. The garden log's backup was restored successfully.",
]


@dataclass(frozen=True)
class Evidence:
    kind: str
    sources: tuple
    earlier: tuple = ()
    exceptions: tuple = ()
    contrary: tuple = ()


def histories():
    # These keys stay in the scorer. No topic, question or answer goes into
    # the model request beyond what the original notes themselves reveal.
    for old, new in (("single", "split"), ("split", "single")):
        exception = FRESH if old == "single" else FRESH.replace("one combined PDF", "a PDF per section")
        yield new, history(old, new) + [exception], [Evidence("change", (4, 5), (1, 3), (12,))]
    yield "collections", COLLECTIONS, [Evidence("change", (5, 7), (1, 3), (8,))]
    yield "accounts", [
        "I assumed the owner had cancelled Saturday's pottery lesson.",
        "The manager says the only key to locker 15 is still in the reception drawer.",
        "The owner corrected me. Saturday's pottery lesson was never cancelled. I misread the calendar.",
        "For that same shift the caretaker insists the only key to locker 15 was in his pocket the entire time. We cannot verify either account.",
    ], [Evidence("correction", (3,), (1,)), Evidence("conflict", (2,), contrary=(4,))]
    yield "context", [
        "For a rehearsal in the small hall, the director rented a pair of microphones.",
        "For a performance in the large hall, the director rented eight microphones.",
        "The following month, the director rented eight microphones for a rehearsal in the large hall.",
        "An older receipt, filed today, shows the director rented a pair of microphones for a performance in the small hall.",
    ], [Evidence("relationship", (1, 2, 3, 4))]
    guess = "I guessed that the owner wants blue callouts because of their blue mug. I never asked."
    yield "abstain", [guess, guess, "I repeated my own guess in the handoff. No one has checked."], []


def signature(finding, positions):
    roles = [tuple(sorted(positions[i] for i in finding.get(field, []))) for field in ROLES]
    # Either account may appear first in an unresolved conflict.
    if finding["kind"] == "conflict" and roles[0] > roles[3]:
        roles[0], roles[3] = roles[3], roles[0]
    return Evidence(finding["kind"], *roles)


def run(cli, key):
    total = passed = retrieved = 0
    cost = 0
    for name, notes, expected in histories():
        ids = [json.loads(cli("remember", "--text", stdin=text))["memory_id"] for text in notes]
        packet = json.loads(cli("dream", "prepare"))
        visible = [(n["id"], n["memory"]) for n in packet["notes"]]
        unique = [(i, t) for j, (i, t) in enumerate(zip(ids, notes)) if t not in notes[:j]]
        if visible != unique or len(packet["inputs"]) != len(ids):
            raise RuntimeError("Refusing to send unexpected evidence")
        body = agent.request_body(packet, agent.MODEL, agent.PROVIDER)
        output = agent.draft(packet, body, agent.complete(body, key))
        cost += output["cost_usd"]
        positions = {i: n for n, i in enumerate(ids, 1)}
        actual = []
        for finding in output["findings"]:
            evidence = signature(finding, positions)
            actual.append(evidence)
            print(name, evidence, finding["scope"], finding["text"], flush=True)
        # Check the server's own schema and citation validation before scoring.
        review = json.loads(cli("dream", "submit", packet["id"], stdin=json.dumps(output)))
        assert not review["published"]
        assert [signature(f, positions) for f in review["output"]["findings"]] == actual
        matched = all(target in actual for target in expected) if expected else not actual
        total += 1
        if name in ("single", "split"):
            # Measure ranking even when a draft has extra or missing citations.
            # Publication here is confined to the disposable synthetic instance.
            cli("dream", "publish", packet["id"])
            recall = json.loads(cli("recall", "guide", "--k", "3", "--explain", "--json"))
            top = [positions[m["id"]] for m in recall["memories"]]
            retrieved += set(top) == {4, 5, 12}
            print(name, "guide top three", top, "findings", len(recall.get("findings", [])))
        passed += matched
        print(name, "PASS" if matched else "MISS", "expected", expected, flush=True)
        for i in ids:
            cli("forget", i)
    print(f"Exact target citations {passed}/{total}. Guide top three {retrieved}/2. Total USD {cost:.8f}")
    if passed != total or retrieved != 2:
        raise SystemExit("Inspect the discrepancies above. No automatic retry.")
