import os
import sqlite3
import tempfile
import unittest
from pathlib import Path

from evidence.client import search
from evidence.index import Note
from evidence.store import Store, Workspace


def fixture():
    return [
        Note(1, "Use cobalt for the Lake logo.", "2026-01-01T10:00:00Z", "lake"),
        Note(2, "River logo is always red.", "2026-01-02T10:00:00Z", "river"),
        Note(3, "Update the Lake logo to amber.", "2026-01-04T10:00:00Z", "lake"),
    ]


def apply_change(s, p, **edit):
    obj = dict(
        source=p.source,
        prior=p.prior,
        digest=p.digest,
        draft=dict(
            kind="decision",
            state="Lake logo changed to amber",
            use="Design the Lake logo",
            quote="Lake logo to amber",
            link="updates",
            target="A",
        ),
        comparisons={"A": dict(old="cobalt", new="amber", relation="updates")},
    )
    s.apply(**(obj | edit))


class StorageTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.path = Path(tmp.name) / "test.db"
        self.store = Store(self.path, create=True)
        self.ws = Workspace(self.store)
        self.addCleanup(self.ws.close)

    def test_refuses_existing_or_foreign(self):
        self.assertEqual(os.stat(self.path).st_mode & 0o777, 0o600)
        with self.assertRaises(FileExistsError):
            Store(self.path, create=True)
        f = self.path.with_suffix(".foreign")
        sqlite3.connect(f).close()
        with self.assertRaises(ValueError):
            Store(f, writable=True)

    def test_capture_is_verbatim_no_model_or_repair(self):
        text = "  Draft — rain on the weekend?\n\nKeep the whitespace.  "
        i = self.store.remember(text)
        self.assertEqual(self.store.note(i).body, text)
        self.assertEqual(self.store.pending(), [i])
        with self.assertRaises(ValueError):
            self.store.remember("  \t ")
        self.assertEqual(self.store.pending(), [i])

    def test_import_is_atomic(self):
        with self.assertRaises(sqlite3.IntegrityError):
            self.store.load(fixture() * 2)
        self.assertEqual(self.store.pending(), [])
        self.store.load(fixture())
        with self.assertRaises(ValueError):
            self.store.load(fixture())

    def test_duplicate_keeps_the_record_and_not_a_second_vote(self):
        self.store.remember("Lake is blue.")
        self.store.remember("Lake is   blue. ")
        self.assertEqual(len(self.store.pending()), 2)
        self.assertEqual(len(search(self.ws, "blue lake")["sources"]), 1)

    def test_lexical_search_resists_empty_and_fts_operators(self):
        self.store.load(fixture())
        hits = search(
            self.ws, 'Which shade for our "Lake" AND (blue)? *', project="lake"
        )
        self.assertEqual([r["id"] for r in hits["sources"]], [1, 3])
        self.assertFalse(search(self.ws, "the or a")["sources"])
        self.assertFalse(search(self.ws, "dark plum pearl")["sources"])
        with self.assertRaises(ValueError):
            search(self.ws, " ")

    def test_project_and_date_filter_before_candidate_selection(self):
        self.store.load(fixture())
        cut = "2026-01-04T11:00:00+01:00"
        self.assertEqual([n.id for n in self.store.snapshot("lake", cut)[1]], [1])
        self.assertEqual(
            search(self.ws, "logo", project="river")["sources"][0]["id"], 2
        )
        with self.assertRaises(ValueError):
            self.store.snapshot(before="2026-01-03")

    def test_only_previous_inputs_visible(self):
        self.store.load(fixture())
        p = self.ws.prepare(1)
        self.assertEqual(p.prior, [])
        self.assertEqual(p.data["new"], fixture()[0].body)
        with self.assertRaises(ValueError):
            self.store.packet(1, [2])
        with self.assertRaises(ValueError):
            self.store.packet(2, [1, 1])

    def test_full_manifest_filters_and_invalidation(self):
        s = self.store
        s.load(fixture())
        apply_change(s, s.packet(3, [1, 2]))
        self.assertEqual(s.pending(), [1, 2])
        self.assertEqual(len(s.snapshot()[3]), 1)
        # Even though it wasn't cited, a note outside this view informed the draft.
        self.assertFalse(s.snapshot("lake")[3])
        self.assertFalse(s.snapshot("lake")[2])
        s.change(2, "River logo is always magenta.")
        self.assertEqual(s.pending(), [1, 2, 3])
        self.assertFalse(s.snapshot()[3])
        self.assertEqual(s.note(3).body, fixture()[2].body)

    def test_invalid_replacement_cannot_overwrite_valid_analysis(self):
        s = self.store
        s.load(fixture())
        p = s.packet(3, [1])
        apply_change(s, p)
        for bad in [
            dict(old="blue", new="amber", relation="updates"),
            dict(old="cobalt", new="azure", relation="updates"),
            dict(old="cobalt", new="amber", relation="deletes"),
        ]:
            with self.assertRaises(ValueError):
                apply_change(s, p, comparisons={"A": bad})
        with self.assertRaises(ValueError):
            apply_change(s, p, comparisons={"X": {}})
        with self.assertRaises(ValueError):
            apply_change(s, p, draft={})
        self.assertEqual(len(s.snapshot()[3]), 1)
        self.assertEqual(s.snapshot()[3][0].old, "cobalt")

    def test_stale_job_rejected_even_after_edit_reverted(self):
        s = self.store
        s.load(fixture())
        p = s.packet(3, [1])
        s.change(1, "A briefly different source.")
        s.change(1, fixture()[0].body)
        with self.assertRaises(ValueError):
            apply_change(s, p)
        self.assertFalse(s.snapshot()[3])

    def test_two_connections_see_changes_and_forget(self):
        s = self.store
        s.load(fixture())
        apply_change(s, s.packet(3, [1]))
        reader = Workspace(Store(self.path))
        self.addCleanup(reader.close)
        self.assertEqual(len(reader.view()[1]), 1)
        with self.assertRaises(PermissionError):
            reader.store.remember("not allowed")
        s.change(1)
        self.assertFalse(reader.view()[1])
        self.assertFalse(search(reader, "cobalt")["sources"])
        with self.assertRaises(KeyError):
            s.note(1)
        i = s.remember("Owner prefers Pine.")
        self.assertEqual(search(reader, "Pine")["sources"][0]["id"], i)
        self.assertFalse(s.db.execute("pragma foreign_key_check").fetchall())
