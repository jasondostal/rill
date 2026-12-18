# Back up and restore Rill

Make a fresh database export before an upgrade. Also save the private configuration and application data volume. The database can contain original notes, prior wording, documents, authentication records and client credentials. Store the backup outside the checkout and restrict access to the owner. Quiesce writes for a consistent cutover.

## Export the database

Use the SurrealDB CLI matching the server. These shell commands assume `SURREAL_USER` and `SURREAL_PASS` are set in the environment. Replace the example namespace, database and port with the values you verified on the source. Export each store if an older installation used more than one.

```sh
set -eu
umask 077
backup=$(mktemp -d "$HOME/rill-backup.XXXXXXXX")
surreal export --endpoint http://127.0.0.1:8000 \
  --namespace rill --database rill "$backup/data.surql"
test -s "$backup/data.surql"
gzip "$backup/data.surql"
(cd "$backup" && shasum -a 256 data.surql.gz > checksums)
```

Pass a filename to `surreal export` as shown. Redirecting stdout can mix log messages into the SQL file. A checksum verifies the stored bytes. To verify recovery, import the export on an isolated instance and inspect the data. Keep the original instance and its volumes intact.

## Rehearse on a fresh target

Use a separate machine, network or loopback port for a fresh SurrealDB. The commands below assume that only the **new** test server is listening on port 8001 and that the credentials in your shell apply to that test server. Use the original namespace and database names. Keep Rill disconnected from the target until the import finishes.

```sh
(cd "$backup" && shasum -a 256 -c checksums)
gzip -dc "$backup/data.surql.gz" > "$backup/restore.surql"
target=http://127.0.0.1:8001
surreal sql --endpoint "$target" <<'SQL'
DEFINE NAMESPACE rill;
USE NS rill;
DEFINE DATABASE rill;
SQL
surreal import --endpoint "$target" --namespace rill --database rill "$backup/restore.surql"
surreal sql --endpoint "$target" --namespace rill --database rill <<'SQL'
SELECT count() FROM memory GROUP ALL;
SELECT count() FROM memory WHERE is_active = true GROUP ALL;
SELECT count() FROM document GROUP ALL;
SELECT count() FROM mentions GROUP ALL;
SELECT count() FROM memory_event GROUP ALL;
SQL
```

Compare counts against the source at export time. Older installations can lack `memory_event`. Check known record IDs, original text, corrections, linked entities and documents. Verify a deleted record remains hidden. Protect or remove the decompressed copy after verification.

Start an isolated application against the restored database with a separate data directory. Check both `SURREAL_*` and `RILL_SURREAL_*`. Confirm sign-in, token access, `rill ping`, `rill orient` and a known search. Only switch the service to a verified target after accounting for any writes made since the export. Keep the prior store available until the cutover has been verified.
