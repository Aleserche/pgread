# pgread

A one-shot read-only CLI for PostgreSQL triage: `schema` and `explain`.
Output is designed to be safe-to-share by default — it can be shown to a
human, attached to a ticket, or passed to an agent.

## Guarantees

- **Read-only.** Every session starts with
  `default_transaction_read_only=on`, and each command runs inside
  `BEGIN READ ONLY`. Timeouts are set as well: `statement_timeout` (5s),
  `lock_timeout` (500ms), and `idle_in_transaction_session_timeout` (10s).
- **No arbitrary SQL.** Only two commands are allowed: `schema`
  (parameterized system-catalog queries) and `explain` (a single statement
  over the extended protocol inside `EXPLAIN (FORMAT JSON)`).
- **The query never reaches argv and is never echoed.** For `explain`, query
  text is read only from stdin or `--file`; it is never printed, written to
  logs or errors, or stored on disk. The limit is 1 MiB. Multi-statement
  input is rejected by the server itself (prepared statement protocol).
- **`EXPLAIN ANALYZE` only with explicit `--analyze`.** It runs inside a
  READ ONLY transaction (the server rejects DML with SQLSTATE 25006) and is
  forbidden for superusers and members of `pg_read_server_files`,
  `pg_execute_server_program`, and `pg_write_server_files`.
- **No values or literals.** The plan output keeps only structural fields
  from a strict allowlist (nodes, relation/index, join type, costs, rows,
  buffers, and actual rows/time with `--analyze`). `Filter`, `Index Cond`,
  `Output`, `Sort Key`, `Join Filter`, and any unknown fields are dropped.
  The catalog output includes only names, types, NOT NULL flags, indexes,
  constraints, view columns, and base relations; default and check
  expressions, `viewdef`, function bodies, comments, RLS policies, partition
  bounds, and enum labels are excluded.
- **Normalized errors.** Only the SQLSTATE, a symbolic name from the built-in
  table, and a position (line/column) are shown. Server `message`, `Detail`,
  and `Hint` are never displayed. Network/TLS errors are reduced to static
  categories without addresses or host names.
- **Credentials.** The password is read only from `~/.pgpass` (or
  `PGPASSFILE`): a regular file with mode exactly `0600` owned by the current
  user, otherwise the tool refuses to run. `PGPASSWORD` is ignored, and a
  password or `passfile` inside a service file is refused. Passwords and
  connection strings never appear in argv, output, or errors.
- **TLS.** The default is `sslmode=verify-full`; any other value requires an
  explicit `--sslmode`.
- **Clean environment.** `PGPASSWORD`, `PGSERVICE`, `PGOPTIONS`,
  `PGSSLROOTCERT`, and the other `PG*` variables cannot silently affect the
  connection: pgread reads only `PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`,
  `PGSSLMODE`, `PGSERVICE`, `PGSERVICEFILE`, and `PGPASSFILE`, then clears
  the environment before calling the driver.
- **No temp files, caches, telemetry, or network access beyond the database
  connection.**

## Build and install

```sh
make build      # bin/pgread
make install    # ~/.local/bin/pgread
make test       # unit tests, no Docker required
make e2e        # integration tests (testcontainers-go, Docker required)
```

## Usage

```sh
# List schemas
pgread schema --service prod

# Objects in a schema
pgread schema app --host db.internal --dbname app --user triage

# Relation details (human-readable and JSON)
pgread schema app.customers --service prod
pgread schema app.customers --service prod --format json

# Query plan: the query is read only from stdin or --file
pgread explain --service prod < query.sql
pgread explain --service prod --format json --file query.sql

# Plan with actual execution (opt-in, non-superuser roles only)
pgread explain --service prod --user app_reader --analyze < query.sql

# Timeouts
pgread explain --service prod --timeout 15s --lock-timeout 1s < query.sql
```

Connection flags: `--service`, `--host`, `--port`, `--dbname`, `--user`,
`--sslmode`, `--timeout`, `--lock-timeout`. Source precedence:
**flags > service file > environment > defaults**. Service files
(`~/.pg_service.conf` or `PGSERVICEFILE`) support only `host`, `port`,
`dbname`, `user`, and `sslmode`; unknown keys are ignored. The `schema`
target is either `schema` or `schema.table`; flags and the positional
argument may appear in any order. Tunnels (`ssh -L`,
`kubectl port-forward`) stay outside the tool: pgread simply connects to
localhost.

## Output

- `human` (default) goes to stdout; errors go to stderr as
  `pgread: error: <description>`.
- `json` writes a single line of JSON to stdout (including errors).
  Envelope: `{"version":1,"kind":"schema_list|schema_detail|table_detail|explain|error", ...}`.
  Error:
  `{"version":1,"kind":"error","error":{"code":"42601","name":"syntax_error","line":1,"column":14}}`;
  the `message` field is present only for static errors produced by pgread
  itself.

Exit codes: `0` — success, `1` — runtime/configuration/connection error,
`2` — usage or input error.

## Limitations and residual risks

- Schema, table, column, index, constraint, view, function, trigger,
  sequence, and enum type names are part of the output. They are not
  considered "data", but if they are confidential, do not share the output.
- `--analyze` actually executes the query. A READ ONLY transaction blocks
  writes performed through SQL, but it cannot cancel external side effects
  of extensions or functions with side effects (for example, `dblink`, HTTP
  extensions, `pg_sleep`). Run `--analyze` only for trusted queries and under
  a role without superuser or file-access privileges.
- Even without `--analyze`, the PostgreSQL planner may evaluate functions
  marked `IMMUTABLE` during planning. Trust the functions in the schema of
  the database you connect to.
- The query text you pass on stdin is your responsibility: pgread never
  prints or stores it, but shell history may remember it when you use
  heredocs or pipes.
- Names containing a dot cannot be addressed via `schema.table`: only the
  first dot is used as a separator.

## Security

See [SECURITY.md](SECURITY.md) for the security model, known limitations, and how to report a vulnerability privately.

## License

MIT — see [LICENSE](LICENSE).
