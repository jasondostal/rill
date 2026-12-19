import json
import tempfile
import unittest
from pathlib import Path

import numpy as np

from evidence.candidates import (
    focus_version,
    later_candidate,
    rerank_pool,
    trace_changes,
)
from evidence.client import inspect_source, rank_sources, search
from evidence.compare import Link
from evidence.index import Note
from evidence.journal import Journal, fingerprint, replay
from evidence.models import MiniLM
from evidence.passages import expand, locate
from evidence.search import include_version, pack
from evidence.store import Store, Workspace
from evidence.support import references_project, unseen_names
from evidence.trial import pair, write_pair
from evidence.work import cover_missing, select, sufficient


class FixedModel:
    """Small deterministic test double for ranking rules. No weights required."""

    fingerprint = "fixture"

    def __init__(self):
        self.seen = []

    def encode(self, texts):
        self.seen.extend(texts)
        data = np.asarray(
            [
                [float("lake" in s.lower()), float("pine" in s.lower()), 0.05]
                for s in texts
            ],
            dtype=np.float32,
        ).reshape((-1, 3))
        return data / np.linalg.norm(data, axis=1, keepdims=True)

    def rerank(self, query, texts):
        return [1.0] * len(texts)


def note(i, text, project="lake"):
    return Note(i, text, f"2025-04-{i:02d}T10:00:00Z", project)


class EvidenceTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)
        self.store = Store(self.root / "lab.db", create=True)
        self.model = FixedModel()
        self.ws = Workspace(self.store, self.model)
        self.addCleanup(self.ws.close)

    def test_offsets_are_on_source_even_for_space_normalized_fragments(self):
        body = "  🌲 Preface. Status old. Lake changed \n  to amber. Only for night. End here."
        p = expand(note(1, body), "changed to amber")
        self.assertEqual(
            p.text, "Status old. Lake changed \n  to amber. Only for night."
        )
        self.assertEqual(body[p.start : p.end], p.text)
        self.assertTrue(p.clipped_before and p.clipped_after)
        self.assertEqual(locate("  partial-word. ", "tial-wo"), (5, 12))
        for bad in ["word word", "wording", "   "]:
            with self.assertRaises(ValueError):
                locate("word word word", bad)

    def test_detail_returns_exact_offsets_after_the_lead_or_in_unstructured_text(self):
        self.store.load(
            [
                note(
                    1,
                    "Lake sign. 🌲\r\n\r\n"
                    + "Blue today. " * 140
                    + "Cobalt lamp only on Sundays. "
                    + "Amber elsewhere. " * 100,
                ),
                note(2, "Lamp " + "daily " * 500 + "cobalt at sunset"),
                note(3, "Cobalt is never used.", "pine"),
            ]
        )
        rows = search(
            self.ws,
            "cobalt",
            mode="recall",
            strategy="detail",
            project="lake",
            budget=400,
        )["sources"]
        self.assertEqual([s["id"] for s in rows], [1, 2])
        self.assertIn("only on Sundays", rows[0]["excerpt"])
        self.assertIn("cobalt at sunset", rows[1]["excerpt"])
        self.assertTrue(rows[0]["clipped_before"] and rows[0]["clipped_after"])
        self.assertFalse(rows[1]["clipped_after"])
        for s in rows:
            raw = self.store.note(s["id"]).body
            self.assertEqual(s["excerpt"], raw[s["start"] : s["end"]])
        self.assertLessEqual(sum(len(s["excerpt"]) for s in rows), 400)

    def test_only_matching_lead_is_kept_on_detail_path(self):
        self.store.load([note(1, "Cobalt lamps\n\n" + "No more changes. " * 300)])
        result = search(self.ws, "cobalt", mode="recall", strategy="detail")["sources"][
            0
        ]
        self.assertEqual(result["start"], 0)
        self.assertTrue(result["clipped_after"])
        self.assertTrue(result["excerpt"].startswith("Cobalt lamps"))

    def test_no_invented_edges_no_future_evidence(self):
        self.store.load(
            [
                note(1, "Lake shows a green hat. Nothing else."),
                note(
                    2,
                    "Lake changed to amber. For maps only. A proposal for other screens.",
                ),
            ]
        )
        packet = self.ws.prepare(2)
        edge = {"relation": "updates", "old": "green hat", "new": "changed to amber"}
        self.store.apply(2, packet.prior, packet.digest, None, {"A": edge})
        self.assertNotIn("related_passages", inspect_source(self.ws, 2))
        older = inspect_source(self.ws, 1, include_related=True)
        self.assertEqual(older["related_passages"][0]["text"], self.store.note(2).body)
        self.assertEqual(older["related_passages"][0]["project"], "lake")
        self.assertNotIn("updates", json.dumps(older))
        historical = inspect_source(
            self.ws, 1, include_related=True, before="2025-04-02T10:00:00Z"
        )
        self.assertEqual(historical["related_passages"], [])
        with self.assertRaises(KeyError):
            inspect_source(
                self.ws, 2, include_related=True, before="2025-04-02T10:00:00Z"
            )
        self.store.change(1)
        self.assertFalse(
            inspect_source(self.ws, 2, include_related=True)["related_passages"]
        )

    def test_link_chronology_and_exact_quotes(self):
        a, b = note(1, "Lake is green."), note(2, "Lake is amber.")
        edge = dict(relation="updates", old="Lake", new="Lake")
        with self.assertRaises(ValueError):
            Link.check(edge, b, a)
        with self.assertRaises(ValueError):
            Link.check(edge | {"old": "green!"}, a, b)
        self.assertIsNone(Link.check(edge | {"relation": "none"}, a, b))

    def test_change_trace_preserves_three_and_never_propagates_an_exception(self):
        self.store.load([note(i, f"Lake decision {i}") for i in range(1, 11)])
        index, _ = self.ws.view()
        direct = [1, 2, 3, 4, 5]

        def connection(i, j, kind="updates"):
            return Link.check(
                {"relation": kind, "old": f"decision {i}", "new": f"decision {j}"},
                index.notes[i],
                index.notes[j],
            )

        links = [
            connection(1, 6),
            connection(6, 7, "exception"),
            connection(7, 8),
            connection(1, 9, "supports"),
            connection(3, 10),
        ]
        ranked, via = trace_changes(index, direct, {}, links)
        self.assertEqual(ranked[:5], [1, 2, 3, 7, 6])
        self.assertEqual(via[7], ("possible later evidence (two links)", 1))
        self.assertEqual(via[6][1], 1)
        self.assertNotIn(8, ranked)
        e = connection(1, 6, "exception")
        ranked, via = trace_changes(index, direct, {}, [e, connection(6, 7)])
        self.assertEqual(ranked[:5], [1, 2, 3, 6, 4])
        self.assertNotIn(7, ranked)
        historical, _ = self.ws.view(before="2025-04-06T10:00:00Z")
        self.assertEqual(trace_changes(historical, direct, {}, links), (direct, {}))

    def test_change_trace_uses_only_visible_paths_and_the_oldest_first_display(self):
        self.store.load([note(i, f"Lake lamp {i}") for i in range(1, 9)])
        self.model.rerank = lambda q, texts: [-3 * int(s.split()[2]) for s in texts]
        for i in [6, 7, 8]:
            old = 1 if i == 6 else i - 1
            p = self.store.packet(i, [old])
            self.store.apply(
                i,
                p.prior,
                p.digest,
                None,
                {
                    "A": {
                        "relation": "updates",
                        "old": f"lamp {old}",
                        "new": f"lamp {i}",
                    }
                },
            )

        def read(strategy, **options):
            return search(
                self.ws, "Lake lamp", mode="recall", strategy=strategy, **options
            )["sources"]

        self.assertEqual([s["id"] for s in read("dated")], [1, 2, 3])
        rows = read("changes")
        self.assertEqual([s["id"] for s in rows], [1, 2, 3, 6, 7])
        self.assertEqual([s["rank"] for s in rows], [1, 2, 3, 5, 4])
        self.assertEqual(rows[-1]["related_to"], 1)
        prior = read("changes", before="2025-04-06T10:00:00Z")
        self.assertEqual([s["id"] for s in prior], [1, 2, 3, 4, 5])
        self.assertTrue(all("related_to" not in s for s in prior))
        self.store.change(6, "Lake lamp 6 revised.")
        self.assertEqual(read("changes"), prior)

    def test_capture_does_not_compute_vectors_and_warm_cache_is_optional(self):
        self.store.remember("Use amber for Lake.")
        self.assertEqual(self.model.seen, [])
        self.ws.warm()
        self.assertTrue(self.model.seen)
        other = Workspace(Store(self.root / "lab.db"), self.model)
        self.addCleanup(other.close)
        self.model.seen.clear()
        other.view()
        self.assertEqual(self.model.seen, [])
        self.store.change(1, "Use blue for Lake.")
        self.assertFalse(self.store.db.execute("SELECT 1 FROM vectors").fetchone())
        self.assertTrue(
            search(other, "Lake")["sources"][0]["excerpt"].startswith("Use blue")
        )

    def test_independent_embeddings_do_not_depend_on_other_texts(self):
        model = MiniLM.__new__(MiniLM)

        def dynamic_scale(mode, items):
            self.assertEqual(mode, "embed")
            lengths = np.array([[len(s)] for s in items])
            return lengths / lengths.max()

        model._run = dynamic_scale
        vec = model.encode(["Lake"])[0]
        np.testing.assert_array_equal(model.encode(["Lake", "Pine grove"])[0], vec)
        np.testing.assert_array_equal(model.encode(["Pine grove", "Lake"])[1], vec)

    def test_text_and_detail_work_before_semantic_warmup(self):
        self.store.remember("Lake is amber.")
        for strategy in ("detail", "text"):
            packet = search(self.ws, "Lake", mode="recall", strategy=strategy)
            self.assertEqual(packet["sources"][0]["id"], 1)
        self.assertEqual(self.model.seen, [])
        self.assertIsNone(self.ws.cache)
        self.assertTrue(search(self.ws, "Lake")["sources"])
        self.assertEqual(self.model.seen.count("Lake is amber."), 1)
        self.store.remember("Lake is violet.")
        search(self.ws, "Lake", mode="recall", strategy="text")
        self.assertNotIn("Lake is violet.", self.model.seen)
        self.ws.warm()
        self.assertEqual(self.model.seen.count("Lake is amber."), 1)
        self.assertEqual(self.model.seen.count("Lake is violet."), 1)
        self.assertEqual(len(list(self.store.vectors())), 2)

    def test_repeated_decision_keeps_latest_but_prefix_still_has_first(self):
        self.store.load(
            [
                note(1, "Lake is amber."),
                note(2, "Lake is blue."),
                note(3, "Lake is amber."),
            ]
        )
        self.assertEqual(self.ws.view()[0].ids, [2, 3])
        self.assertEqual(self.ws.prepare(2).prior, [1])
        self.assertEqual(self.ws.view(before="2025-04-03T10:00:00Z")[0].ids, [1, 2])
        self.assertEqual(self.store.note(1).body, self.store.note(3).body)

    def test_copy_suppression_is_scoped_and_preserves_the_raw_record(self):
        original = "Lake uses the amber icon."
        copied = original + " Copied from the previous handoff."
        self.store.load(
            [
                note(1, original),
                note(2, "Lake switched to a blue icon."),
                note(3, copied),
                note(4, copied, "pine"),
                note(5, copied + " Except on the desktop."),
            ]
        )
        self.assertEqual(self.ws.view()[0].ids, [1, 2, 4, 5])
        self.assertEqual(self.ws.view("pine")[0].ids, [4])
        self.assertEqual(inspect_source(self.ws, 3)["body"], copied)
        self.store.change(1)
        self.assertEqual(self.ws.view("lake")[0].ids, [2, 3, 5])

    def test_journal_filters_copies_only_after_filing_cutoff(self):
        body = "Lake uses the blue icon."
        copy = body + " Logged in the session notes."
        rows = [note(1, copy), note(2, body), note(3, copy, "pine")]
        # Packet positions need not be chronological.
        packet = dict(
            source="rill-events",
            approximate=False,
            cutoff="2025-05-01T00:00:00Z",
            projects=["lake", "pine"],
            notes=[],
            inputs=[],
        )
        for r in reversed(rows):
            key = f"memory:m{r.id}"
            packet["notes"].append(
                dict(
                    id=key,
                    memory=r.body,
                    project=r.project,
                    is_active=True,
                    created_at=r.recorded,
                    updated_at=r.recorded,
                )
            )
            packet["inputs"].append(
                dict(memory_id=key, revision=r.recorded, events=[f"e{r.id}"])
            )
        packet["id"] = fingerprint(packet)
        store = Journal(packet)
        self.addCleanup(store.close)
        self.assertEqual([r.id for r in store.snapshot()[1]], [2, 1])
        self.assertEqual(
            [r.id for r in store.snapshot(before=rows[1].recorded)[1]], [3]
        )
        self.assertEqual(store.note(3).body, copy)
        self.assertEqual(store.reference(3)["rill"]["id"], "memory:m1")
        literal = search(
            Workspace(store),
            "logged in",
            mode="recall",
            strategy="literal",
            project="lake",
        )
        self.assertEqual([s["rill"]["id"] for s in literal["sources"]], ["memory:m1"])

    def test_literal_matches_offsets_without_index_or_rewriting(self):
        key = "Lake.v1+X/CAFÉ"
        body = "header " * 300 + key + " footer" * 300
        self.store.load(
            [
                note(1, body),
                note(2, body),
                note(3, body, "annex"),
                note(4, "Lake v1 x café"),
            ]
        )

        def matches(query=key.lower(), **kwargs):
            return search(
                self.ws,
                query,
                mode="recall",
                strategy="literal",
                project="lake",
                **kwargs,
            )["sources"]

        hits = matches(k=2, budget=240)
        self.assertEqual([s["id"] for s in hits], [1, 2])
        self.assertEqual([s["rank"] for s in hits], [2, 1])
        for h in hits:
            self.assertEqual(body[h["start"] : h["end"]], h["excerpt"])
            self.assertIn(key, h["excerpt"])
            self.assertTrue(
                h["truncated"] and h["clipped_before"] and h["clipped_after"]
            )
        self.assertEqual(matches(".*"), [])
        self.assertEqual(matches("Lake.v1+X/CAFÉ  "), [])
        self.assertEqual(matches(k=1)[0]["id"], 2)
        self.assertEqual(matches(before="2025-04-02T10:00:00Z")[0]["id"], 1)
        self.store.change(2, "new")
        self.assertEqual([s["id"] for s in matches()], [1])
        self.store.change(1)
        self.assertEqual(matches(), [])
        self.assertEqual(self.model.seen, [])
        self.assertIsNone(self.ws.index)
        with self.assertRaises(ValueError):
            matches(k=0)

    def test_reuse_vectors_only_for_unchanged_visible_notes_between_sessions(self):
        self.store.load([note(1, "Lake is blue."), note(2, "Pine is gray.", "pine")])
        writer = Store(self.root / "lab.db", writable=True)
        self.addCleanup(writer.close)
        self.ws.view()
        self.model.seen.clear()
        writer.remember("Lake is amber.", "lake")
        self.assertEqual(self.ws.view()[0].ids, [1, 2, 3])
        self.assertEqual(self.model.seen, ["Lake is amber."])
        self.assertEqual(list(writer.vectors()), [])

        self.model.seen.clear()
        writer.change(1, "Lake is clear.")
        idx, _ = self.ws.view()
        self.assertCountEqual(self.model.seen, [n.body for n in idx.notes.values()])
        self.assertNotIn("blue", idx.vocabulary)
        self.model.seen.clear()
        writer.change(2)
        idx, _ = self.ws.view()
        self.assertEqual(idx.ids, [1, 3])
        self.assertCountEqual(self.model.seen, ["Lake is clear.", "Lake is amber."])
        self.assertEqual(
            self.ws.cache.execute("SELECT count(*) FROM vectors").fetchone()[0], 2
        )
        self.model.seen.clear()
        self.ws.view(before="2025-04-02T10:00:00Z")
        self.assertEqual(self.model.seen, ["Lake is clear."])
        self.assertEqual(
            self.ws.cache.execute("SELECT count(*) FROM vectors").fetchone()[0], 1
        )

    def test_task_guard_does_not_block_explicit_precedents(self):
        self.store.load(
            [note(1, "Lake app is amber."), note(2, "Pine uses violet.", "pine")]
        )
        a = search(self.ws, "Has NewFern launched the app?")
        self.assertEqual(a["sources"], [])
        self.assertEqual(a["unrecognized_names"], ["newfern"])
        b = search(self.ws, "For NewFern, how does Lake look?")
        self.assertTrue(b["sources"])
        self.assertIn("scope_warning", b)
        self.assertTrue(references_project("In my lake.", {("lake",)}))
        self.assertFalse(references_project("In my lakeside.", {("lake",)}))
        self.assertFalse(unseen_names("LakeApp", {"lakeapp"}))
        self.assertFalse(search(self.ws, "Is Lake Cadenza still amber?")["sources"])
        self.assertFalse(search(self.ws, "the or a")["sources"])
        with self.assertRaises(ValueError):
            search(self.ws, "Lake", k=0)
        with self.assertRaises(ValueError):
            search(self.ws, "x" * 2001)

    def test_unlabeled_subject_is_inferred_only_from_this_view(self):
        self.store.load(
            [
                note(1, "Lake lanterns are amber.", ""),
                note(2, "Lake lanterns are still amber.", ""),
            ]
        )
        self.assertFalse(search(self.ws, "Which lamp for Lake Cadenza?")["sources"])
        task = "For NewFern, what did Lake choose for lanterns?"
        result = search(self.ws, task)
        self.assertIn("scope_warning", result)
        self.assertTrue(result["sources"])
        self.assertTrue(all(s["project"] == "" for s in result["sources"]))
        self.assertFalse(
            search(self.ws, task, before="2025-04-02T10:00:00Z")["sources"]
        )
        self.assertEqual(self.store.note(1).project, "")

    def test_derived_opening_does_not_change_a_single_paragraph(self):
        first = "Lake " + "lantern " * 57 + "lights."
        body = first + " Changes. " + "amber " * 300
        self.store.remember(body)
        current = self.ws.view()[0].notes[1]
        self.assertEqual(current.lead, first + " Changes.")
        self.assertEqual(current.body, body)
        self.assertLessEqual(len(note(2, "a" * 2000).lead), 600)
        self.assertEqual(note(3, "Short.\n\n" + body).lead, "Short.")

    def test_ranks_and_bounded_excerpt_space(self):
        self.store.load(
            [
                note(1, "Lake 1.1 is pending."),
                note(2, "Lake 1.1.1 is live."),
                note(3, "Lake 1.1 " + "🌲 " * 3000),
                note(4, "Lake 1.1 is live."),
                note(5, "Lake 1.1 is suspended.", "private"),
            ]
        )
        idx, _ = self.ws.view()
        direct = [1, 2, 3, 4, 5]
        ids, via = include_version(idx, "status of Lake 1.1?", direct, {})
        self.assertEqual(ids, [1, 2, 4, 3, 5])
        self.assertEqual(via[4][1], 1)
        self.assertEqual(include_version(idx, "version 1.1?", direct, {})[0], direct)
        self.assertEqual(select(idx, direct)[0][:2], direct[:2])
        self.assertEqual(len(set(ids)), 5)
        packet = pack(idx, ids, via, 5, 600)
        self.assertLessEqual(sum(len(x.excerpt) for x in packet), 600)
        self.assertTrue(packet[3].excerpt.endswith("…"))
        self.assertEqual(idx.by_time("Lake status", {1: 5, 2: 4, 3: 1})[0], 2)
        self.assertEqual(idx.by_time("Lake status", {1: 5, 2: 3})[0], 1)

    def test_pool_depth_and_exact_version_precedence(self):
        self.store.load(
            [
                note(1, "Lake 1.2 is in review."),
                note(2, "Lake 1.20 is available."),
                note(3, "Lake 1.2.1 is private."),
            ]
            + [note(i, f"Lake controls for device {i}") for i in range(4, 26)]
        )
        idx, _ = self.ws.view()
        scores = np.arange(25, 0, -1, dtype=float)
        for query, size in [
            ("Lake status", 8),
            ("Lake 1.2 status", 24),
        ]:
            pool = rerank_pool(idx, query, scores, idx.ids)
            self.assertEqual(len(set(pool)), size)
            self.assertEqual(pool[:2], [1, 2])
            pages = []
            for k in (5, 10, 12):
                hits, _, weak, only = rank_sources(
                    idx, (), query, "recall", False, "dated", 6000, k
                )
                self.assertEqual(len({h.id for h in hits}), k)
                pages.append(([h.id for h in hits], weak, only))
            for ids, weak, only in pages[1:]:
                self.assertEqual((ids[:5], weak, only), pages[0])
        self.assertEqual(idx.by_time("Lake 1.2 status", {1: 3, 2: 3, 3: 3})[0], 1)
        self.assertEqual(idx.by_time("Lake 1.20 status", {1: 3, 2: 3, 3: 3})[0], 2)

    def test_covers_another_part_of_a_task_without_moving_first_four(self):
        self.store.load(
            [
                *[note(i, "Lake has an amber lamp " + str(i)) for i in range(1, 6)],
                note(6, "The gate requires a badge.", "pine"),
                note(7, "A blue badge opens the gate."),
            ]
        )
        idx, _ = self.ws.view()
        scores = np.arange(7, 0, -1, dtype=float)
        ids, via = cover_missing(idx, "Lake lamp and gate badge", scores, idx.ids, {})
        self.assertEqual(ids[:5], [1, 2, 3, 4, 7])
        self.assertEqual(len(set(ids)), len(idx.ids))
        self.assertIn("task term", via[7][0])
        self.assertEqual(
            cover_missing(idx, "Lake lamp", scores, idx.ids, {}), (idx.ids, {})
        )

    def test_version_question_distinguishes_a_specific_change_from_status(self):
        self.store.load(
            [
                note(1, "Lake 1.2 added the lamp. Internal build."),
                note(2, "Lake 1.2 build is in review."),
                note(3, "Lake 1.2 build is available."),
                note(4, "Lake 1.20 is on hold."),
                note(5, "Lake 1.2 poster.", "pine"),
            ]
        )
        idx, _ = self.ws.view()
        scores = {1: 6.1, 2: 5.2, 3: 2.4, 4: 7.0, 5: 9.1}
        ranked = [2, 1, 3, 4, 5]
        status = "Which Lake 1.2 build is available?"
        ids, why = focus_version(idx, status, ranked, {}, scores)
        self.assertEqual(ids, [3, 2, 1, 4, 5])
        self.assertIn("latest filing", why[3][0])
        ids, _ = focus_version(
            idx, "When was the Lake 1.2 lamp added?", ranked, {}, scores
        )
        self.assertEqual(ids, [1, 2, 3, 4, 5])
        for query in (
            "Compare Lake 1.2 and Lake 1.20.",
            "Is build 1.2 ready?",
            "Lake lamps",
        ):
            self.assertEqual(
                focus_version(idx, query, ranked, {}, scores), (ranked, {})
            )
        self.assertEqual(
            focus_version(idx, status, ranked, {}, scores | {3: -1}), (ranked, {})
        )
        limited = [2, 1, 4, 3]
        self.assertEqual(focus_version(idx, status, limited, {}, scores), (limited, {}))

    def test_later_version_mention_may_be_about_another_subject(self):
        self.store.load(
            [
                note(1, "Lake 1.2 build reached review."),
                note(2, "Lake 1.2 announcement artwork approved."),
            ]
        )
        idx, _ = self.ws.view()
        ids, _ = focus_version(
            idx, "Which build of Lake 1.2 is in review?", [1, 2], {}, {1: 4, 2: 2}
        )
        self.assertEqual(ids, [1, 2])

    def test_later_candidate_needs_an_independent_match_and_a_shared_term(self):
        self.store.load(
            [
                note(1, "Lake glacier option is being explored."),
                note(2, "Lake glacier option is available."),
                note(3, "Lake glacier on Pine.", "pine"),
                note(4, "Lake glacier only applies to new installs."),
                *[note(i, f"Lake unrelated subject {i}.") for i in range(5, 29)],
            ]
        )
        idx, _ = self.ws.view()
        direct = [8, 7, 2, 5, 6, 4, 3, 1, 9, 10, 11]

        def pick(neighbors, *, task="Lake glacier", shown=None, ranked=direct):
            return later_candidate(
                idx,
                task,
                ranked,
                ranked,
                shown or ranked[:5],
                neighbors=lambda _, i: [(n, 0.8) for n in neighbors] if i == 2 else [],
            )

        self.assertEqual(pick([4]), (4, 2))
        self.assertIsNone(pick([4], shown=[8, 7, 2, 4, 6]))
        self.assertIsNone(pick([4], task="Lake"))
        self.assertIsNone(pick([4], ranked=direct[:5] + [12, 13, 14, 15, 16, 4]))
        self.assertIsNone(pick([1]))  # Earlier filing.
        self.assertIsNone(pick([3]))  # Another project.
        self.assertIsNone(
            pick([9, 4])
        )  # Only the closest neighbor of the third source.

    def test_sparse_raw_notes_and_weak_unknowns(self):
        self.store.load(
            [
                note(1, "Plum floor lamps will change to amber.", ""),
                note(2, "Plum prefers the dimmer switch.", ""),
            ]
        )
        idx, _ = self.ws.view()
        f = {
            "raw": np.array([0.92, 0.60]),
            "cos": np.array([0.42, 0.34]),
            "head": np.array([0.39, 0.35]),
        }
        self.assertTrue(sufficient(idx, "Will Plum lamps change somewhere?", f))
        self.assertFalse(sufficient(idx, "Will floor switches change to ceramics?", f))
        self.assertFalse(sufficient(idx, "the or a", f))

    def test_unlabeled_coverage_uses_repeated_subject_not_just_missing_term(self):
        self.store.load(
            [
                *[note(i, f"Lake amber lamps {i}.", "") for i in range(1, 6)],
                note(6, "Pine requires a badge.", ""),
                note(7, "Lake requires a blue badge.", ""),
            ]
        )
        idx, _ = self.ws.view()
        scores = np.arange(7, 0, -1, dtype=float)
        ids, _ = cover_missing(
            idx, "Lake lamps and badge", scores, idx.ids, {}, unscoped=True
        )
        self.assertEqual(ids[:5], [1, 2, 3, 4, 7])
        self.assertEqual(idx.projects, set())

    def test_private_blinded_pair(self):
        self.store.load(
            [note(1, "Lake will use yellow."), note(2, "We changed Lake to violet.")]
        )
        idx, _ = self.ws.view()
        folder = self.root / "study"
        refs = {1: "private_first", 2: "private_last"}
        write_pair(folder, idx, "What is the Lake color?", refs, "snapshot")
        key = json.loads((folder / "key.json").read_text())
        self.assertEqual(
            {v["method"] for v in key["sides"].values()}, {"text", "orient"}
        )
        for side in ["A", "B"]:
            data = (folder / (side + ".json")).read_text()
            self.assertNotIn("private_", data)
            self.assertNotIn("method", data)
            self.assertEqual(
                [r["ref"] for r in json.loads(data)["sources"]], ["S1", "S2"]
            )
        with self.assertRaises(FileExistsError):
            write_pair(folder, idx, "new task", refs, "snapshot")

    def test_blinded_trial_matches_normal_briefing_and_preserves_compact_option(self):
        self.store.load(
            [
                note(i, f"Lake logo iteration {i}. " + "color " * 142)
                for i in range(1, 10)
            ]
        )
        idx, _ = self.ws.view()
        refs = {i: i for i in idx.ids}
        task = "Lake logo color"
        normal = search(self.ws, task)["sources"]
        for compact in (False, True):
            packets, key = pair(idx, task, refs, compact=compact)
            for side, info in key.items():
                hits = packets[side]["sources"]
                length = sum(len(h["excerpt"]) for h in hits)
                if compact:
                    self.assertLessEqual(length, 2600)
                    self.assertLessEqual(len(hits), 5)
                    continue
                self.assertGreater(length, 2600)
                self.assertEqual(
                    sorted(h["rank"] for h in hits), list(range(1, len(hits) + 1))
                )
                self.assertTrue(
                    all(len(h["excerpt"]) <= 600 for h in hits if h["rank"] > 5)
                )
                if info["method"] == "text":
                    self.assertEqual(len(hits), 8)
                else:
                    self.assertEqual(
                        [
                            (info["citations"][h["ref"]], h["rank"], h["excerpt"])
                            for h in hits
                        ],
                        [(h["id"], h["rank"], h["excerpt"]) for h in normal],
                    )

    def test_replay_rejects_missing_edited_or_out_of_scope_inputs(self):
        at = "2025-01-02T10:00:00.000000001Z"
        end = "2025-01-02T10:00:00.000000002Z"
        src = {
            "id": "memory:m1",
            "memory": "Lake color",
            "project": "lake",
            "is_active": True,
            "created_at": at,
            "updated_at": at,
        }
        item = {"memory_id": src["id"], "revision": at, "events": ["e1"]}
        data = {
            "source": "rill-events",
            "approximate": False,
            "id": "replay:" + "0" * 64,
            "cutoff": end,
            "projects": ["lake"],
            "notes": [src],
            "inputs": [item],
        }
        data["id"] = fingerprint(data)
        rows, refs = replay(data)
        self.assertEqual(rows[0].body, src["memory"])
        self.assertEqual(refs[1]["revision"], at)
        with self.assertRaisesRegex(ValueError, "fingerprint"):
            replay(data | {"notes": [src | {"memory": "altered"}]})
        ws = Workspace(Journal(data), self.model)
        self.addCleanup(ws.close)
        response = search(ws, "Lake")
        self.assertEqual(response["replay"], data["id"])
        self.assertEqual(response["sources"][0]["rill"], refs[1])
        self.assertEqual(response["sources"][0]["project"], "lake")
        self.assertEqual(inspect_source(ws, 1)["rill"], refs[1])
        self.assertEqual(search(ws, "Lake", before=at)["sources"], [])
        self.assertEqual(len(search(ws, "Lake", before=end)["sources"]), 1)
        self.assertEqual(search(ws, "Lake", project="elsewhere")["sources"], [])
        for update in [
            dict(cutoff=at),
            dict(approximate=True),
            dict(inputs=[]),
            dict(notes=[]),
            dict(projects=["other"]),
            dict(notes=[src, src]),
            dict(notes=[src | {"is_active": False}]),
            dict(notes=[src | {"updated_at": end}]),
            dict(inputs=[item | {"events": []}]),
            dict(inputs=[item | {"events": ["e1", "e1"]}]),
        ]:
            packet = data | update
            packet["id"] = fingerprint(packet)
            with self.assertRaises(ValueError):
                replay(packet)
