# Single-field capture pilot

The server accepts `{"memory":"the original words"}` from MCP and REST. The CLI, web app and sidecar in this checkout use the same contract. Reconnect MCP clients after switching versions. No agent-side graph annotation, duplicate check or type selection is required. Existing records stay readable. By default the service performs no generative inference. The optional [background worker](../../docs/background-review.md) reviews eligible notes under an explicit policy and spending limit.

## Build the local search image

Use Linux amd64, Go 1.26.12 or newer, Node.js 22.17 or newer, Docker and Python 3.12. Follow the [model export instructions](../../experiments/recall/README.md#try-the-local-models) to create `embed.json`, `embed.onnx`, `rank.json` and `rank.onnx` in a private model directory. Use a separate runtime virtual environment so the export tools stay outside the deployment. Run from the repository root.

```sh
python3.12 -m venv "$HOME/.venvs/rill-worker"
worker="$HOME/.venvs/rill-worker/bin/python"
"$worker" -m pip install -r experiments/recall/requirements-worker.txt
packages=$("$worker" -c 'import sysconfig; print(sysconfig.get_path("purelib"))')
(cd frontend && npm ci && npm run build)
deploy/pilot/build.sh "$packages" /absolute/path/to/models rill:pilot
```

The image contains the static server, embedded web app, Python worker and local models. The worker uses pipes and an in-memory index. It sees eligible note text and queries. The ranker requires no model-provider key. Keep any separate review key in a private read-only mount. The root Dockerfile gives a smaller keyword-only build with the same capture contract.

## Check the clients

Use a disposable fixture. The tests create a private database, serve the application on loopback and remove the containers on exit. Run as a user with access to Docker. Use `--keyword` with a standard image to check keyword search without the local worker.

```sh
python3 deploy/pilot/test-clients.py rill:pilot

# Optional Chromium and Swift network checks
(cd frontend && npx playwright install chromium)
checks=$(mktemp -d)
swiftc -parse-as-library sidecar/Sources/RillSidecar/API.swift deploy/pilot/ClientCheck.swift -o "$checks/rill-client-check"
python3 deploy/pilot/test-clients.py rill:pilot --web --swift "$checks/rill-client-check"
```

The Swift check compiles the real API client. Build and open the [native app](../../sidecar/README.md) on macOS to check the UI. Run `python3 scripts/test-capture.py` for separate replay and journal tests.

## Switch an existing installation

1. Back up the database, private data volume, service configuration and installed clients. Rehearse the restore in an isolated database. Verify counts and original content before and after starting this image on the copy.
2. Keep the WebSocket variables (`SURREAL_*`) and HTTP variables (`RILL_SURREAL_*`) pointed at the same namespace and database. Preserve authentication and data mounts. Update only the application image and remove remote embedding credentials. Use `docker compose up -d --no-deps rill` when the database is already running.
3. Verify `/health`, authenticated MCP discovery, the embedded UI, existing notes and a task-specific briefing. During warm-up keyword search remains available. After the log reports `local recall ready` check `rill recall "a known question" --explain` for local candidates. Check active counts and prior records again.
4. Install the matching CLI and sidecar. A new note should be visible from another client with its project and original wording intact. Verify scoped search and follow-ups.

If the ranker has trouble, set `RILL_LOCAL_RECALL_DIR` to an empty string in the application environment and recreate only that service. This preserves raw capture, search and edits. After new writes, stay on a build that understands notes and their journal. Restoring a pre-cutover snapshot can discard newer work.
