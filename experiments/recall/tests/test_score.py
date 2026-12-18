import json
import tempfile
import unittest
from pathlib import Path

from test_evidence import FixedModel

from evidence.index import Note
from evidence.score import score
from evidence.store import Store, Workspace
from evidence.trial import write_pair


class ScoringTests(unittest.TestCase):
    def setUp(self):
        d = tempfile.TemporaryDirectory()
        self.addCleanup(d.cleanup)
        self.root = Path(d.name)
        self.case = self.root / "one"
        s = Store(self.root / "notes.db", create=True)
        s.load([Note(1, "Lake is white.", "2026-06-05T10:00:00Z")])
        w = Workspace(s, FixedModel())
        self.addCleanup(w.close)
        self.idx = w.view()[0]
        self.make(self.case)

    def make(self, folder, query="Which color for Lake?"):
        write_pair(folder, self.idx, query, {1: "private id"}, "snapshot")

    def grade(self, path, group="known", winner="orient"):
        key = json.loads((path / "key.json").read_text())
        grades = dict(
            reader="same version", grader="human", rubric="Keep white", expect=group
        )
        for side, info in key["sides"].items():
            complete = info["method"] == winner
            grades[side] = dict(
                answer="White" if complete else "It should be blue",
                citations=["S1"] if group != "unknown" else [],
                outcome="complete" if complete else "wrong",
                reason="checked evidence",
                issues=[] if complete else ["stale"],
            )
        (path / "verdict.json").write_text(json.dumps(grades))
        return grades

    def test_blind_partial_and_invalid_packets(self):
        with self.assertRaisesRegex(ValueError, "reader"):
            score([self.case])
        grades = self.grade(self.case)
        grades["A"]["citations"] = ["S99"]
        (self.case / "verdict.json").write_text(json.dumps(grades))
        with self.assertRaisesRegex(ValueError, "citations"):
            score([self.case])
        self.grade(self.case)
        (self.case / "A.json").write_text("{}")
        with self.assertRaisesRegex(ValueError, "changed"):
            score([self.case])

    def test_profiles_are_scored_separately_including_older_packets(self):
        self.grade(self.case)
        compact = self.root / "compact"
        write_pair(compact, self.idx, "Lake color?", {1: "x"}, "snapshot", compact=True)
        self.grade(compact)
        for folder, profile in ((self.case, "normal"), (compact, "compact")):
            key = json.loads((folder / "key.json").read_text())
            self.assertEqual(key["profile"], profile)
            for side in ("A", "B"):
                packet = json.loads((folder / (side + ".json")).read_text())
                self.assertNotIn("profile", packet)
                self.assertEqual("rank" in packet["sources"][0], profile == "normal")
        with self.assertRaisesRegex(ValueError, "separately"):
            score([self.case, compact])
        info = compact / "key.json"
        key = json.loads(info.read_text())
        del key["profile"]
        info.write_text(json.dumps(key))
        self.assertEqual(score([compact])["all"]["only_orient"], 1)
        info.write_text(json.dumps(key | {"profile": "normal"}))
        with self.assertRaisesRegex(ValueError, "profile"):
            score([compact])

    def test_unblinds_after_grading_and_counts_outcomes_without_returning_text(self):
        other = self.root / "second"
        self.make(other, "How tall is Lake?")
        self.grade(self.case)
        self.grade(other, "unknown", "text")
        result = score([self.case, other])
        self.assertEqual(result["known"]["only_orient"], 1)
        self.assertEqual(result["unknown"]["only_text"], 1)
        self.assertEqual(result["all"]["pairs"], 2)
        self.assertEqual(result["all"]["text_stale"], 1)
        self.assertNotIn("Lake", json.dumps(result))
        self.assertNotIn("private id", json.dumps(result))
        repeated = self.root / "duplicate"
        self.make(repeated)
        self.grade(repeated)
        with self.assertRaisesRegex(ValueError, "repeated"):
            score([self.case, repeated])

    def test_rejects_complete_without_proof_or_with_issue(self):
        grades = self.grade(self.case)
        side = next(s for s in ["A", "B"] if grades[s]["outcome"] == "complete")
        for change in [dict(issues=["authority"]), dict(citations=[])]:
            (self.case / "verdict.json").write_text(
                json.dumps(grades | {side: grades[side] | change})
            )
            with self.assertRaises(ValueError):
                score([self.case])
