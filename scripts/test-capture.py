"""Smoke test the capture trial with a private, disposable local database."""

import argparse
import json
import os
from pathlib import Path
import secrets
import socket
import sys
import subprocess
from tempfile import TemporaryDirectory
import time
from urllib.error import URLError
from urllib.request import Request, build_opener, ProxyHandler


# All fixtures, including credentials, belong to this process.
http = build_opener(ProxyHandler({}))


def wait_for(url, proc=None):
    for _ in range(150):
        if proc is not None and proc.poll() is not None:
            raise RuntimeError("Trial server exited during startup")
        try:
            with http.open(url, timeout=1):
                return
        except (URLError, ConnectionError, TimeoutError):
            time.sleep(0.2)
    raise TimeoutError(url)


def trial_dream(cli):
    """One paid call with a fixed synthetic history in the disposable database."""
    # A separate, mixed history. Keep the expected interpretation and
    # proposed retrieval questions out of the model request.
    notes = [
        "February, recipe box. Lea picked the header with just the pencil and bin symbols.",
        "The seed exchange was moved indoors due to rain.",
        "April, trail planner. Lea said to leave the toolbar as just the pictograms.",
        "We fixed the planner's search index. It had skipped walks over ten miles.",
        "I bet Lea wants everything orange because of the new bike. Didn't ask.",
        "August, recipe box review. Lea sent the mockup back. Put Edit and Remove beside the two pictures, please.",
        "The club treasurer moved the picnic fund to a different envelope.",
        "October, trail planner. Lea kept the little pictures and had us put Save, Print and Share next to them.",
        "November, for the watch version only, Lea went with the pictures alone. There was no room for words.",
        "The club secretary says the seed exchange drew 35 visitors. The door counter was broken.",
        "Filed in December from the March recipe box session. Lea approved a star on its own for favorites.",
        "I mentioned my orange theory again at handoff. It was still just my hunch.",
    ]
    for note in notes:
        cli("remember", "--text", stdin=note)
    packet = json.loads(cli("dream", "prepare"))
    if sorted(n["memory"] for n in packet["notes"]) != sorted(notes):
        raise RuntimeError("Refusing to send unexpected notes")
    agent = Path(__file__).with_name("dream_openrouter.py")
    output = subprocess.check_output(
        [sys.executable, agent], input=json.dumps(packet), text=True, timeout=185,
        env={"OPENROUTER_API_KEY": os.environ["OPENROUTER_API_KEY"]},
    )
    cli("dream", "submit", packet["id"], stdin=output)
    review = json.loads(cli("dream", "inspect", packet["id"]))
    assert not review["published"]
    draft = review["output"]
    print(draft["model"], draft["settings"], "USD", draft["cost_usd"])
    numbers = {n["id"]: notes.index(n["memory"]) + 1 for n in packet["notes"]}
    for finding in draft["findings"]:
        print(finding["section"], finding["kind"], finding["scope"], finding["text"])
        for field in ("sources", "earlier", "exceptions", "contrary"):
            print(field, [numbers[key] for key in finding.get(field, [])])
    print("OpenRouter draft saved for inspection only in the disposable database.")


def trial_hybrid(cli):
    """Use the real embedding endpoint with only synthetic text."""
    from eval_dream import history, FRESH
    notes = history("single", "split") + [FRESH]
    ids = [json.loads(cli("remember", "--text", stdin=text))["memory_id"] for text in notes]
    queries = ["guide", "How should we package the pages for a new butterfly field guide?",
               "How did we deliver the latest bird and wildflower guides?"]
    for query in queries:
        response = json.loads(cli("recall", query, "--k", "3", "--explain", "--json"))
        trace = response["trace"]
        assert not trace.get("unavailable"), trace
        assert trace["candidates"]["semantic"] == len(notes), trace
        positions = [ids.index(item["id"]) + 1 for item in response["memories"]]
        print(query, trace["candidates"], "top three note positions", positions)
        if query == "guide":
            assert trace["candidates"]["keyword"] > 0
            assert any(len(hit["signals"]) > 1 for hit in response["memories"])
        else:
            assert {4, 5}.issubset(positions), "Later decisions fell outside the top three"
    # A reviewed finding reached via the two supporting notes, with no
    # direct term match. The first live dream also cited a grant application
    # as an exception. Test that the relevant guide still ranks ahead of it.
    packet = json.loads(cli("dream", "prepare"))
    draft = {"model": "fixture", "findings": [
        {"section": "preferences", "kind": "change", "scope": "Editions", "text": "Recent editions tend toward per-section PDFs.",
         "sources": [ids[3], ids[4]], "earlier": [ids[0], ids[2]], "exceptions": [ids[5], ids[11]]},
        {"section": "current_events", "kind": "report", "scope": "Trial", "text": "The scanner is fixed.", "sources": [ids[9]]}]}
    cli("dream", "submit", packet["id"], stdin=json.dumps(draft))
    cli("dream", "publish", packet["id"])
    for query in queries[:2]:
        result = json.loads(cli("recall", query, "--k", "3", "--explain", "--json"))
        assert not result["trace"].get("unavailable"), result["trace"]
        assert [f["text"] for f in result.get("findings", [])] == [draft["findings"][0]["text"]], result
        assert result["findings"][0]["exceptions"] == [ids[5], ids[11]]
        assert result["trace"]["candidates"]["evidence"] == 3
        assert {m["id"] for m in result["memories"]} == {ids[3], ids[4], ids[11]}, result
        print(query, "retrieved the two changes, their scoped exception and only the relevant finding.")


def local_evidence(call, cli):
    def remember(body, project, model):
        return call("remember", {"memory": body}, **{
            "X-LLM-Model": model, "X-Rill-Project": project,
        })["memory_id"]

    def search(query, **filters):
        response = call("recall", {"query": query, "explain": True, **filters})
        assert "local" in response["trace"]["candidates"], response["trace"]
        return {h["id"]: h for h in (response["memories"] or [])}

    def brief(task, project):
        args = {"task": task, "project": project}
        rendered = call("orient", args)["rendered"]
        assert "Local ranking unavailable" not in rendered
        assert json.loads(cli("orient", "--task", task, "--project", project, "--json"))["rendered"] == rendered
        return rendered

    first = remember("The gallery lantern needs an amber bulb.", "hall", "fixture")
    other = remember("The gallery lantern needs a white bulb.", "annex", "writer")
    second = remember("Only the west gallery lantern now needs a blue bulb.", "hall", "writer")
    cutoff = call("get_memory", {"memory_id": second})["created_at"]
    query = "Which color bulb does the gallery lantern need?"
    assert set(search(query, project="hall")) == {first, second}
    assert set(search(query, project="annex")) == {other}
    assert set(search(query, author="fixture")) == {first}
    assert set(search(query, project="hall", before=cutoff)) == {first}
    assert set(search(query, project="hall", since=cutoff, kind="note")) == {second}
    assert not search(query, kind="decision")
    text = brief(query, "hall")
    assert "amber" in text and "blue" in text and "white" not in text
    call("edit_memory", {"memory_id": second, "due": "2099-01-01"})
    assert "blue" not in brief(query, "hall")
    # Deliberate search can still find follow-ups while they are snoozed.
    assert "blue" in search(query, project="hall")[second]["memory"]
    call("edit_memory", {"memory_id": second, "outcome": "Checked"})
    assert "blue" in brief(query, "hall")
    call("edit_memory", {"memory_id": second, "memory": "Use violet for the west gallery lantern.",
                         "project": "annex"})
    assert set(search(query, project="hall")) == {first}
    assert "blue" not in brief(query, "hall")
    updated = search(query, project="annex")
    assert set(updated) == {other, second}
    assert updated[second]["memory"] == "Use violet for the west gallery lantern."
    assert "violet" in brief(query, "annex")
    for rec in [first, second, other]:
        call("forget", {"memory_id": rec})
    assert not search(query, project="annex")
    assert "violet" not in brief(query, "annex")
    assert "amber" not in brief(query, "hall")
    print("Local retrieval, scoping, time boundaries, follow-ups, moves and deletion passed.")

    original = "Print the lecture notes on both sides."
    room = "lecture"
    old = remember(original, room, "fixture")
    decision = remember("Correction. Print the lecture notes on one side only.", room, "owner")
    repeats = [remember(original + suffix, room, "writer") for suffix in (
        " Copied from the prior session.", " Recap for handoff.", " Logged in the work log.")]
    exception = remember(original + " Only for the guest speaker.", room, "writer")
    evidence = search("lecture notes", project=room)
    assert set(evidence) == {old, decision, exception}
    text = brief("How should we print the lecture notes?", room)
    assert all(i in text for i in (old, decision, exception))
    assert all(i not in text for i in repeats)
    for item in repeats:
        assert call("get_memory", {"memory_id": item})["memory"].startswith(original)
    for item in [old, decision, *repeats, exception]:
        call("forget", {"memory_id": item})
    print("Copies preserved by ID, independent correction and exception visible.")

    room = "mountains"
    before = remember("North Ridge has free camping in June.", room, "fixture")
    prior = remember("Camping at North Ridge requires a permit.", room, "fixture")
    name = remember("North Ridge was renamed Redwood.", room, "fixture")
    query = "When is camping free at Redwood?"
    text = brief(query, room)
    assert "possible name change in " + name in text
    assert all(i in text for i in (before, prior, name))
    call("forget", {"memory_id": name})
    text = brief(query, room)
    assert name not in text and "possible name change" not in text
    for item in [before, prior]:
        call("forget", {"memory_id": item})
    print("Project name evidence and deletion passed.")

    room = "music"
    concept = remember('The concert reminder started as "Bell" for the music club.', room, "fixture")
    earlier = remember("The Bell app tracks concert tickets. Build with --domain-identifier org.club.bell", room, "fixture")
    later = remember("Chime (bundle org.club.bell) passed App Review and went live.", room, "fixture")
    query = "What became of the concert reminder app?"
    text = brief(query, room)
    assert f"application identifier shared by {later} and {earlier}" in text
    found = search(query, project=room)
    assert list(found)[:2] == [later, earlier]
    assert found[later]["signals"][0]["via"] == "shared application identifier with " + earlier
    cutoff = call("get_memory", {"memory_id": later})["created_at"]
    assert later not in search(query, before=cutoff)
    call("forget", {"memory_id": earlier})
    text = brief(query, room)
    assert earlier not in text and "application identifier shared" not in text
    for hit in search(query, project=room).values():
        assert all("via" not in sig for sig in hit["signals"])
    for item in [concept, later]:
        call("forget", {"memory_id": item})
    print("Shared application identifier, cited sources, time cutoff and deletion passed.")

    # A previously published report cannot supply independent confirmation
    # of an older choice after a direct, same-topic correction.
    room = "newsletter"
    original = "The studio bulletin goes to the printer on Wednesdays."
    old = remember(original, room, "fixture")
    packet = json.loads(cli("dream", "prepare", "--project", room))
    draft = {"model": "fixture", "findings": [
        {"section": "decisions", "kind": "report", "scope": "studio bulletin",
         "text": original, "sources": [old]}]}
    cli("dream", "submit", packet["id"], stdin=json.dumps(draft))
    cli("dream", "publish", packet["id"])
    query = "studio bulletin"
    assert "outside this review" not in brief(query, room)
    new = remember("From now on, the studio bulletin goes to the printer on Thursdays.", room, "fixture")
    args = dict(query=query, project=room, explain=True, k=1)
    changed = call("recall", args)
    assert changed["memories"][0]["id"] == new
    report = changed["findings"][0]
    assert report["sources"] == [old] and report["newer_evidence"] == [new]
    assert report["possible_update"] == new and report["evidence_through"] == packet["cutoff"]
    assert changed["trace"]["candidates"]["evidence"] == 0
    assert "outside this review" in brief(query, room)
    assert "Check possible update " + new in cli("recall", query, "--project", room)
    call("forget", {"memory_id": new})
    restored = call("recall", args)
    assert restored["memories"][0]["id"] == old
    assert "newer_evidence" not in restored["findings"][0] and new not in json.dumps(restored)
    assert restored["trace"]["candidates"]["evidence"] == 1
    assert "outside this review" not in brief(query, room)
    call("forget", {"memory_id": old})
    assert not call("recall", args).get("findings")
    print("A correction led over a previous interpretation. Forgetting it restored the prior evidence.")


def smoke(binary, host, token, options):
    def cli(*args, stdin=""):
        return subprocess.check_output(
            [binary, *args], input=stdin, text=True, timeout=30,
            env={"RILL_HOST": host, "RILL_TOKEN": token},
        )

    if options.discover:
        import eval_discovery
        return eval_discovery.run(cli, os.environ["OPENROUTER_API_KEY"])
    if options.hybrid:
        return trial_hybrid(cli)
    if options.evaluate:
        import eval_dream
        return eval_dream.run(cli, os.environ["OPENROUTER_API_KEY"])
    if options.replay:
        import eval_replay
        return eval_replay.run(cli, os.environ["OPENROUTER_API_KEY"])

    def post(path, data, **headers):
        request = Request(host + path, json.dumps(data).encode(), {
            "Authorization": "Bearer " + token, "Content-Type": "application/json", **headers,
        })
        with http.open(request, timeout=30) as response:
            return json.load(response)

    def rpc(method, params, **headers):
        reply = post("/mcp", {"jsonrpc": "2.0", "id": 1, "method": method,
                              "params": params}, **headers)
        assert "error" not in reply, reply
        return reply["result"]

    def call(name, args, **headers):
        result = rpc("tools/call", {"name": name, "arguments": args}, **headers)
        return json.loads(result["content"][0]["text"])

    tools = rpc("tools/list", {})["tools"]
    recall = next(t for t in tools if t["name"] == "recall")
    assert recall["inputSchema"]["properties"]["strategy"]["enum"] == ["auto", "text", "literal"]
    remember = next(t for t in tools if t["name"] == "remember")
    assert remember["description"] == "Record a memory in your own words."
    assert list(remember["inputSchema"]["properties"]) == ["memory"]
    assert "add_edge" not in {t["name"] for t in tools}
    note = "  Upgraded the dev database.\r\n" + ("☕ " * 400) + "tailmarker\n"
    saved = call("remember", {"memory": note}, **{
        "X-LLM-Model": "trial-model", "X-Agent-Harness": "fixture", "X-Rill-Project": "demo",
    })
    item = json.loads(cli("memory", saved["memory_id"], "--json"))
    assert item["original"] == item["memory"] == note and "summary" not in item
    assert item["source"] == "mcp" and item["author"] == "trial-model"
    assert "valid_from" not in item
    trace = call("recall", {"query": "tailmarker", "since": item["created_at"], "explain": True})
    if getattr(options, "local_models", None):
        assert trace["trace"]["candidates"]["local"] == 1
        assert trace["memories"][0]["signals"] == [{"channel": "local", "rank": 1}]
    else:
        assert trace["trace"]["unavailable"] == ["semantic"]
        assert trace["memories"][0]["signals"] == [{"channel": "keyword", "rank": 1}]
    assert not json.loads(cli("recall", "tailmarker", "--before", item["created_at"], "--json"))["memories"]
    assert call("recall", {"query": "tailmarker", "project": "demo"})["memories"][0]["id"] == item["id"]
    assert not call("recall", {"query": "tailmarker", "project": "other"})["memories"]
    for strategy, query, channel in [
        ("literal", "☕ TAILMARKER", "literal"), ("text", "tailmarker", "keyword")
    ]:
        direct = call("recall", {"strategy": strategy, "query": query, "explain": True})
        assert direct == json.loads(cli("recall", query, "--strategy", strategy, "--explain", "--json"))
        assert direct["trace"] == {"candidates": {channel: 1}}
        assert direct["memories"][0]["memory"] == note
        assert direct["memories"][0]["signals"] == [{"channel": channel, "rank": 1}]
        assert not call("recall", {"strategy": strategy, "query": query, "before": item["created_at"]})["memories"]
    print("Literal and keyword search returned raw sources over MCP and CLI.")
    assert "Upgraded" in cli("orient", "--project", "demo")
    assert "Upgraded" not in cli("orient", "--project", "other")
    print("MCP discovery, provenance, search and project orientation passed.")

    text = "First reboot went fine.\n"
    saved = json.loads(cli("remember", "--text", stdin=text))
    restored = call("get_memory", saved)
    replay = ("dream", "replay", "--project", "demo", "--before", restored["created_at"])
    first = json.loads(cli(*replay))
    assert first["id"].startswith("replay:") and not first["approximate"]
    assert [n["memory"] for n in first["notes"]] == [note]
    replay_draft = {"model": "fixture", "findings": [
        {"section": "project_state", "kind": "report", "scope": "Trial", "text": "Upgraded.", "sources": [item["id"]]}]}
    check = cli(*replay, "--check", first["id"], stdin=json.dumps(replay_draft))
    assert json.loads(check) == {"id": first["id"], "validated": True}
    assert not json.loads(cli("dream", "replay", "--before", restored["created_at"]))["notes"]
    assert restored["original"] == text and restored["source"] == "rest"
    assert not restored.get("author")
    assert "First reboot" in cli("recall", "reboot")
    cli("edit-memory", saved["memory_id"], "--memory", "Check again")
    call("edit_memory", {**saved, "due": "2039-01-01"})
    assert call("get_memory", saved)["open"]
    assert "Check again" not in cli("orient")
    call("edit_memory", {**saved, "outcome": "Verified"})
    assert not call("get_memory", saved)["open"]
    assert "Verified" not in cli("orient")
    assert call("get_memory", saved)["outcome"] == "Verified"
    print("CLI, correction, snoozing and closing a follow-up passed.")

    # Emulate an offline agent with transparent, synthetic inputs. The agent
    # has no access to the CLI token and cannot publish by returning JSON.
    agent = """
import json, os, sys
assert 'RILL_TOKEN' not in os.environ
p = json.load(sys.stdin)
assert p['project'] == 'demo' and len(p['notes']) == 1
assert p['notes'][0]['memory'].endswith('tailmarker\\n')
finding = {'section': 'project_state', 'kind': 'report', 'scope': 'Trial', 'text': 'Migrationmarker verified.',
           'sources': [p['notes'][0]['id']]}
print(json.dumps({'model': 'synthetic', 'seed': 5, 'cost_usd': 0, 'findings': [finding]}))
"""
    draft = json.loads(cli("dream", "run", "--project", "demo", "--", sys.executable, "-c", agent))
    assert not draft["published"] and draft["output"]["seed"] == 5
    assert "Migrationmarker" not in cli("orient", "--project", "demo")
    assert not call("recall", {"query": "migrationmarker"}).get("findings")
    reviewed = json.loads(cli("dream", "inspect", draft["id"]))
    assert reviewed["output"]["findings"][0]["sources"] == [item["id"]]
    evidence = cli("dream", "inspect", draft["id"], "--evidence")
    assert all(word in evidence for word in ("Migrationmarker", "Support", "tailmarker", "trial-model", "published=false"))
    assert json.loads(cli("dream", "publish", draft["id"]))["published"]
    packet = json.loads(cli("dream", "prepare"))
    assert len(packet["notes"]) == 1 and packet["notes"][0]["id"] == saved["memory_id"]
    global_draft = {"model": "synthetic", "findings": [
        {"section": "current_events", "kind": "report", "scope": "Trial", "text": "The follow-up is complete.",
         "sources": [saved["memory_id"]]}]}
    cli("dream", "submit", packet["id"], stdin=json.dumps(global_draft))
    cli("dream", "publish", packet["id"])
    briefing = call("orient", {"project": "demo"})["rendered"]
    assert "Migrationmarker" in briefing and "follow-up is complete" in briefing
    assert "Migrationmarker" not in cli("orient")
    hits = call("recall", {"query": "migrationmarker", "project": "demo"})
    assert len(hits["findings"]) == 1 and hits["findings"][0]["run_id"] == draft["id"]
    assert [hit["id"] for hit in hits["memories"]] == [item["id"]]
    assert "evidence #1" in cli("recall", "migrationmarker", "--explain")
    assert "Migrationmarker" in cli("recall", "migrationmarker")
    assert not call("recall", {"query": "migrationmarker", "project": "other"}).get("findings")
    print("Offline proposal, review, publication and targeted retrieval passed.")

    corrected = call("edit_memory", {"memory_id": item["id"], "memory": "Second reboot.",
                                     "pinned": True})
    assert corrected["original"] == note and corrected["pinned"]
    assert "Second reboot" in cli("orient", "--project", "demo")
    assert "Migrationmarker" not in cli("orient", "--project", "demo")
    assert not call("recall", {"query": "migrationmarker"}).get("findings")
    assert json.loads(cli(*replay)) == first
    historical = cli(*replay, "--check", first["id"], "--evidence", stdin=json.dumps(replay_draft))
    assert "tailmarker" in historical and "Second reboot" not in historical
    cli("forget", item["id"])
    assert not json.loads(cli(*replay))["notes"]
    print("Replay excludes the boundary, ignores later edits and respects forgetting.")
    assert call("get_memory", {"memory_id": item["id"]}) is None
    assert not call("recall", {"query": "reboot", "project": "demo"})["memories"]
    assert "Second reboot" not in cli("orient", "--project", "demo")
    print("Correction, pinning and forgetting passed.")
    cli("forget", saved["memory_id"])
    if getattr(options, "local_models", None):
        local_evidence(call, cli)
    if options.openrouter:
        trial_dream(cli)
    else:
        # Exercise the exact historical fixtures without a network call.
        sys.dont_write_bytecode = True
        import eval_replay
        for old, new in (("single", "split"), ("split", "single")):
            packet, hits, ids = eval_replay.rewind(cli, old, new)
            assert "butterfly" not in json.dumps([packet, hits])
            for record_id in ids:
                cli("forget", record_id)
        print("Historical decisions, retellings and later edits stayed out of replay.")


def main(work, options, exercise=None):
    binary = work / "rill"
    subprocess.run(["go", "build", "-o", binary, "./cmd/rill"], check=True,
                   cwd=Path(__file__).resolve().parents[1])
    password = secrets.token_hex(20)
    container = subprocess.check_output([
        "docker", "run", "-d", "--rm", "-p", "127.0.0.1::8000",
        "surrealdb/surrealdb:v3.3.5", "start", "--bind", "0.0.0.0:8000",
        "--user", "root", "--pass", password, "memory",
    ], text=True).strip()
    try:
        db = subprocess.check_output(["docker", "port", container, "8000/tcp"], text=True).strip()
        wait_for("http://" + db + "/health")
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = str(sock.getsockname()[1])
        host = "http://127.0.0.1:" + port
        env = {"HOME": str(work), "RILL_BIND": "127.0.0.1", "RILL_PORT": port,
               "RILL_DATA_DIR": str(work)}
        if models := getattr(options, "local_models", None):
            assert not options.hybrid
            env.update(RILL_LOCAL_RECALL_DIR=str(Path(__file__).resolve().parents[1] / "experiments/recall"),
                       RILL_LOCAL_PYTHON=sys.executable, RILL_LOCAL_MODELS=str(Path(models).resolve()))
        if options.hybrid:
            env.update(RILL_FREEFORM_EMBEDDINGS="1", OPENROUTER_API_KEY=os.environ["OPENROUTER_API_KEY"])
        for prefix, scheme in [("SURREAL_", "ws"), ("RILL_SURREAL_", "http")]:
            env.update({prefix + "URL": scheme + "://" + db, prefix + "USER": "root",
                        prefix + "PASS": password, prefix + "NS": "trial", prefix + "DB": "trial"})
        with subprocess.Popen([binary, "serve"], cwd=work, env=env) as proc:
            try:
                wait_for(host + "/health", proc)
                (exercise or smoke)(binary, host, (work / "initial-admin-token").read_text().strip(), options)
            finally:
                proc.terminate()
    finally:
        subprocess.run(["docker", "rm", "-f", container], check=True, stdout=subprocess.DEVNULL)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    live = parser.add_mutually_exclusive_group()
    live.add_argument("--openrouter", action="store_true",
                      help="Make one paid OpenRouter request using only synthetic notes")
    live.add_argument("--evaluate", action="store_true",
                      help="Compare three briefings on synthetic choices (eight paid OpenRouter calls)")
    live.add_argument("--replay", action="store_true",
                      help="Replay withheld synthetic decisions (six paid OpenRouter calls)")
    live.add_argument("--discover", action="store_true",
                      help="Check blind discovery and retrieval (six synthetic OpenRouter calls)")
    live.add_argument("--hybrid", action="store_true",
                      help="Test hybrid retrieval (17 synthetic OpenRouter embedding requests)")
    live.add_argument("--local-models", type=Path,
                      help="Use this interpreter and local ONNX models to test ranking through MCP")
    args = parser.parse_args()
    if (args.openrouter or args.evaluate or args.replay or args.hybrid or args.discover) and not os.getenv("OPENROUTER_API_KEY"):
        parser.error("Live tests require OPENROUTER_API_KEY")
    with TemporaryDirectory() as directory:
        main(Path(directory), args)
