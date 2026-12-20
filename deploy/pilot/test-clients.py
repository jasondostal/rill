"""Exercise the deployed image shape with synthetic data only. Never uses RILL_HOST."""
import argparse
import contextlib
import hashlib
import json
import os
from pathlib import Path
import secrets
import subprocess
from tempfile import TemporaryDirectory
import time
from urllib.error import HTTPError, URLError
from urllib.request import build_opener, ProxyHandler, Request

here = Path(__file__).resolve().parent
root = here.parents[1]
http = build_opener(ProxyHandler({}))


def docker(*args, **kw):
    return subprocess.check_output(["docker", *args], text=True, **kw).strip()


def ready(host):
    for _ in range(150):
        try:
            with http.open(host + "/health", timeout=1):
                return
        except (URLError, OSError, TimeoutError):
            time.sleep(.2)
    raise TimeoutError(host)


@contextlib.contextmanager
def fixture(image):
    name = "pilot-" + secrets.token_hex(6)
    password = secrets.token_hex(20)
    docker("network", "create", name)
    try:
        with TemporaryDirectory() as tmp:
            db = docker("run", "-d", "--rm", "--network", name, "--network-alias", "db",
                        "-p", "127.0.0.1::8000", "surrealdb/surrealdb:v3.3.5", "start",
                        "--bind", "0.0.0.0:8000", "--user", "root", "--pass", password, "memory")
            try:
                ready("http://" + docker("port", db, "8000/tcp"))
                args = ["--network", name, "-p", "127.0.0.1::8080", "--memory=1g",
                        "-e", "RILL_DATA_DIR=/app", "-e", "RILL_AUTH_MODE=local"]
                for prefix, scheme in [("SURREAL_", "ws"), ("RILL_SURREAL_", "http")]:
                    for key, value in dict(URL=scheme + "://db:8000", USER="root",
                                           PASS=password, NS="fixture", DB="fixture").items():
                        args.extend(["-e", prefix + key + "=" + value])
                # No host bind mounts. The runner and the image can use different UIDs.
                client = Path(tmp) / "cli"
                token = None

                @contextlib.contextmanager
                def launch(ranking=True):
                    nonlocal token
                    flags = [] if ranking else ["-e", "RILL_LOCAL_RECALL_DIR="]
                    app = docker("run", "-d", *args, *flags, image)
                    try:
                        host = "http://" + docker("port", app, "8080/tcp")
                        ready(host)
                        if token is None:
                            token = docker("exec", app, "cat", "/app/initial-admin-token")
                            assert token
                            docker("cp", app + ":/usr/local/bin/rill", str(client))
                            client.chmod(0o700)
                        yield host, token
                    except Exception:
                        print(docker("logs", "--tail", "8", app, stderr=subprocess.STDOUT))
                        raise
                    finally:
                        docker("rm", "-f", app)
                yield launch, client
            finally:
                docker("rm", "-f", db)
    finally:
        docker("network", "rm", name)


def check(launch, client, options):
    def request(path, payload=None, method=None, **headers):
        req = Request(host + path, None if payload is None else json.dumps(payload).encode(),
                      {"Authorization": "Bearer " + token, "Content-Type": "application/json", **headers},
                      method=method)
        with http.open(req, timeout=20) as resp:
            return json.load(resp)

    def reject(path, payload, method="POST"):
        try:
            request(path, payload, method)
        except HTTPError as exc:
            assert exc.code == 400, exc.code
            return
        raise AssertionError("Accepted invalid write to " + path)

    def rpc(method, params):
        result = request("/mcp", dict(jsonrpc="2.0", id=1, method=method, params=params))
        assert "error" not in result, result
        return result["result"]

    def mcp(name, **args):
        out = rpc("tools/call", dict(name=name, arguments=args))
        assert not out.get("isError"), out
        return json.loads(out["content"][0]["text"])

    def cli(*args, data=""):
        return subprocess.check_output([client, *args], text=True, input=data, timeout=30,
                                      env={"RILL_HOST": host, "RILL_TOKEN": token})

    with launch() as (host, token):
        server = rpc("initialize", {"protocolVersion": "2025-11-25"})["serverInfo"]
        assert server["version"] == request("/health")["version"]
        assert cli("--version").strip() == "rill version " + server["version"]
        assert not request("/api/memories")["memories"]
        assert not request("/api/entities")["entities"]
        graph = request("/api/graph")
        assert graph["nodes"] == graph["edges"] == [] and graph["sources"] == {}
        assert request("/api/dreams/activity") == {"entries": []}
        tools = {t["name"]: t["inputSchema"] for t in rpc("tools/list", {})["tools"]}
        assert {"recall", "orient", "doc_get", "edit_memory", "list_memories"} <= tools.keys()
        assert not {"add_edge", "get_entity", "find_entity"}.intersection(tools)
        assert set(tools["remember"]["properties"]) == {"memory"}
        assert {"task", "project"} == tools["orient"]["properties"].keys()
        reject("/api/remember", {"summary": "no classification", "kind": "fact", "author": "test"})
        reject("/api/remember", {"memory": "one", "summary": "two", "kind": "fact"})
        reject("/api/remember", {"memory": None, "summary": "two", "kind": "fact"})
        raw = "Fixture lantern from the CLI."
        raw_id = json.loads(cli("remember", "--text", data=raw))["memory_id"]
        second = mcp("remember", memory="Cobalt kayak bookkeeping.")["memory_id"]
        assert raw not in mcp("orient")["rendered"]
        assert raw in mcp("orient", task="fixture lantern")["rendered"]
        item = mcp("get_memory", memory_id=second)
        assert item["memory"] == "Cobalt kayak bookkeeping." and "summary" not in item
        mcp("edit_memory", memory_id=second, memory="Emerald kayak bookkeeping.", open=True)
        briefing = cli("orient")
        assert "Emerald kayak" not in briefing and "Cobalt kayak" not in briefing
        assert second in [m["id"] for m in mcp("list_memories", open=True)["memories"]]
        assert "Emerald kayak" in cli("memories", "--open")
        assert "Emerald kayak" in cli("orient", "--task", "kayak bookkeeping")
        reject("/api/memory/" + second, {"summary": "x", "details": "other"}, "PATCH")
        reject("/api/memory/" + second, {"memory": "x", "summary": "y"}, "PATCH")
        assert "Emerald kayak" in cli("memory", second)
        cli("ping")
        saved = json.loads(cli("remember", "Navigation beacon", "--project", "fixture", "--model", "fixture-author"))["memory_id"]
        row = json.loads(cli("memory", saved, "--json"))
        assert row["memory"] == "Navigation beacon" and row["author"] == "fixture-author"
        assert row["project"] == "fixture" and "summary" not in row and "details" not in row
        checked = json.loads(cli("dream", "fingerprint", saved))
        fields = [saved, "fixture", row["memory"], "", row["updated_at"]]
        assert checked["text"] == row["memory"]
        assert checked["sha256"] == hashlib.sha256("\0".join(fields).encode()).hexdigest()
        cli("edit-memory", saved, "--memory", "Updated beacon", "--pinned")
        assert "Updated beacon" in cli("memory", saved)
        assert json.loads(cli("dream", "fingerprint", saved))["sha256"] != checked["sha256"]
        assert raw in cli("memories") and raw in cli("memory", raw_id)
        assert raw in cli("recall", "fixture lantern") and raw not in cli("orient")
        assert "beacon" in cli("orient", "--project", "fixture")
        cli("edit-memory", saved, "--pinned=false", "--due", "2099-01-01")
        assert "beacon" not in cli("orient", "--project", "fixture")
        cli("edit-memory", saved, "--outcome", "Done")
        final = json.loads(cli("memory", saved, "--json"))
        assert not final["pinned"] and not final["open"] and final["outcome"] == "Done"
        cli("forget", saved)
        status = json.loads(cli("dream", "status", "--json"))
        assert status["state"] == "manual" and request("/api/dreams/status")["manage"]
        assert json.loads(cli("dream", "reviews")) == {"reviews": []}
        reject("/api/dreams/not-a-review/visibility", {"hidden": True})
        reject("/api/dreams/not-a-review/visibility", {})
        profile = mcp("remember", memory="Rowan manages the gallery.")["memory_id"]
        packet = json.loads(cli("dream", "prepare", "--source", profile))
        assert len(packet["notes"]) == 1 and packet["notes"][0]["id"] == profile
        draft = {"model": "offline fixture", "findings": [
            {"section": "identity", "kind": "report", "scope": "role",
             "text": "Rowan runs the gallery.", "sources": [profile]}]}
        cli("dream", "submit", packet["id"], data=json.dumps(draft))
        assert "Rowan runs" not in cli("orient")
        assert not request("/api/dreams/activity")["entries"]
        cli("dream", "publish", packet["id"])
        assert "Rowan runs the gallery." in mcp("orient")["rendered"]
        published, = request("/api/dreams/activity")["entries"]
        assert published["type"] == "briefing" and published["inputs"][0]["id"] == profile
        assert published["findings"][0]["text"] == "Rowan runs the gallery."
        cli("edit-memory", profile, "--memory", "Rowan has retired.")
        assert "Rowan runs" not in cli("orient")
        assert not request("/api/dreams/activity")["entries"]
        cli("forget", profile)
        print("CLI passed. Capture, headers, read, pin, scope, follow-up, correction, reviewed profile, status and forget.")
        response = request("/api/recall", {"query": "fixture lantern", "explain": True})
        trace = response["trace"]
        if options.keyword:
            # The stock image deliberately has no ranker or embedding credentials.
            assert trace["candidates"]["keyword"] > 0 and "local" not in trace["candidates"], trace
            assert trace["unavailable"] == ["semantic"], trace
        else:
            assert trace["candidates"]["local"] > 0 and not trace.get("unavailable"), trace
            assert not response.get("caution")
            unknown = "Did Pine Automata approve the fixture lantern?"
            nearby = mcp("recall", query=unknown)
            assert nearby.get("caution") and nearby["memories"], nearby
            assert "Weak matches" in cli("recall", unknown)
        assert response["memories"][0]["memory"] == raw and "summary" not in response["memories"][0]
        if options.swift:
            swift = docker("run", "-i", "--rm", "--network", "host", "--user", "1000:1000",
                           "-v", str(options.swift.resolve()) + ":/check:ro", "swift:6.1-noble",
                           "/check", host.rsplit(":", 1)[-1], input=token + "\n")
            print(swift)
            corrected = mcp("get_memory", memory_id=raw_id)
            assert corrected["memory"].endswith("preserved suffix\n") and corrected["original"] == raw
            assert not corrected["pinned"]
        if options.web:
            subprocess.run(["node", here / "web-check.mjs", host], check=True, input=token,
                           text=True, env={k: os.environ[k] for k in ("HOME", "PATH", "CHROMIUM_PATH") if k in os.environ})
        assert "Emerald kayak" in cli("recall", "Emerald kayak", "--strategy", "literal")
        cli("forget", second)
        assert "Emerald kayak" not in cli("orient")
        assert "Emerald kayak" not in cli("recall", "kayak")
        print("MCP passed. Single-field input, task briefing, recall, correction, forget.")
    with launch(ranking=False) as (host, token):
        assert raw_id in cli("memories", "--json")
        cli("edit-memory", raw_id, "--memory", "Fallback lantern")
        assert "Fallback lantern" in cli("recall", "lantern")
        cli("remember", "Navigation beacon")
    with launch() as (host, token):
        assert "Fallback lantern" in cli("memory", raw_id)
        assert "Navigation beacon" in cli("memories")
        cli("forget", raw_id)
        assert raw_id not in cli("memories", "--json")
        print("Passed restarts and keyword writes." if options.keyword else
              "Passed worker shutdown, writes in keyword mode and re-enabling ranking.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("image")
    parser.add_argument("--swift", type=Path, help="Linux sidecar check executable")
    parser.add_argument("--keyword", action="store_true", help="Check the stock image without local models")
    parser.add_argument("--web", action="store_true")
    opts = parser.parse_args()
    with fixture(opts.image) as instance:
        check(*instance, opts)
