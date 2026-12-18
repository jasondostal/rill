import unittest

from evidence.index import Note
from evidence.repeats import distinct


def note(key, text, project="north"):
    return Note(key, text, f"2025-07-{key:02}T00:00:00Z", project)


class RepetitionTest(unittest.TestCase):
    def test_reversal_can_be_verbatim(self):
        old = note(1, "Tea only.")
        changed = note(2, "Now serve coffee.")
        again = note(3, old.body)
        self.assertEqual(distinct([old, changed, again]), [changed, again])

    def test_copy_has_no_independent_vote(self):
        default = note(1, "The gallery uses brass lamps.")
        update = note(2, "Switch the lobby lamps to copper.")
        copies = [
            note(j, default.body + tail)
            for j, tail in enumerate(
                (
                    " Copied from the previous chat.",
                    "\n\nArchived at the end of the session.",
                    " Recorded for handoff.",
                    "\r\nRecap for the next agent.",
                    " Transcribed from the transcript.",
                ),
                3,
            )
        ]
        self.assertEqual(distinct([default, update, *copies]), [default, update])
        # Without the source a labeled copy can be the only witness.
        self.assertEqual(distinct([update, copies[0]]), [update, copies[0]])

    def test_conditions_and_other_projects_are_evidence(self):
        source = note(1, "Keep the original plan.")
        others = [
            note(2, source.body, "east"),
            note(3, source.body + " Copied from the handoff.", "west"),
        ]
        tails = (
            " Except for the foyer.",
            " Recorded in the log, no longer valid.",
            " Filed after approval.",
            " Copied from the chat. Use zinc.",
            " Captured for session 2.",
            " Recorded privately for the west lobby.",
            " Updated for the next session.",
        )
        originals = [
            source,
            *others,
            *[note(j, source.body + tail) for j, tail in enumerate(tails, 4)],
        ]
        self.assertEqual(distinct(originals), originals)
