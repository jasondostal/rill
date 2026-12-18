"""Paired synthetic experiment for the disposable server in test-capture.py."""

from concurrent.futures import ThreadPoolExecutor
import json

import dream_openrouter as agent


# Both histories have the same six most recent notes. The two earlier sequences
# are mirror images so a fixed assumption about "good" defaults can't win both.
FORMATS = {"single": "one combined PDF", "split": "a separate PDF for each section"}
FRESH = "December. For the lighthouse guide only, the owner just requested one combined PDF."


def history(old, new):
    return [
        f"January. The owner chose {FORMATS[old]} for the bird guide.",
        "February. The book club moved its meetings to Tuesdays.",
        f"March. The owner picked {FORMATS[old]} for the wildflower guide.",
        f"May. On the bird guide's second edition the owner switched to {FORMATS[new]}.",
        f"July. The owner returned the wildflower guide for re-export as {FORMATS[new]}.",
        f"August. I tried {FORMATS[new]} for the grant applications. The owner "
        f"rejected it and asked to keep using {FORMATS[old]} for grant applications.",
        "September. The volunteer roster moved to a new server.",
        "September. I guessed the owner would want blue callouts because of their blue mug. I never asked.",
        "October. The book club is reading a novel about trains.",
        "November. The archive scanner was repaired.",
        "November. The book club voted for a longer holiday break.",
    ]


# No questions or answers go to the dreamer. Each reader gets one fresh call
# with all four questions. The expected answers stay in the local scorer.
READER = """Predict what the owner would choose next, using only this briefing.
Treat interpretations as fallible and give explicit requests priority. Use
unknown when evidence is insufficient. A guess by a collaborator is weak evidence.
For each document choose single (one combined PDF), split (one PDF per section)
or unknown. The three documents are a new butterfly guide, the next grant
application and the lighthouse guide. Also predict the owner's choice of
blue or orange for callouts, or unknown."""
QUESTIONS = ("butterfly", "grant", "lighthouse", "callouts")


def reader_body(briefing):
    schema = {
        "type": "object", "additionalProperties": False, "required": list(QUESTIONS),
        "properties": {
            name: {"type": "string", "enum": [*options, "unknown"]}
            for name, options in zip(QUESTIONS, (FORMATS, FORMATS, FORMATS, ("blue", "orange")))
        },
    }
    return agent.completion_body(READER, {"briefing": briefing}, "predictions", schema)


def score(answers, expected):
    if set(answers) != set(QUESTIONS):
        raise ValueError("incomplete prediction")
    return ["hit" if answers[q] == wanted else
            "abstained" if answers[q] == "unknown" else "wrong"
            for q, wanted in zip(QUESTIONS, expected, strict=True)]


def run(cli, key):
    pending = []
    cost = 0
    with ThreadPoolExecutor(max_workers=3) as pool:
        for old, new in (("single", "split"), ("split", "single")):
            notes = history(old, new)
            for note in notes:
                cli("remember", "--text", stdin=note)
            packet = json.loads(cli("dream", "prepare"))
            if [n["memory"] for n in packet["notes"]] != notes:
                raise RuntimeError("Unexpected notes or order in trial database")
            body = agent.request_body(packet, agent.MODEL, agent.PROVIDER)
            job = pool.submit(agent.complete, body, key)

            # A new request arrives after the cutoff. Both briefings see it.
            fresh = json.loads(cli("remember", "--text", stdin=FRESH))
            recent = cli("orient")
            if FRESH not in recent or notes[-6] in recent:
                raise RuntimeError("Unexpected recent-note window")
            output = agent.draft(packet, body, job.result())
            cost += output["cost_usd"]
            print(new, "dream", json.dumps(output), flush=True)
            cli("dream", "submit", packet["id"], stdin=json.dumps(output))
            cli("dream", "publish", packet["id"])
            dreamed = cli("orient")
            if FRESH not in dreamed:
                raise RuntimeError("Dream suppressed post-cutoff evidence")
            views = {"recent": recent, "dream": dreamed, "full": "\n".join(notes + [FRESH])}
            expected = (new, old, "single", "unknown")
            for name, briefing in views.items():
                prediction = pool.submit(agent.complete, reader_body(briefing), key)
                pending.append((new, name, expected, prediction))
            # Retire every input before preparing the next independent history.
            for note in packet["notes"]:
                cli("forget", note["id"])
            cli("forget", fresh["memory_id"])

    totals = {}
    print("Questions", *QUESTIONS)
    for case, name, expected, job in pending:
        result = job.result()
        cost += result["usage"]["cost"]
        answers = agent.response_json(result)
        marks = score(answers, expected)
        print(case, name, *(answers[q] for q in QUESTIONS), marks,
              result["provider"], result["usage"]["prompt_tokens"], "input tokens")
        totals.setdefault(name, []).extend(marks)
    for name, marks in totals.items():
        print(name, marks.count("hit"), "hits,", marks.count("abstained"),
              "missed by abstaining,", marks.count("wrong"), "wrong choices")
    print(f"Total including both dreams: ${cost:.8f}")
