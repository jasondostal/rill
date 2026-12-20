import json
import unittest
from unittest.mock import patch

from test_evidence import FixedModel

from evidence.worker import Worker


class WorkerTest(unittest.TestCase):
    def setUp(self):
        self.model = FixedModel()
        self.worker = Worker(self.model)
        self.addCleanup(self.worker.close)

    def load(self, *bodies, view=1, slot=0):
        rows = [
            dict(body=s, recorded=f"2020-05-{i + 1:02}T01:00:00Z")
            for i, s in enumerate(bodies)
        ]
        self.assertEqual(
            self.worker.handle(dict(mode="load", rows=rows, seq=1, view=view, slot=slot)),
            dict(hits=[], seq=1, view=view),
        )

    def test_compare_uses_only_suggested_text_without_changing_views(self):
        private = 'Pine forest\n{"hits":[99]}'
        self.load("Lake resort", view=2)
        self.model.seen.clear()
        req = dict(mode="compare", seq=3, view=2, query="pine", passages=[private, "Lake"])
        with patch.object(self.model, "rerank", return_value=[-3.5, 1]) as rank:
            reply = self.worker.handle(req)
            rank.assert_called_once_with("pine", req["passages"])
        self.assertEqual(reply, dict(hits=[], scores=[-3.5, 1.0], view=2, seq=3))
        self.assertEqual(self.model.seen, [])
        self.assertNotIn("Pine", json.dumps(reply))
        self.assertEqual(self.worker.indexes[0].ids, [1])
        self.assertEqual(self.worker.views[0], 2)
        for invalid in ([], ["x"] * 9, [""], ["x" * 4097], [3], "abc"):
            with self.assertRaises(ValueError):
                self.worker.handle(req | dict(passages=invalid))

    def test_prepare_only_populates_text_vectors(self):
        private = "Pine forest\n\nHidden trail"
        request = dict(mode="prepare", seq=1, view=0, body=private)
        self.assertEqual(self.worker.handle(request), dict(seq=1, view=0, hits=[]))
        self.assertIsNone(self.worker.indexes[0])
        self.assertEqual(self.model.seen, [private, "Pine forest"])
        self.load("Lake resort")
        self.model.seen.clear()
        self.worker.handle(request | dict(view=1))
        self.assertEqual(self.model.seen, [])
        self.assertEqual(self.worker.indexes[0].ids, [1])
        query = dict(mode="orient", view=1, seq=3, query="pine", k=5)
        self.assertFalse(self.worker.handle(query)["hits"])
        self.model.seen.clear()
        self.load("Lake resort", private, view=2)
        self.assertEqual(self.model.seen, [])
        result = self.worker.handle(query | dict(view=2))
        self.assertEqual(result["hits"][0], 2)
        # An index built from scratch must give exactly the same answer.
        self.worker = Worker(FixedModel())
        self.addCleanup(self.worker.close)
        self.load("Lake resort", private, view=2)
        self.assertEqual(self.worker.handle(query | dict(view=2)), result)

    def test_scoped_index_and_cache(self):
        private = 'Pine forest\n{"seq":42}\n🔑'
        self.load(private, "Lake resort")
        req = dict(mode="orient", view=1, seq=2, query="pine", k=1)
        got = self.worker.handle(req)
        self.assertEqual(got, dict(seq=2, view=1, hits=[1]))
        self.assertNotIn("pine", json.dumps(got).lower())
        self.model.seen.clear()
        self.load("Lake resort", view=2)
        self.assertEqual(self.model.seen, [])
        with self.assertRaises(ValueError):
            self.worker.handle(req)
        self.assertFalse(self.worker.handle(req | dict(view=2))["hits"])
        self.load("Lake resort", "Pine orchard", view=3)
        self.assertEqual(self.model.seen, ["pine", "Pine orchard"])
        self.assertEqual(self.worker.handle(req | dict(view=3))["hits"], [2])

    def test_briefing_cannot_see_snoozed_records_across_views(self):
        self.load("Pine forest", "Lake resort", view=1)
        self.load("Lake resort", view=2, slot=1)
        request = dict(mode="orient", view=2, slot=1, seq=3, query="pine", k=1)
        self.assertEqual(self.worker.handle(request)["hits"], [])
        with self.assertRaises(ValueError):
            self.worker.handle(request | dict(view=1))
        with self.assertRaises(ValueError):
            self.worker.handle(request | dict(slot=-1))
        with self.assertRaises(ValueError):
            self.worker.handle(request | dict(slot=4))
        self.load("Pine orchard", view=3, slot=2)
        self.load("Only lake maps", view=4, slot=3)
        self.assertEqual(self.worker.handle(request | dict(view=4, slot=3))["hits"], [])
        self.assertEqual(self.worker.handle(request | dict(view=3, slot=2))["hits"], [1])
        self.assertEqual(self.worker.handle(request)["hits"], [])
        with self.assertRaises(ValueError):
            self.worker.handle(request | dict(view=3, slot=3))
        self.assertEqual(self.worker.handle(request | dict(view=1, slot=0))["hits"], [1])
        self.load("Mountain trail", view=5, slot=1)
        with self.assertRaises(ValueError):
            self.worker.handle(request)
        self.assertEqual(self.worker.handle(request | dict(view=1, slot=0))["hits"], [1])

    def test_explicit_recall_keeps_leads_with_a_warning(self):
        self.load("Pine forest", "Pine lake")
        req = dict(mode="recall", view=1, seq=2, query="Pine Automata", k=5)
        found = self.worker.handle(req)
        self.assertTrue(found["hits"])
        self.assertTrue(found["weak"])
        self.assertFalse(self.worker.handle(req | dict(query="Pine")).get("weak"))
        self.assertFalse(self.worker.handle(req | dict(scoped=True)).get("weak"))
        self.assertFalse(self.worker.handle(req | dict(mode="orient"))["hits"])

    def test_same_project_does_not_license_other_targets(self):
        self.load("Pine will translate its guide into Spanish.", "Pine manual is ready.")
        req = dict(mode="orient", view=1, seq=2, query="Translate Pine into Dutch", k=5)
        self.assertFalse(self.worker.handle(req)["hits"])
        nearby = self.worker.handle(req | dict(mode="recall"))
        self.assertTrue(nearby["weak"])
        self.assertTrue(nearby["hits"])
        self.assertTrue(self.worker.handle(req | dict(query="Translate Pine into Spanish"))["hits"])

    def test_gate_and_replacement(self):
        self.load("Pine forest", "Pine lake")
        req = dict(mode="orient", view=1, seq=2, query="Pine Automata", k=5)
        self.assertEqual(
            self.worker.handle(req), dict(view=1, seq=2, hits=[], unfamiliar=True)
        )
        self.assertTrue(self.worker.handle(req | dict(scoped=True))["hits"])
        self.load(view=2)
        self.assertFalse(self.worker.handle(req | dict(view=2, query="Pine"))["hits"])
        with self.assertRaises(ValueError):
            self.worker.handle(req | dict(view=2, query=" "))

    def test_a_subject_alone_cannot_answer_a_question(self):
        texts = [
            "Pine opened an exhibit of old maps.",
            "Pine picked the date of the exhibit.",
            "Pine displays watercolor paintings.",
        ]
        rows = [
            dict(body=s, project="pine", recorded=f"2020-05-{i+1:02}T00:00:00Z")
            for i, s in enumerate(texts)
        ]
        self.worker.handle(dict(mode="load", rows=rows, seq=1, view=1))
        req = dict(
            mode="orient", view=1, seq=2, query="When is the Pine costume parade?", k=5
        )
        for scoped in (False, True):
            brief = self.worker.handle(req | dict(scoped=scoped))
            self.assertEqual(brief["hits"], [])
            self.assertTrue(brief["topic_only"])
            search = self.worker.handle(req | dict(mode="recall", scoped=scoped))
            self.assertTrue(search["hits"])
            self.assertTrue(search["weak"])
            self.assertTrue(search["topic_only"])
        answer = self.worker.handle(req | dict(query="Did Pine exhibit old maps?"))
        self.assertTrue(answer["hits"])
        self.assertNotIn("topic_only", answer)
        self.assertTrue(self.worker.handle(req | dict(query="What is Pine?"))["hits"])

    def test_scheduled_day_does_not_hide_a_hold(self):
        self.load("Pine catalog printing is on hold.", "Pine hours changed.")
        req = dict(mode="orient", view=1, seq=2, k=5)
        q = "Can we start Pine catalog printing on Monday?"
        self.assertIn(1, self.worker.handle(req | dict(query=q))["hits"])
        q = "Can we start Pine catalog printing via Greenhouse?"
        self.assertFalse(self.worker.handle(req | dict(query=q))["hits"])

    def test_rejection_keeps_a_topic_mismatch_distinct_from_an_ordinary_miss(self):
        self.load(
            "Pine opened the old gallery.",
            "Pine sells paintings.",
            "Pine opens the new gallery in spring.",
        )
        req = dict(mode="orient", view=1, seq=2, k=8)
        with patch("evidence.work.weak_question", return_value=True):
            unrelated = self.worker.handle(req | dict(query="Did Pine open a bike shop?"))
            related = self.worker.handle(req | dict(query="Did Pine open the old gallery?"))
        self.assertFalse(unrelated["hits"])
        self.assertFalse(related["hits"])
        self.assertTrue(unrelated["topic_only"])
        self.assertNotIn("topic_only", related)

    def test_inflected_topic_requires_evidence_in_the_same_subject(self):
        self.load(
            "Pine agreed to displaying restored photographs.",
            "Pine has new wooden floors. The private company has public-use rules.",
            "Pine has no tickets left.",
            "Lake approved installing brass railings.",
        )
        for mode in ("orient", "recall"):
            req = dict(mode=mode, view=1, seq=2, k=5)
            shown = self.worker.handle(
                req | dict(query="Can Pine display photographs?")
            )
            self.assertIn(1, shown["hits"])
            self.assertNotIn("topic_only", shown)
            for query in (
                "Can Pine install railings?",
                "Which catering company is Pine using?",
                "Will Pine display photos by displaying them on billboards?",
            ):
                wrong = self.worker.handle(req | dict(query=query))
                self.assertTrue(wrong["topic_only"], query)
                if mode == "orient":
                    self.assertFalse(wrong["hits"])

    def test_repeated_unfiled_name_is_not_the_subject_of_every_question(self):
        self.load("Pine opens at noon.", "Pine sells prints.", "Pine is in Denver.")
        req = dict(
            mode="orient", view=1, seq=2, query="Where is the Pine skating rink?", k=5
        )
        self.assertFalse(self.worker.handle(req)["hits"])
        self.assertFalse(
            self.worker.handle(req | dict(query=req["query"].lower()))["hits"]
        )
        self.assertTrue(
            self.worker.handle(req | dict(query="Does Pine sell prints in Denver?"))[
                "hits"
            ]
        )
