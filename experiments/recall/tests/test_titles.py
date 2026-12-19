import unittest
from unittest.mock import patch

import numpy as np
from test_evidence import FixedModel, note

from evidence.candidates import (
    additional_matches,
    cover_question,
    keep_direct,
    on_topic,
)
from evidence.client import rank_sources
from evidence.index import Index, plausible
from evidence.search import TASK_CHARS, TASK_HITS, pack, scored_recall
from evidence.titles import (
    declarations, exact_build, former_subject, named_release, origin_sources, same_scope,
    supports_origin,
)
from evidence.support import named_context, title_in_sources, topic_only
from evidence.work import sufficient


class TitleTests(unittest.TestCase):
    def index(self, *notes):
        idx = Index(list(notes), FixedModel())
        self.addCleanup(idx.close)
        return idx

    def test_named_lexical_hit_can_reach_reranking_without_high_cosine(self):
        idx = self.index(
            note(1, "Morgan liked the colors in Walk Away."),
            note(2, "Taylor is one walk away."),
            note(3, "Walk Away Again is a song."),
        )
        features = dict(bm=np.array([1., .6, .4]), **{
            key: np.zeros(3) for key in ("raw", "cos", "head")
        })
        for task in ("What did Morgan like about Walk Away?", "morgan liked walk away"):
            self.assertTrue(plausible(idx, task, features))
            self.assertTrue(sufficient(idx, task, features))
        for task in ("Taylor liked Walk Away", "Morgan walked away", "walk away again"):
            self.assertFalse(named_context(idx, task, features))
        self.assertFalse(named_context(idx, "Morgan Walk Away", dict(bm=np.zeros(3))))

    def test_require_explicit_names_and_unique_subjects(self):
        a = note(1, "North Ridge was renamed Redwood.")
        b = note(2, "Redwood (formerly North Ridge) opens in June.")
        self.assertEqual([x.source for x in declarations([a, b])], [2])
        self.assertFalse(declarations([a, note(3, "South Ridge was renamed Redwood.")]))
        self.assertFalse(declarations([a, note(3, "North Ridge was renamed Cedar.")]))
        self.assertFalse(
            declarations([note(1, "We might rename North Ridge to Redwood.")])
        )
        self.assertFalse(declarations([note(1, "The app's working name is Pine.")]))
        names = declarations([note(1, "The lake trail's working name is Pine.")])
        self.assertEqual([(x.name, x.subject) for x in names], [("Pine", "lake trail")])

    def test_project_word_can_have_a_separate_role_in_a_condition(self):
        idx = self.index(
            note(1, "Pine Map marks a bypass when the pine closes the trail.", "pine-map"),
            note(2, "Pine Map closes at dusk.", "pine-map"),
        )
        question = "What does Pine Map show when a pine closes the road?"
        self.assertFalse(topic_only(idx, question, pack(idx, [1], {}), False))
        self.assertTrue(topic_only(idx, question, pack(idx, [2], {}), False))
        repeated = "What does Pine Map show when Pine Map closes the road?"
        self.assertTrue(topic_only(idx, repeated, pack(idx, [1], {}), False))

    def test_a_generic_verb_is_not_a_second_detail(self):
        idx = self.index(
            note(1, "Pine will use a schedule for the museum tours.", "pine"),
            note(2, "Pine has a schedule for the boating club.", "pine"),
        )
        query = "Which schedule will Pine use for the boating races?"
        self.assertTrue(topic_only(idx, query, pack(idx, [1], {}), False))
        self.assertFalse(topic_only(idx, query, pack(idx, [2], {}), False))

    def test_a_weak_lead_cannot_borrow_similarity_from_an_unrelated_preview(self):
        idx = self.index(
            note(1, "Pine published a museum guide.", "pine"),
            note(2, "The floor upstairs is new.", "pine"),
            note(3, "The auction starts tomorrow.", "pine"),
            note(4, "Bidding for the statues starts tomorrow.", "pine"),
        )
        query = "When is the Pine sculpture auction?"
        # The test model gives the last three identical semantic scores.
        # A paraphrase can stand on its own as the lead. A secondary
        # match needs a detail linking it to the question.
        self.assertTrue(topic_only(idx, query, pack(idx, [1, 2], {}), False))
        self.assertFalse(topic_only(idx, query, pack(idx, [1, 3], {}), False))
        self.assertFalse(topic_only(idx, query, pack(idx, [4], {}), False))

    def test_scope_is_not_a_bag_of_stop_words(self):
        idx = self.index(
            note(1, "Old", "A"),
            note(2, "New", "B"),
            note(3, "X", "bird-watching"),
            note(4, "Y", "Bird_Watching"),
        )
        self.assertFalse(same_scope(idx, 1, 2))
        self.assertTrue(same_scope(idx, 3, 4))

    def test_only_prior_visible_mentions_and_a_positive_match(self):
        old1 = note(1, "Lake trail is free", "A")
        old2 = note(2, "Lake trail charges at night", "A")
        declaration = note(3, "The lake trail's working name is Pine.", "A")
        later = note(4, "Another lake trail is closed", "A")
        other = note(5, "No fee at this lake trail", "B")
        task = "Are there fees for Pine?"
        idx = self.index(old1, old2, declaration, later, other)
        src, choices = former_subject(idx, task)
        self.assertEqual(src, 3)
        self.assertEqual(set(choices), {1, 2})
        self.assertIsNone(former_subject(idx, "Pine"))
        self.assertIsNone(former_subject(idx, "What about Pine 2.1?"))
        self.assertIsNone(former_subject(idx, "Which version of Pine is live?"))
        self.assertIsNone(former_subject(idx, "What about Pinecone?"))
        self.assertIsNone(former_subject(self.index(old1, declaration, later), task))
        self.assertIsNone(
            former_subject(self.index(old1, note(2, old2.body, "B"), declaration), task)
        )
        with patch.object(idx.model, "rerank", return_value=[-1.0, -0.1]):
            self.assertIsNone(former_subject(idx, task))
        hits, _, suppressed, _ = rank_sources(
            idx, (), "Any fees for Pine Mariner?", "orient", False, "nearby", 2600, 5
        )
        self.assertTrue(suppressed)
        self.assertEqual(hits, [])

    def test_naming_source_retained_in_tiny_view(self):
        idx = self.index(
            note(1, "Lake trail is free"),
            note(2, "Lake trail charges at night"),
            note(3, "The lake trail's working name is Pine."),
        )
        hits, _, _, _ = rank_sources(
            idx, (), "Is Pine free?", "orient", False, "nearby", 2600, 5
        )
        self.assertEqual([h.id for h in hits if h.via == "naming source"], [3])
        self.assertEqual({h.id for h in hits}, {1, 2, 3})

    def test_releases_reject_partial_numbers_and_ambiguous_names(self):
        leads = [
            "Oak Town 1.4.1 shipped.",
            "Oak Town 1.40 shipped.",
            "Public 1.4 is next.",
            "North 1.4 beta.",
            "Other work.",
            "Oak Town v1.4 tested.",
            "Oak Town 1.4 complete.",
        ]
        idx = self.index(*(note(i, txt) for i, txt in enumerate(leads, 1)))
        old = [1, 2, 3, 4, 5]

        def check(task):
            return named_release(idx, task, idx.ids, old, {})[0]

        self.assertEqual(
            check("Is the 1.4 public release of Oak Town ready?"), [1, 2, 6, 7, 3]
        )
        self.assertEqual(check("Oak Town v1.4"), [1, 2, 6, 7, 3])
        self.assertEqual(check("What shipped in Oak Town 1.40?"), old)
        self.assertEqual(check("What about Oak Town and North 1.4?"), old)
        self.assertEqual(check("What changed from 1.4 to 1.4.1 in Oak Town?"), old)
        self.assertEqual(check("Is 1.4 ready for Town?"), old)

    def test_briefing_preserves_leads_and_redistributes_room(self):
        idx = self.index(*(note(i, "🌊" * 1800) for i in range(1, 6)), note(6, "short"))

        def lengths(ids, budget=2600, briefing=True):
            return [
                len(h.excerpt) for h in pack(idx, ids, {}, 5, budget, briefing=briefing)
            ]

        ids = [1, 2, 3, 4, 5]
        self.assertEqual(lengths(ids), [600, 600, 600, 400, 400])
        self.assertEqual(lengths(ids, briefing=False), [520] * 5)
        self.assertEqual(lengths(ids, 600), [120] * 5)
        mixed = lengths([1, 6, 3, 4, 5])
        self.assertEqual(sum(mixed), 2600)
        self.assertEqual(mixed[1], 5)
        self.assertGreater(mixed[0], 600)
        self.assertGreater(mixed[3], 400)

    def test_primary_sources_survive_before_short_previews(self):
        idx = self.index(*(note(i, "🌊" * 1800 + " exception") for i in range(1, 9)))
        rows = pack(idx, idx.ids, {}, TASK_HITS, TASK_CHARS, briefing=True)
        self.assertEqual([h.id for h in rows], idx.ids)
        for h in rows[:5]:
            self.assertEqual(h.excerpt, idx.notes[h.id].body)
        for h in rows[5:]:
            self.assertEqual(h.excerpt, "🌊" * 599 + "…")
        idx = self.index(
            note(1, "🌊" * 35000), *(note(i, "🌲" * 1000) for i in range(2, 9))
        )
        rows = pack(idx, idx.ids, {}, TASK_HITS, TASK_CHARS, briefing=True)
        self.assertEqual(sum(len(h.excerpt) for h in rows), TASK_CHARS)
        self.assertEqual([len(h.excerpt) for h in rows[1:]], [1000] * 4 + [600] * 3)

    def test_extra_matches_need_votes_and_support(self):
        idx = self.index(*(note(i, "Lake report") for i in range(1, 10)))
        f = {k: np.zeros(9) for k in ("raw", "bm", "cos", "head", "overlap")}
        f["cos"][5:] = [0.24, 0.46, 0.58, 0.65]
        f["head"][5:] = [0.29, 0.51, 0, 0.67]
        f["bm"][8] = 0.9
        old = idx.ids[:5]
        # 6 is weak even with two votes. 8 has just one vote. 9 has three.
        self.assertEqual(additional_matches(idx, f, idx.ids, old, 3), [9, 7])
        self.assertEqual(additional_matches(idx, f, idx.ids, old, 1), [9])
        self.assertEqual(additional_matches(idx, f, idx.ids[:-1], old, 3), [7])
        self.assertEqual(old, idx.ids[:5])

    def test_preview_on_a_named_subject_needs_a_connection(self):
        idx = self.index(
            note(1, "Lake gate hours.", "opening"),
            note(2, "Lake parking fees.", "parking"),
            note(3, "Pine conservatory.", "other"),
            note(4, "Lakeshore shed.", "equipment"),
            note(5, "Lake camping is free.", "camping"),
            note(6, "Pine gate hours.", "other"),
        )
        shown = [1, 2]
        extra = [3, 4, 5]
        # Preserve a differently worded semantic neighbor and a literal
        # mention. An unrelated title should not fill up the spare space.
        self.assertEqual(
            on_topic(idx, "What are the Lake hours?", shown, extra), [4, 5]
        )
        self.assertEqual(shown, [1, 2])
        self.assertEqual(on_topic(idx, "Compare Lake and Pine.", shown, extra), extra)
        self.assertEqual(on_topic(idx, "Which gate opens first?", shown, extra), extra)
        self.assertEqual(on_topic(idx, "Where is Lake?", [1], [3]), [3])

    def test_compound_question_keeps_direct_evidence_for_both_parts(self):
        idx = self.index(
            note(1, "Lake gate schedule. Parking is free."),
            note(2, "Lake gate admission fee."),
            note(3, "Lake gate renovation."),
            note(4, "Lake gate. Boat permits are sold at the marina."),
            note(5, "Bus lanes on the highway."),
        )
        q = "Which parking fee applies at Lake gate? Where can I buy boat permits?"
        keep = [1, 2, 3, 4, 5]
        direct = [1, 4, 2, 3, 5]
        self.assertEqual(cover_question(idx, q, direct, keep, {})[0], [1, 2, 4, 3, 5])
        self.assertEqual(cover_question(idx, q, keep, keep, {})[0], keep)
        self.assertEqual(
            cover_question(idx, q, direct, keep, {3: ("naming source", None)})[0], keep
        )
        self.assertEqual(
            cover_question(idx, q + " Renovation details?", direct, keep, {})[0], keep
        )
        self.assertEqual(
            cover_question(idx, "Parking and bus lanes?", [1, 2, 5], keep, {})[0], keep
        )

    def test_keep_direct_respects_coverage_and_version(self):
        idx = self.index(
            *(
                note(i, t)
                for i, t in enumerate(
                    ("One", "Two", "Three", "Four", "Five", "June fee", "Gate", "Last"),
                    1,
                )
            )
        )
        signals = {
            k: np.array([9.0, 8.0, 7.0, 6.0, 5.0, 4.0, 3.0, 2.0])
            for k in ("bm", "cos", "head", "overlap")
        }
        old = [1, 2, 6, 7, 8]

        def rank(q, via={}):
            return keep_direct(idx, q, signals, idx.ids, old, via)[0]

        self.assertEqual(rank("trail"), old)
        signals["bm"][3] = 10
        self.assertEqual(rank("trail"), old)
        signals["head"][3] = 10
        self.assertEqual(rank("trail"), [1, 2, 4, 7, 8])
        self.assertEqual(rank("June fee"), old)
        # A semantic match cannot evict a direct third choice that
        # carries an upgrade condition or other part of the task.
        protected = [1, 2, 3, 6, 7]
        self.assertEqual(
            keep_direct(idx, "trail", signals, idx.ids, protected, {})[0],
            [1, 2, 3, 4, 7],
        )
        self.assertEqual(
            rank("trail", {6: ("same version, latest filing", 1)}), [1, 2, 6, 4, 8]
        )

    def test_titles_are_not_a_bag_of_words(self):
        idx = self.index(
            note(1, "Willow was distributed privately.", "trees"),
            note(2, "The old book project is named Harbor.", "books"),
            note(3, "The Winding Road exhibit is delayed.", "other"),
        )
        self.assertIs(title_in_sources(idx, "Did Willow Harbor ship?", [1, 2]), False)
        self.assertIs(title_in_sources(idx, "What is Winding Road?", [3]), True)
        self.assertIsNone(title_in_sources(idx, "Which road is winding?", [3]))

    def test_origin_under_former_name(self):
        idx = self.index(
            note(1, "We decided to build a private lake trail.", "other"),
            note(2, "We decided to create the lake trail to replace the old track.", "north"),
            note(3, "The lake trail will be open.", "north"),
            note(4, "The lake trail's working name is Pine.", "north"),
            note(5, "We decided to relocate the lake trail.", "north"),
        )
        self.assertEqual(origin_sources(idx, "What inspired Pine?"), (4, [2]))
        self.assertIsNone(origin_sources(idx, "Where is Pine open?"))
        self.assertIsNone(origin_sources(idx, "What inspired Pine 2.0?"))
        self.assertIsNone(origin_sources(idx, "What inspired Pinecone?"))
        ambiguous = self.index(*idx.notes.values(), note(6, "The hill road's working name is Pine."))
        self.assertIsNone(origin_sources(ambiguous, "What inspired Pine?"))
        task = "What originally inspired Pine?"
        with patch("evidence.search.rerank_pool", return_value=[5]), patch.object(
            idx, "cross", side_effect=[{5: -8.}, {4: -2., 2: -7.}]
        ):
            hits, _, best = scored_recall(idx, task, strategy="dated", k=3, budget=2600)
        self.assertEqual([h.id for h in hits[:2]], [4, 2])
        self.assertEqual(best, -2.)
        with patch.object(idx, "cross", return_value={2: 1.}) as score:
            self.assertFalse(supports_origin(idx, task, hits[:1]))
            self.assertFalse(supports_origin(idx, task, hits[1:]))
            self.assertTrue(supports_origin(idx, task, hits))
            score.assert_called_once_with("What originally inspired lake trail?", [2])
        with patch.object(idx, "cross", return_value={2: -1.}):
            self.assertFalse(supports_origin(idx, "What inspired Pine's mural?", hits))
        for follow, score, expected in (
            ("where was it planned?", -0.3, True),
            ("was the mural blue?", -4., False),
        ):
            outcomes = [{2: -0.5}, {2: 2.}, {4: score, 2: -5.}]
            with patch.object(idx, "cross", side_effect=outcomes):
                self.assertEqual(
                    supports_origin(idx, "What inspired Pine and " + follow, hits), expected
                )
        hits, _, _, _ = rank_sources(
            idx, (), task, "orient", False, "nearby", 2600, 5
        )
        self.assertEqual([h.id for h in hits[:2]], [4, 2])

    def test_build_numbers_require_the_same_title_and_version(self):
        idx = self.index(
            note(1, "Green 2.0 (6) is private.", "green"),
            note(2, "Green 2.1 (6) passed.", "green"),
            note(3, "Green 2.0 (60) is in review.", "green"),
            note(4, "Hill 2.0 (6) went live.", "hill"),
        )
        for query in ["Was Green's sixth 2.0 build private?", "Green v2.0 build 6", "6th build of Green 2.0"]:
            self.assertEqual(exact_build(idx, query, [4, 2, 3, 1]), 1, query)
        for query in ["Was the sixth 2.0 build private?", "Green 2.0 build 9", "Green 2.0 build 6 or build 60?", "Green 2.0"]:
            self.assertIsNone(exact_build(idx, query, [4, 2, 3, 1]), query)

    def test_prepare_and_phone_tests_are_not_release_evidence(self):
        idx = self.index(
            note(1, "Sea 1.1 (7) was prepared. The previous beta was released.", "sea"),
            note(2, "Sea 1.1 (7) was distributed to staff.", "sea"),
            note(3, "During Sea 1.1 (7) we found a layout issue.", "sea"),
        )
        self.assertEqual(exact_build(idx, "Was Sea 1.1 build 7 submitted for review?", [1, 3, 2]), 2)
