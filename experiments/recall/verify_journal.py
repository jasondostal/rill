"""Test a real disposable Go server and its CLI against the local replay reader."""

import importlib.util
import json
import subprocess
from pathlib import Path
from tempfile import TemporaryDirectory
from types import SimpleNamespace

from evidence.client import inspect_source, search
from evidence.journal import Journal
from evidence.store import Workspace


def check(binary, host, token, _options):
    assert host.startswith("http://127.0.0.1:")

    def cli(*args, stdin=""):
        return subprocess.check_output(
            [binary, *args],
            text=True,
            input=stdin,
            timeout=60,
            env={"RILL_HOST": host, "RILL_TOKEN": token},
        )

    def remember(text):
        return json.loads(cli("remember", "--text", stdin=text))["memory_id"]

    def boundary():
        barrier = remember("Barrier")
        return json.loads(cli("memory", barrier, "--json"))["created_at"]

    def snapshot(limit, project=""):
        return json.loads(
            cli("dream", "replay", "--project", project, "--before", limit)
        )

    def results(packet):
        ws = Workspace(Journal(packet))
        try:
            hits = search(ws, "lamp", mode="recall", strategy="text")["sources"]
            for h in hits:
                src = inspect_source(ws, h["id"])
                assert src["rill"] == h["rill"] and src["body"] == h["excerpt"]
                assert src["replay"] == packet["id"]
            return {h["rill"]["id"]: h["excerpt"] for h in hits}
        finally:
            ws.close()

    original = "  The lobby lamp is <amber> & green.\r\n🌊\u2028End."
    first = remember(original)
    cutoff = boundary()
    old = snapshot(cutoff)
    assert results(old) == {first: original}

    changed = "Correction. The lobby lamp is blue."
    cli("edit-memory", first, "--memory", changed, "--project", "museum")
    other = remember("The archive lamp is white.")
    same = remember("The archive lamp is white.")
    limit = boundary()
    new = snapshot(limit, "museum")
    assert results(new) == {first: changed}
    assert len(new["inputs"][0]["events"]) == 2
    duplicate = snapshot(limit)
    assert len(results(duplicate)) == 1
    assert set(results(duplicate)) <= {same, other}
    assert len([r for r in duplicate["inputs"] if r.get("same_text_as")]) == 1
    assert snapshot(cutoff) == old

    cli("forget", first)
    assert not results(snapshot(cutoff))
    assert not results(snapshot(limit, "museum"))
    # A file exported previously is still readable until explicitly removed.
    assert results(old) == {first: original}
    print(
        "Replay, exact text, editing, scope, duplicate, cutoff and deletion checks passed."
    )


if __name__ == "__main__":
    path = Path(__file__).resolve().parents[2] / "scripts" / "test-capture.py"
    spec = importlib.util.spec_from_file_location("capture_trial", path)
    trial = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(trial)
    with TemporaryDirectory() as work:
        trial.main(Path(work), SimpleNamespace(hybrid=False), exercise=check)
