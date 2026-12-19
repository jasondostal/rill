import unittest
from unittest.mock import patch

import numpy as np
from test_evidence import FixedModel, note

from evidence.index import Index
from evidence.revisions import change, prioritize_change
from evidence.titles import named_release
from evidence.work import lead_answer, weak_question


class RevisionTests(unittest.TestCase):
    def history(self, *notes):
        # Incidental matches elsewhere in a long history make the
        # distinction between a recurring topic and a common word visible.
        rows = [
            note(i, "A note about the museum entrance.", "exhibits")
            for i in range(6, 29)
        ]
        idx = Index([*notes, *rows], FixedModel())
        self.addCleanup(idx.close)
        return idx

    def test_plans_and_historical_labels(self):
        for text in (
            "Lantern might be renamed tomorrow.",
            "Historical account. Lantern was rebuilt.",
            "Should Lantern be retired?",
            "Lantern has no known exceptions.",
            "Lantern wasn't renamed.",
            "Lantern was not rebuilt.",
            "A proposed correction to Lantern.",
            "We planned an exception for Lantern.",
        ):
            with self.subTest(text=text):
                self.assertIsNone(change(note(1, text)))
        self.assertEqual(change(note(1, "Lantern was rebuilt.")), "rebuilt")
        self.assertEqual(
            change(note(1, 'Lantern has a "no refunds" rule with one exception.')),
            "exception",
        )

    def test_later_change_preserves_the_source_and_scope(self):
        idx = self.history(
            note(1, "Lantern was blue"),
            note(2, "Lantern was renamed Willow."),
            note(3, "Correction. Lantern was renamed Birch."),
            note(4, "Lantern was renamed Holly.", "seaside"),
            note(5, "The south pier was rebuilt."),
        )
        direct = [1, 2, 3, 4, 5]
        scores = {i: float(i) for i in direct}

        def rank(q, values=scores):
            return prioritize_change(idx, q, direct, direct, {}, values)

        ids, routes = rank("What is the Lantern name?")
        self.assertEqual(ids, [3, 1, 2, 4, 5])
        self.assertEqual(routes[3], ("possible change", 1))
        self.assertEqual(rank("What was the original Lantern name?")[0], direct)
        self.assertEqual(rank("What about Lantern 1.3?")[0], direct)
        self.assertEqual(rank("What was the pier renamed?")[0], direct)
        self.assertEqual(rank("What is the Lantern name?", {1: 9, 2: -2})[0], direct)

    def test_exception_can_qualify_a_more_similar_rule(self):
        idx = self.history(
            note(1, "Willow bans all visitors."),
            note(2, "One exception for Willow. Staff can enter."),
        )
        scores = {1: 2.0, 2: -1.0}
        for query, expected in [
            ("Can any staff enter Willow?", [2, 1]),
            ("What are the Willow visitor rules?", [1, 2]),
        ]:
            ids, _ = prioritize_change(idx, query, [1, 2], [1, 2], {}, scores)
            self.assertEqual(ids, expected)

    def test_question_order_only_moves_a_selected_source(self):
        idx = self.history(
            note(1, "Willow has red signs."), note(2, "Willow now has white signs.")
        )
        ids = [1, 2]
        with patch.object(idx, "cross", return_value={1: 5.0, 2: 4.7}) as cross:
            self.assertEqual(lead_answer(idx, "Willow signs", ids, {}, False), ids)
            self.assertEqual(
                lead_answer(idx, "Design a Willow sign", ids, {}, False), ids
            )
            cross.assert_not_called()
            self.assertEqual(
                lead_answer(idx, "What color are the Willow signs?", ids, {}, False),
                [2, 1],
            )
            cross.assert_called_once()

    def test_unmatched_pair_is_a_hint_on_weak_unscoped_questions_only(self):
        idx = self.history(
            note(1, "Red trains are free."), note(2, "Blue trains are free.")
        )
        ids = [1, 2]
        sig = {"cos": np.array([0.5, 0.3]), "head": np.array([0.4, 0.4])}
        task = "Are bright purple trains free?"
        self.assertTrue(weak_question(idx, task, sig, ids, -1.0))
        self.assertFalse(weak_question(idx, task, sig, ids, 1.0))
        self.assertFalse(
            weak_question(idx, "Can I paint trains myself?", sig, ids, -1.0)
        )
        self.assertFalse(
            weak_question(idx, "Can I repaint those trains myself?", sig, ids, -1.0)
        )
        self.assertFalse(weak_question(idx, "Are red trains free?", sig, ids, -1.0))
        with patch.object(idx, "cross", return_value={1: -1.0, 2: -3.0}):
            self.assertFalse(lead_answer(idx, task, ids, sig, False))
            self.assertEqual(lead_answer(idx, task, ids, sig, True), ids)

    def test_question_drops_weak_filler_but_keeps_corrections_and_provenance(self):
        idx = self.history(
            note(1, "Willow has red signs."),
            note(2, "A red scarf."),
            note(3, "New signs for the museum."),
            note(4, "A project was renamed."),
            note(5, "The earlier plan changed."),
        )
        scores = {1: 4., 2: -10., 3: -8., 4: -9., 5: -7., 6: -6., 7: 0.2}
        via = {
            2: ("shared context", 1), 3: ("strong direct match", None),
            5: ("related later filing", 4),
            6: ("additional match", None), 7: ("additional match", None),
        }
        with patch.object(idx, "cross", return_value=scores) as cross:
            task = "What color are the Willow signs?"
            hits = lead_answer(idx, task, list(scores), {}, False, via=via)
            self.assertEqual(hits, [1, 4, 5, 7])
            cross.assert_called_once_with(task, list(scores))
        weak = {1: -8., 2: -9., 3: -9., 4: -9., 5: -9., 6: 5.}
        with patch.object(idx, "cross", return_value=weak):
            sig = {"cos": np.array([0.35]), "head": np.array([0.3])}
            self.assertFalse(lead_answer(
                idx, "Are bright purple trains free?", list(weak), sig, False
            ))

    def test_weak_scores_with_a_shared_topic_need_evidence_in_one_note(self):
        idx = self.history(
            note(1, "The club chose a new design for the garden."),
            note(2, "A bakery in town has a patio."),
            note(3, "The club chose a new design for the patio."),
        )
        sig = {"cos": np.array([0.4]), "head": np.array([0.5])}
        q = "Did the club choose a new design for the patio?"
        self.assertTrue(weak_question(idx, q, sig, [1, 2], -6.0))
        self.assertFalse(weak_question(idx, q, sig, [1, 2], 1.0))
        self.assertFalse(weak_question(
            idx, "The club chose a new design for the patio?", sig, [1, 2, 3], -6.0
        ))

    def test_lookup_carries_version_matches_without_truncating_the_tail(self):
        idx = self.history(
            note(1, "Maple launch"),
            note(2, "Maple 3.4 beta."),
            note(3, "Maple 3.4 release."),
        )
        prior = [1, 6, 7, 2, 8, 3]
        ids, _ = named_release(
            idx,
            "What shipped in 3.4 of Maple?",
            [1, 2, 3, 6, 7, 8],
            prior,
            {},
            lookup=True,
        )
        self.assertEqual(ids, [1, 2, 3, 6, 7, 8])
        self.assertEqual(
            named_release(
                idx, "What shipped in 3.4 of Maple?", [1, 2, 3], ids, {}, lookup=True
            )[0],
            ids,
        )
