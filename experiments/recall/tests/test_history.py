import unittest

from evidence.history import milestones
from evidence.index import Index
from evidence.worker import Worker
from test_evidence import note, FixedModel


class HistoryTests(unittest.TestCase):
    question = "What became of the concert reminder app?"
    concept = note(1, 'The concert reminder started as "Bell" for a local club.')
    seed = note(
        2,
        "The Bell app tracks concert tickets. Build with --domain-identifier org.club.bell",
    )
    outcome = note(
        3, "Chime (bundle org.club.bell) passed App Review and went live.", "other"
    )
    plan = note(4, "The concert reminder was a prototype.")
    prior = [1, 4]

    def schedule(self, *items, query=None, shown=None, direct=None):
        idx = Index(list(items), None)
        self.addCleanup(idx.close)
        answers = shown if shown is not None else self.prior
        return milestones(
            idx,
            query or self.question,
            direct if direct is not None else idx.ids,
            answers,
            {},
        ) or (answers, {})

    def test_one_verified_identifier_in_the_view(self):
        items = [self.concept, self.seed, self.outcome, self.plan]
        # The outcome is outside the initial results and has a different project label.
        initial = [4, 1, 2]
        ids, why = self.schedule(*items, direct=initial)
        self.assertEqual(ids[:3], [3, 2, 1])
        self.assertEqual(why, {3: ("shared application identifier", 2)})
        self.assertEqual(self.schedule(*items, shown=[]), ([], {}))
        self.assertEqual(self.schedule(*items, direct=[4, 2]), (self.prior, {}))
        for item in items[:3]:
            self.assertEqual(
                self.schedule(*(n for n in items if n != item)), (self.prior, {})
            )

    def test_ambiguous_and_misleading_matches(self):
        for description in [
            "The Bell app has a concert page at org.club.bell.",
            "The Bell app lists a concert. Bundle org.club.bell, bundle org.club.lamp.",
            "The Bell app has concerts. Bundle org.club.bell.preview.",
            "The Bell app has concerts. Bundle net.club.bell.",
            "The Bell app was never assigned a bundle org.club.bell.",
        ]:
            with self.subTest(description=description):
                self.assertEqual(
                    self.schedule(
                        self.concept, self.plan, note(2, description), self.outcome
                    ),
                    (self.prior, {}),
                )
        for extras in [
            [note(5, "The Bell app has a new bundle net.club.bell.")],
            [
                note(5, "The Sea app is for concerts."),
                note(6, "The new venue uses the Sea app."),
            ],
            [note(i, f"Concert {i} uses bundle org.club.bell.") for i in range(5, 17)],
        ]:
            self.assertEqual(
                self.schedule(
                    self.concept, self.seed, self.outcome, self.plan, *extras
                ),
                (self.prior, {}),
            )
        other = note(2, self.seed.body, "external")
        self.assertEqual(
            self.schedule(self.concept, other, self.outcome, self.plan),
            (self.prior, {}),
        )

    def test_question_and_release_must_refer_to_the_product(self):
        for query in [
            "What became of the Orchard concert app?",
            "Borrow a feature from the Bell app for the concert schedule.",
            "Which theme matches the concert app?",
            "What was the status of Bell 1.2?",
            "What happened to Bell before approval?",
            "What became of the recipe app?",
            "What happened to the concert reminder compared to the other app?",
        ]:
            with self.subTest(query=query):
                self.assertEqual(
                    self.schedule(
                        self.concept, self.seed, self.outcome, self.plan, query=query
                    ),
                    (self.prior, {}),
                )
        for suffix in [
            "was not approved.",
            "was approved?",
            "might get approved.",
            "went live if we met the deadline.",
            "will be released.",
            "is pending review.",
            "is in the queue. A different app was approved.",
            "was renamed and another app was approved.",
            "is a fork of a tool that was approved.",
        ]:
            with self.subTest(suffix=suffix):
                outcome = note(3, "Chime (bundle org.club.bell) " + suffix)
                self.assertEqual(
                    self.schedule(self.concept, self.seed, self.plan, outcome),
                    (self.prior, {}),
                )

    def test_filing_order_and_explicit_milestones(self):
        seed = note(2, "The Bell app tracks upcoming concerts.")
        trial = note(5, "We tested the Bell app for concerts.")
        closed = note(8, "Bell (the concert tracker) was retired.")
        self.assertEqual(
            self.schedule(self.concept, seed, self.plan, trial)[0][:2], [5, 1]
        )
        self.assertEqual(
            self.schedule(self.concept, seed, self.plan, closed, trial)[0][:2], [8, 1]
        )
        items = [
            note(1, "The concert tracker's working name is Bell."),
            note(2, "Bell went live on the web."),
            note(3, "Bell 1.0 passed review."),
            note(4, "Bell 2.0 was approved."),
        ]
        for query, answer in [
            ("A Bell timeline. Did the first app pass review?", 3),
            ("Where does Bell stand with review?", 4),
        ]:
            with self.subTest(query=query):
                ranks, why = self.schedule(*items, query=query)
                self.assertEqual(ranks[0], answer)
                self.assertEqual(why[answer], ("project milestone", None))

    def test_approval_outranks_preliminary_working_name_matches(self):
        worker = Worker(FixedModel())
        self.addCleanup(worker.close)
        notes = [
            "Lake concert reminder for the club.",
            "The lake concert reminder will be an app.",
            "The lake concert reminder's working name is Bell.",
            "Bell app is a prototype.",
            "Bell 1.0 passed review.",
            "A demo for Bell went live on the web.",
        ]
        worker.handle(
            dict(
                mode="load",
                view=1,
                seq=1,
                rows=[
                    dict(recorded=note(i, s).recorded, body=s)
                    for i, s in enumerate(notes, 1)
                ],
            )
        )
        for mode in ("orient", "recall"):
            result = worker.handle(
                dict(
                    mode=mode,
                    view=1,
                    seq=2,
                    query="Bell timeline. Did the first lake concert reminder app pass review?",
                    k=5,
                )
            )
            self.assertEqual(result["hits"][0], 5)
            self.assertNotIn("naming", result)

    def test_real_worker_transports_only_current_positions(self):
        worker = Worker(FixedModel())
        self.addCleanup(worker.close)

        def run(view, notes):
            worker.handle(
                dict(
                    mode="load",
                    view=view,
                    seq=1,
                    rows=[
                        dict(recorded=n.recorded, project=n.project, body=n.body)
                        for n in notes
                    ],
                )
            )
            for how in ("orient", "recall"):
                result = worker.handle(
                    dict(mode=how, view=view, seq=2, query=self.question, k=5)
                )
                self.assertEqual(
                    result.get("identifier"), [3, 2] if view == 1 else None
                )

        run(1, [self.concept, self.seed, self.outcome, self.plan])
        run(2, [self.concept, self.outcome, self.plan])
