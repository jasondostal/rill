import unittest
from unittest.mock import patch

import numpy as np
from test_evidence import FixedModel, note
from evidence.client import rank_sources
from evidence.index import Index
from evidence.preferences import check_earlier_sources, preference_order
from evidence.work import weak_question


class PreferenceTests(unittest.TestCase):
    def index(self, *rows):
        idx = Index(list(rows), FixedModel())
        self.addCleanup(idx.close)
        return idx

    def test_a_later_match_can_flag_one_earlier_source_without_moving_it(self):
        a = note(1, "Rey prefers blue boats on Lake Atlas.")

        def check(text, query="Lake Atlas boats", project="lake"):
            b = note(2, text, project)
            idx = self.index(a, b)
            hits = [b, a]
            result = check_earlier_sources(idx, query, hits)
            self.assertEqual(hits, [b, a])
            self.assertEqual(check_earlier_sources(idx, query, [a, b]), [])
            return result

        change = "Rey now wants white boats on Lake Atlas."
        self.assertEqual(check(change), [1])
        self.assertEqual(check(change, project="elsewhere"), [])
        self.assertEqual(
            check(change, query="Which boats did Rey want originally on Lake Atlas?"),
            [],
        )
        self.assertEqual(check(change, query="Pine trail"), [])
        self.assertEqual(check("Rey moved to Lake Pine.", query="lake atlas boats"), [])
        self.assertEqual(check("Rey now wants white boats on Lake Pine."), [])
        for text in [
            "Tao now wants white boats on Lake Atlas.",
            "Rey may have changed to white boats on Lake Atlas. No decision yet.",
            "Rey now wants white boats on Lake Atlas only for the annual race.",
            "Rey now includes photos of white boats on Lake Atlas.",
            "Rey moved to Lake Pine.",
            change + "\n\nThere is also another decision.",
        ]:
            self.assertEqual(check(text), [], text)

    def test_change_exception_proposal_and_return(self):
        idx = self.index(
            note(1, "Rey prefers blue boats on Lake Atlas."),
            note(2, "Rey now wants white boats on Lake Atlas."),
            note(3, "Exception for races. The boats on Lake Atlas should be green."),
            note(4, "Someone suggested blue boats on Lake Atlas. No decision yet."),
            note(5, "Rey changed the boats on Lake Atlas back to blue."),
        )
        query = "Which boats does Rey want on Lake Atlas?"

        def choice(q, ids, want):
            order, why = preference_order(idx, q, ids, {}, dict.fromkeys(ids, 1.0))
            self.assertEqual(order[0], want)
            self.assertEqual(order[1:], [i for i in ids if i != want])
            if ids[0] != want:
                self.assertIn(want, why)

        for ids in [[1, 2], [3, 1, 2], [4, 1, 3, 2]]:
            choice("Which boats do we want on Lake Atlas?", ids, 2)
        choice("Which boats do we use on Lake Atlas for races?", [1, 2, 3, 4], 3)
        choice("Which Lake Atlas boats did Rey want originally?", [2, 1, 3, 4], 1)
        choice(query, [1, 2, 3, 4, 5], 5)
        choice("What was the proposed Lake Atlas change?", [4, 1, 2], 4)

    def test_leave_out_other_people_projects_and_unrelated_changes(self):
        first = note(1, "Rey prefers blue boats on Lake Atlas.")
        q = "Which boats does Rey prefer on Lake Atlas?"
        for other in (
            note(2, "Kai now prefers green boats on Lake Atlas."),
            note(2, "Rey now prefers red boats on Lake Atlas.", "boats"),
            note(2, "Rey now prefers green boats on Lake Atlast."),
            note(
                2,
                "Rey changed the boats on Lake Atlas to red. " + "Equipment log. " * 3,
            ),
            note(2, "Rey wants green boats on Lake Atlas. We haven't decided yet."),
            note(
                2, "Rey changed the color on Lake Atlas to red.\n\nA separate report."
            ),
        ):
            with self.subTest(body=other.body):
                idx = self.index(first, other)
                self.assertEqual(
                    preference_order(idx, q, [1, 2], {}, {1: 1, 2: 0}), ([1, 2], {})
                )
        idx = self.index(first, note(2, "Kai now prefers red boats on Lake Atlas."))
        self.assertEqual(
            preference_order(
                idx, "What about boats on Lake Atlas?", [1, 2], {}, {1: 1, 2: 1}
            ),
            ([1, 2], {}),
        )
        idx = self.index(first, note(2, "Rey now wants faster boats on Lake Atlas."))
        self.assertEqual(
            preference_order(
                idx,
                "Which color boats does Rey prefer on Lake Atlas?",
                [1, 2],
                {},
                {1: 9, 2: 1},
            ),
            ([1, 2], {}),
        )

    def test_high_overlap_may_supply_context_despite_missing_query_words(self):
        idx = self.index(note(1, "Meet at the lake lookout.", ""))
        task = "Which detailed itinerary are we using for the lake lookout?"

        def skip(s):
            return weak_question(
                idx, task, {"cos": np.array([s]), "head": np.array([s])}, [1], -1.0
            )

        self.assertTrue(skip(0.45))
        self.assertFalse(skip(0.63))

    def test_both_paths_rank_a_correction_in_a_visible_view(self):
        idx = self.index(
            note(1, "The lake trail signs use purple paint."),
            note(2, "The lake trail signs now use blue paint."),
            note(3, "Making the lake trail signs purple again is just an idea."),
        )
        with patch.object(idx, "cross", return_value={1: 4, 2: 0, 3: 3}):
            for mode in ("orient", "recall"):
                hits = rank_sources(
                    idx,
                    (),
                    "Which paint is used for the lake trail signs?",
                    mode,
                    False,
                    "dated",
                    20000,
                    5,
                )[0]
                self.assertEqual(hits[0].id, 2)
                self.assertEqual(set(h.id for h in hits), {1, 2, 3})
