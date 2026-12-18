"""Offline checks for the optional OpenRouter experiment."""

import json
import unittest

import dream_openrouter as agent
import eval_dream as evaluation
import eval_replay
import eval_discovery


class DreamTest(unittest.TestCase):
    def setUp(self):
        self.packet = {
            "sections": ["preferences"],
            "notes": [
                {"id": "memory:one", "memory": "First.", "origin": "private-caller"},
                {"id": "memory:two", "memory": "Second."},
            ],
        }
        self.body = agent.request_body(self.packet, "test/model", "chosen")
        self.finding = {"section": "preferences", "kind": "conflict", "scope": "test", "text": "Maybe.",
                        "earlier": [], "exceptions": [],
                        "sources": ["n2"], "contrary": ["n1"]}

    def reply(self, findings):
        content = json.dumps({"model": "invented", "cost_usd": 99, "findings": findings})
        return {"model": "test/model", "provider": "Chosen",
                "usage": {"cost": 0.001, "prompt_tokens": 30, "completion_tokens": 20},
                "choices": [{"finish_reason": "stop", "message": {"content": content}}]}

    def test_routing_and_evidence(self):
        self.assertEqual(self.body["model"], "test/model")
        self.assertEqual(self.body["provider"], {
            "only": ["chosen"], "allow_fallbacks": False, "require_parameters": True,
            "data_collection": "deny", "zdr": True,
        })
        self.assertNotIn("memory:one", json.dumps(self.body))
        self.assertNotIn("private-caller", json.dumps(self.body))
        with self.assertRaises(ValueError):
            agent.request_body({"notes": []}, "test/model", "chosen")

    def test_citations_and_metadata(self):
        result = agent.draft(self.packet, self.body, self.reply([self.finding]))
        self.assertEqual(result["findings"][0]["sources"], ["memory:two"])
        self.assertEqual(result["findings"][0]["contrary"], ["memory:one"])
        self.assertEqual(result["model"], "test/model")
        self.assertEqual(result["cost_usd"], 0.001)
        self.assertEqual(json.loads(result["settings"])["provider"], "Chosen")
        self.assertEqual(agent.draft(self.packet, self.body, self.reply([]))["findings"], [])

    def test_discovery_keeps_questions_and_identities_local(self):
        packet = self.packet | {"instructions": "Hidden question", "expected": ["answer"]}
        for n in packet["notes"]:
            n["author"] = "private-writer"
        body = agent.request_body(packet, "test/model", "chosen")
        sent = json.loads(body["messages"][1]["content"])
        self.assertEqual(set(sent), {"sections", "notes"})
        self.assertEqual([n["writer"] for n in sent["notes"].values()], ["w1", "w1"])
        self.assertNotIn("private-writer", json.dumps(body))
        self.assertNotIn("Hidden question", json.dumps(body))
        for name, notes, _ in eval_discovery.histories():
            packet = {"sections": ["preferences"], "notes": [{"memory": text} for text in notes]}
            actual = agent.request_body(packet, "test/model", "chosen")
            self.assertEqual(actual["messages"][0], body["messages"][0], name)
            self.assertEqual(json.loads(actual["messages"][1]["content"])["notes"],
                             {f"n{i}": note for i, note in enumerate(packet["notes"], 1)})
        for hint in ("guide", "catalog", "panel", "microphone", "locker", "callout", "pictogram", "recipe", "toolbar"):
            self.assertNotIn(hint, agent.PROMPT.lower())

    def test_discovery_roles(self):
        self.packet["notes"].append({"id": "memory:three", "memory": "Third."})
        finding = self.finding | {"kind": "change", "earlier": ["n1"], "exceptions": ["n3"], "contrary": []}
        body = agent.request_body(self.packet, "test/model", "chosen")
        out = agent.draft(self.packet, body, self.reply([finding]))["findings"][0]
        self.assertEqual(out["earlier"], ["memory:one"])
        self.assertEqual(out["sources"], ["memory:two"])
        self.assertEqual(out["exceptions"], ["memory:three"])
        self.assertEqual(out["contrary"], [])
        pos = {"memory:one": 1, "memory:two": 2, "memory:three": 3}
        correct = eval_discovery.Evidence("change", (2,), (1,), (3,))
        self.assertEqual(eval_discovery.signature(out, pos), correct)
        out["earlier"], out["sources"] = out["sources"], out["earlier"]
        self.assertNotEqual(eval_discovery.signature(out, pos), correct)

    def test_cross_project_labels(self):
        self.packet["projects"] = ["private-one", "private-two"]
        for note, name in zip(self.packet["notes"], self.packet["projects"]):
            note["project"] = name
        body = agent.request_body(self.packet, "test/model", "chosen")
        self.assertNotIn("private-", json.dumps(body))
        notes = json.loads(body["messages"][1]["content"])["notes"]
        self.assertNotEqual(notes["n1"]["project"], notes["n2"]["project"])

    def test_bad_citation_or_truncation(self):
        self.finding["sources"] = ["n3"]
        with self.assertRaises(KeyError):
            agent.draft(self.packet, self.body, self.reply([self.finding]))
        result = self.reply([])
        result["choices"][0]["finish_reason"] = "length"
        with self.assertRaisesRegex(ValueError, "token limit"):
            agent.draft(self.packet, self.body, result)


class EvaluationTest(unittest.TestCase):
    def test_reader_uses_identical_raw_evidence(self):
        hits = ["One", "Two"]
        raw = eval_replay.reader_body(hits)
        combined = eval_replay.reader_body(hits, ["Hypothesis"])
        self.assertEqual(raw["messages"][0], combined["messages"][0])
        self.assertEqual(raw["response_format"], combined["response_format"])
        for body in (raw, combined):
            self.assertEqual(json.loads(body["messages"][1]["content"])["notes"], hits)
        self.assertNotIn("Hypothesis", json.dumps(raw))

    def test_mirrored_history_and_blind_prompt(self):
        a = evaluation.history("single", "split")
        b = evaluation.history("split", "single")
        self.assertNotEqual(a[:-5], b[:-5])
        self.assertEqual(a[-5:], b[-5:])
        packet = {"notes": [{"memory": note} for note in a], "sections": ["preferences"]}
        request = json.dumps(agent.request_body(packet, "test/model", "chosen"))
        self.assertNotIn("butterfly", request)
        self.assertNotIn("lighthouse", request)
        self.assertIn("butterfly", json.dumps(evaluation.reader_body("history")))

    def test_score_distinguishes_abstention_from_invention(self):
        key = ("split", "single", "single", "unknown")
        answers = dict(zip(evaluation.QUESTIONS, key))
        self.assertEqual(evaluation.score(answers, key), ["hit"] * 4)
        answers.update(grant="unknown", callouts="blue")
        self.assertEqual(evaluation.score(answers, key), ["hit", "abstained", "hit", "wrong"])
        del answers["grant"]
        with self.assertRaises(ValueError):
            evaluation.score(answers, key)


if __name__ == "__main__":
    unittest.main()
