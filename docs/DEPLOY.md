# Deploying Rill

## New local installation

The included Compose stack builds the Go server and web app from the checkout. It binds both services to loopback. Use Docker Compose v2 or newer. For an existing database, read [Upgrade](#upgrade) first.

1. Copy `.env.example` to `.env`, set a unique `SURREAL_PASS` and restrict the file to your account. Leave the ports and database names at their defaults for these examples.
2. Run `RILL_ALLOW_REMOTE_SETUP=1 docker compose up -d --build --wait`. Docker forwards connections through its bridge. The temporary setting lets the setup form reach the new container from the host. Keep the stack private during this step.
3. Visit [setup](http://127.0.0.1:9090/setup) on the host and create the first administrator. The server closes registration once that account exists.
4. Run `docker compose up -d --no-deps --wait rill` to restore the loopback setup restriction. Sign in at [login](http://127.0.0.1:9090/login) and issue a token in Settings. Use a separate token per client with just the scopes it needs.
5. Set `RILL_HOST=http://127.0.0.1:9090` and `RILL_TOKEN` in your CLI environment. Run `rill ping` and `rill orient`. MCP clients use the same host with `/mcp` and an Authorization bearer header.

The initial bootstrap token is in `/var/lib/rill/initial-admin-token` on the application volume. It expires after seven days. Keep the file private and remove it after provisioning permanent access. Removing the file does not revoke the token. Manage tokens in Settings. Rill stores authentication events for 90 days.

The standard image supports keyword search, graph traversal and reviewed findings. The [local ranking build](../deploy/pilot/README.md) adds semantic search with an offline worker. No provider key is needed for either build. Remote embeddings, external dream agents and [automatic background review](background-review.md) require explicit configuration and can transmit text outside the server. Keep policies and keys outside images. Review comes disabled by default.

## Upgrade

The single-field capture contract is a breaking change from 0.5.x. Update the CLI, browser bundle and [Mac sidecar](../sidecar/README.md) together. Reconnect MCP clients and remove old authoring instructions that require kinds, summaries, entity lists or edges. The [capture guide](freeform-capture.md#agent-contract) describes the current tools.

* [Back up](RECOVERY.md) the database, service configuration and data volume. Rehearse a restore in isolation. The server applies the embedded schema when it starts.
* Confirm which database actually contains your data. The WebSocket connection uses `SURREAL_*` and the HTTP connection uses `RILL_SURREAL_*`. Older defaults could put auth and documents in `rill/rill` and memory in `rill/main`. The new Compose file sets the namespace and database for both from `SURREAL_NS` and `SURREAL_DB`. If an installation uses split stores, preserve both and reconcile a restored copy before changing those settings. Pointing both connections at an empty database will not migrate the records.
* Check the database version separately before replacing an existing database container. With a healthy compatible database already running, use `docker compose up -d --build --no-deps --wait rill` for the application. Confirm `/health`, sign-in, MCP discovery and prior memories before writing.
* Existing records retain their stored wording. A new note and its original event are committed together. Once a note has been captured, stay on a build that understands the note and journal schema. To disable optional local ranking, use an empty `RILL_LOCAL_RECALL_DIR` on the application and restart only that service.

## Authentication

`RILL_AUTH_MODE=local` uses username and password sessions. Personal access tokens authenticate MCP and CLI requests. For remote access use HTTPS. The web UI and API share an origin.

For a reverse proxy, set `RILL_AUTH_MODE=proxy`, configure `RILL_AUTH_PROXY_HEADER` and restrict `RILL_TRUSTED_PROXY_IPS` to the proxy addresses or CIDRs seen by Rill. Configure the proxy to remove any incoming identity header before setting the verified user's name. Keep the application port private.

For OpenID Connect, set `RILL_AUTH_MODE=oidc`, `RILL_OIDC_ENABLED=true`, `RILL_OIDC_ISSUER`, `RILL_OIDC_CLIENT_ID`, `RILL_OIDC_CLIENT_SECRET`, `RILL_PUBLIC_URL` and `RILL_TRUSTED_PROXY_IPS`. To limit MCP client redirect hosts, set the comma-separated `RILL_OAUTH_REDIRECT_HOSTS`. Keep credentials outside Git. For Compose, pass optional environment variables through a private override file.

## Storage

The `surreal_data` volume holds the database. The `rill_data` volume holds application files. Ordinary restarts preserve both. Use the [backup and recovery guide](RECOVERY.md) before replacing either volume.
