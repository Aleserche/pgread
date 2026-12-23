# pgread

[![CI](https://github.com/Aleserche/pgread/actions/workflows/ci.yml/badge.svg)](https://github.com/Aleserche/pgread/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/Aleserche/pgread)](https://github.com/Aleserche/pgread/releases/latest)

A one-shot read-only CLI for PostgreSQL triage: `schema`, `explain`, and `stats`.
Output is designed to be safe-to-share by default — it can be shown to a
human, attached to a ticket, or passed to an agent.

![pgread demo](docs/demo.gif)

## Guarantees

- **Read-only.** Every session starts with
  `default_transaction_read_only=on`, and each command runs inside
  `BEGIN READ ONLY`. Timeouts are set as well: `statement_timeout` (5s),
  `lock_timeout` (500ms), and `idle_in_transaction_session_timeout` (10s).
  Duration flags have a minimum of 1ms.
- **No arbitrary SQL.** Only the fixed commands exist: `schema` and `stats`
  use parameterized system-catalog/statistics queries, and `explain` sends one
  statement over the extended protocol inside `EXPLAIN (FORMAT JSON)`.
- **The query never reaches argv and is never echoed.** For `explain`, query
  text is read only from stdin or `--file`; it is never printed, written to
  logs or errors, or stored on disk by pgread. The limit is 1 MiB.
  Multi-statement input is rejected by the server itself (prepared statement
  protocol).
- **`EXPLAIN ANALYZE` only with explicit `--analyze`.** It runs inside a
  READ ONLY transaction (the server rejects DML with SQLSTATE 25006) and is
  forbidden for superusers and members of `pg_read_server_files`,
  `pg_execute_server_program`, and `pg_write_server_files`. `--analyze` also
  requests `BUFFERS`; only allowlisted numeric buffer counters are shown.
- **No values or literals.** The plan output keeps only structural fields
  from a strict allowlist (nodes, relation/index, join type, costs, rows,
  timings, and allowlisted numeric buffer counters). `Filter`, `Index Cond`,
  `Output`, `Sort Key`, `Join Filter`, and any unknown fields are dropped.
  The catalog output includes only names, types, NOT NULL/identity/generated
  flags, indexes, constraints (type/columns/references/validated/deferrable),
  view columns and base relations, RLS enabled/forced flags, trigger
  structure (timing/events/level/enabled state/function identifier, without
  `WHEN` expressions or arguments), function signatures, and extension
  ownership markers; defaults, check expressions, `viewdef`, function bodies,
  comments, RLS policies, partition bounds, and enum labels are excluded.
  `stats` reads only cumulative counters, sizes, and timestamps from
  `pg_stat_user_tables`, `pg_stat_user_indexes`, `pg_statio_user_*`, and
  `pg_stat_database` — never row values, query text, or `application_name`.
- **Normalized errors.** Only the SQLSTATE, a symbolic name from the built-in
  table, and a position (line/column) are shown. Server `message`, `Detail`,
  and `Hint` are never displayed. Network/TLS errors are reduced to static
  categories without addresses or host names.
- **Credentials.** The password is read only from `~/.pgpass` (or
  `PGPASSFILE`): a regular file with mode exactly `0600` owned by the current
  user, otherwise the tool refuses to run. `PGPASSWORD` is ignored, and a
  password or `passfile` inside a service file is refused. Service files must
  be regular files owned by the current user or root and must not be writable
  by group or others. Passwords and connection strings never appear in argv,
  output, or errors.
- **TLS.** The default is `sslmode=verify-full`; any other value requires an
  explicit `--sslmode`.
- **Clean environment.** `PGPASSWORD`, `PGOPTIONS`, `PGSSLROOTCERT`, and other
  `PG*` variables cannot silently influence the connection: pgread reads only
  `PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`, `PGSSLMODE`, `PGSERVICE`,
  `PGSERVICEFILE`, and `PGPASSFILE`, then clears the environment before
  calling the driver.
- **No temp files, caches, telemetry, or network access beyond the database
  connection.**

## Supported platforms and PostgreSQL versions

- Linux and macOS (Unix-only; Windows is not supported).
- PostgreSQL 14 through 18. Some statistics fields that exist only on newer
  servers are included when available and omitted otherwise.

## Build and install

```sh
make build      # bin/pgread (version 0.1.0)
make install    # ~/.local/bin/pgread
make test       # unit tests, no Docker required
make e2e        # integration tests (testcontainers-go, Docker required)
```

Once the module is published:

```sh
go install github.com/Aleserche/pgread/cmd/pgread@latest
```

## Usage

```sh
# List schemas
pgread schema --service prod

# Objects in a schema (omit extension-owned objects when noisy)
pgread schema app --host db.internal --dbname app --user triage
pgread schema app --without-extension-objects

# Relation details (human-readable and JSON)
pgread schema app.customers --service prod
pgread schema app customers --service prod
pgread schema app.customers --service prod --format json

# Cumulative table/index statistics and sizes
pgread stats --service prod
pgread stats app --service prod
pgread stats app.customers --service prod --format json

# Query plan: the query is read only from stdin or --file
pgread explain --service prod < query.sql
pgread explain --service prod --format json --file query.sql

# Plan with actual execution and buffers (opt-in, non-superuser roles only)
pgread explain --service prod --user app_reader --analyze < query.sql

# Timeouts (minimum 1ms)
pgread explain --service prod --timeout 15s --lock-timeout 1s < query.sql

# Version
pgread --version
pgread version
```

Connection flags: `--service`, `--host`, `--port`, `--dbname`, `--user`,
`--sslmode`, `--timeout`, `--lock-timeout`. Source precedence:
**flags > service file > environment > defaults**. Service files
(`~/.pg_service.conf` or `PGSERVICEFILE`) support only `host`, `port`,
`dbname`, `user`, and `sslmode`; unknown keys are ignored. The `schema` and
`stats` target is `schema`, `schema.table`, or two positional arguments
`<schema> <table>` (the two-argument form handles schema names containing
dots). Names match exactly; unquoted SQL identifiers are not case-folded.
Flags and positional arguments may appear in any order. Tunnels (`ssh -L`,
`kubectl port-forward`) stay outside the tool: pgread simply connects to
localhost.

## Output

- `human` (default) goes to stdout; errors go to stderr as
  `pgread: error: <description>`.
- `json` writes a single line of JSON to stdout (including errors).
  Envelope: `{"version":1,"kind":"...", ...}` where `kind` is one of
  `schema_list`, `schema_detail`, `table_detail`, `explain`, `stats_list`,
  `stats_detail`, `stats_table`, or `error`. Error:
  `{"version":1,"kind":"error","error":{"code":"42601","name":"syntax_error","line":1,"column":14}}`;
  the `message` field is present only for static errors produced by pgread
  itself.
- Compatibility policy: the envelope `version` stays `1` for additive changes
  (new fields, new kinds, optional version-gated fields). A breaking change
  to existing field names or types bumps the version. `v0.1.0` is the initial
  contract.

Exit codes: `0` — success, `1` — runtime/configuration/connection error,
`2` — usage or input error.

## Limitations and residual risks

- Schema, table, column, index, constraint, view, function, trigger, sequence,
  and enum type names are part of the output. They are not considered "data",
  but if they are confidential, do not share the output. Extension-owned
  objects are marked (`extension: true`) and can be omitted with
  `--without-extension-objects`.
- `stats` output is aggregate workload metadata (scan/insert/update/delete
  counters, live/dead tuple estimates, sizes, and maintenance timestamps), not
  row values. Treat it according to your policy for sharing usage statistics.
- `--analyze` actually executes the query. A READ ONLY transaction blocks
  writes performed through SQL, but it cannot cancel external side effects
  of extensions or functions with side effects (for example, `dblink`, HTTP
  extensions, `pg_sleep`). Run `--analyze` only for trusted queries and under
  a role without superuser or file-access privileges.
- Even without `--analyze`, the PostgreSQL planner may evaluate functions
  marked `IMMUTABLE` during planning. Trust the functions in the schema of
  the database you connect to.
- pgread never prints, logs, or stores the query text, but the PostgreSQL
  server may log SQL statements or failing statements depending on its
  configuration (`log_statement`, `log_min_error_statement`, `auto_explain`,
  etc.), and `pg_stat_activity` or `pg_stat_statements` may observe the query
  while it runs. Server-side logging is outside pgread's control.
- The query text you pass on stdin is your responsibility: pgread never
  prints or stores it, but shell history may remember it when you use
  heredocs or pipes, and query files live on disk.
- Names containing a dot: use the two-argument form when the schema name
  itself contains a dot; the single-argument `schema.table` form splits at the
  first dot.

## Security

See [SECURITY.md](SECURITY.md) for the security model, known limitations, and
how to report a vulnerability privately.

## License

MIT — see [LICENSE](LICENSE).
