"""Offline checks for the vector simulation. No model or database required."""

import json
import unittest

from eval_finding_recall import compare, evaluate


class Vector:
    def __init__(self, score):
        self.score = score

    def __matmul__(self, other):
        return self.score


class FindingRecallTest(unittest.TestCase):
    def setUp(self):
        self.notes = dict(a=Vector(.45), b=Vector(.4), c=Vector(.3), d=Vector(.2), e=Vector(.1))
        self.findings = [({"sources": ["b", "d"], "earlier": ["e"]}, Vector(.8)),
                         ({"sources": ["a"]}, Vector(.2))]

    def compare(self, targets):
        return {row["method"]: row for row in compare(self.notes, self.findings, Vector(1), targets)}

    def test_earlier_account_reachable_without_current_vote(self):
        rows = self.compare({"d", "e"})
        self.assertFalse(rows["notes"]["complete"])
        self.assertEqual(rows["selective"]["hits"], ["b", "d", "a"])
        self.assertFalse(rows["selective"]["complete"])
        self.assertTrue(rows["selective"]["reachable"])
        self.assertTrue(self.compare(set())["selective"]["unwanted"])

    def test_abstain_for_tie_missing_anchor_or_single_finding(self):
        self.findings[1] = ({"sources": ["a"]}, Vector(.79))
        self.assertIsNone(self.compare({"a"})["selective"]["finding"])
        self.findings[1] = ({"sources": ["a"]}, Vector(.1))
        self.findings[0] = ({"sources": ["d", "e"]}, Vector(.8))
        self.assertIsNone(self.compare({"a"})["selective"]["finding"])
        self.findings = self.findings[1:]
        self.assertIsNone(self.compare({"a"})["selective"]["finding"])

    def test_probe_alignment_and_no_output_text(self):
        packet = {"id": "replay:x", "notes": [{"id": k, "memory": "private note"} for k in self.notes]}
        draft = {"findings": [{"scope": "private scope", "text": "private finding", "sources": ["a"]}]}
        probes = {"packet_id": "replay:x", "cases": [{"query": "private question", "expected": ["d"]}]}

        def encode(texts):
            return [Vector(.2) for _ in texts]

        self.assertNotIn("private", json.dumps(evaluate(packet, draft, probes, encode)))
        probes["cases"][0]["expected"] = ["missing"]
        with self.assertRaises(ValueError):
            evaluate(packet, draft, probes, encode)
        probes["packet_id"] = "replay:y"
        with self.assertRaisesRegex(ValueError, "fingerprint"):
            evaluate(packet, draft, probes, encode)


if __name__ == "__main__":
    unittest.main()
