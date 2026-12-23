# Security Policy

`pgread` is a read-only PostgreSQL triage helper whose output is designed to be
safe-to-share. Security reports about data leaks, credential handling, or
read-only enforcement are especially welcome.

## Supported versions

`pgread` is pre-1.0. Only the latest commit on `main` (and the latest tagged
release, once one exists) receives security fixes.

- PostgreSQL 14 through 18.
- Linux and macOS (Unix-only).

## Security model

The guarantees below are described in detail in [README.md](README.md). In
short:

- **Read-only enforcement.** Sessions use `default_transaction_read_only=on`;
  every command runs inside `BEGIN READ ONLY` with statement, lock, and
  idle-in-transaction timeouts (duration flags have a 1ms minimum). Only the
  `schema`, `explain`, and `stats` commands exist; arbitrary SQL is never
  executed.
- **No data or literals in output.** `schema` reads structural catalog
  metadata only. `explain` filters the JSON plan through a strict allowlist
  of structural fields; expression-bearing fields (`Filter`, `Index Cond`,
  `Output`, `Sort Key`, ...) and unknown fields are dropped. Buffer counters
  are allowlisted by fixed key names and numeric values only. Defaults, check
  expressions, view definitions, function bodies, comments, RLS policies,
  partition bounds, and enum labels are excluded. `stats` reads only
  aggregate counters, sizes, and timestamps from PostgreSQL statistics views;
  it never reads row values, query text, or `application_name`.
- **Query text is never echoed.** For `explain`, the query is accepted only
  from stdin or `--file`, limited to 1 MiB, never printed, never logged, and
  never written to disk by pgread.
- **Normalized errors.** Only the SQLSTATE, a symbolic name from a static
  table, and an optional line/column are emitted. Server messages, detail,
  and hint are dropped; transport and TLS failures are mapped to fixed
  categories without addresses or host names.
- **Credential handling.** Passwords come only from `~/.pgpass` or the file
  named by `PGPASSFILE`, which must be a regular file with mode `0600` owned
  by the current user. `PGPASSWORD` is ignored; a `password` or `passfile`
  key inside a service file is refused. Service files must be regular files
  owned by the current user or root and must not be writable by group or
  others. Passwords and connection strings never appear in argv, output, or
  errors.
- **Transport.** `sslmode=verify-full` is the default; any other mode requires
  an explicit `--sslmode`.
- **Clean environment.** Only `PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`,
  `PGSSLMODE`, `PGSERVICE`, `PGSERVICEFILE`, and `PGPASSFILE` are read from
  the environment, after which all other `PG*` variables are cleared before
  the driver parses the connection settings.
- **No telemetry or extra network access.** `pgread` writes no temporary
  files or caches and connects only to the configured PostgreSQL server.

### `EXPLAIN ANALYZE`

`--analyze` is opt-in, runs inside a READ ONLY transaction (DML fails with
SQLSTATE 25006), and is refused for superusers and members of
`pg_read_server_files`, `pg_execute_server_program`, and
`pg_write_server_files`. It also requests `BUFFERS`; only allowlisted numeric
buffer counters are emitted. It is designed for trusted queries only; see
"Out of scope" below.

### Extension-owned objects

`schema` and `stats` mark objects owned by extensions (`extension: true`).
Use `--without-extension-objects` to omit them from schema listings and
per-schema statistics tables. Explicit relation targets are returned as
requested.

## Out of scope

The following are known limitations rather than vulnerabilities:

- **Schema identifiers are output.** Schema, relation, column, index,
  constraint, view, function, trigger, sequence, and enum type names are
  shown by design. Do not share output if identifiers themselves are
  confidential.
- **Statistics are aggregate workload metadata.** `stats` output includes
  cumulative counters, tuple estimates, sizes, and maintenance timestamps.
  These are not row values, but they can reveal workload volume and should be
  shared according to your policy for usage statistics.
- **External side effects of `--analyze`.** READ ONLY blocks writes made
  through SQL, but it cannot undo side effects performed outside the
  transaction by extensions or functions (for example `dblink`, HTTP
  extensions, notifications, or `pg_sleep`). The same applies to functions
  marked `IMMUTABLE` that the planner evaluates while planning `EXPLAIN`
  without `--analyze`. Run `--analyze` only for trusted queries and under a
  role without superuser or file-access privileges.
- **Server-side logging and observability.** pgread never prints, logs, or
  writes query text, but PostgreSQL itself may log statements or failing
  statements with literals depending on server settings (`log_statement`,
  `log_min_error_statement`, `auto_explain`, and similar), and
  `pg_stat_activity` or `pg_stat_statements` may observe the query while it
  runs or after it completes. Configure the server accordingly.
- **Compromised local account.** If an attacker can read your home directory,
  modify `~/.pgpass` or your service file, or observe your process
  environment, the tool's credential policy cannot protect you.
- **Query text stored by the shell or filesystem.** When you pass a query
  through a heredoc, pipe, or `--file`, shell history, editor backups, and the
  query file itself are outside `pgread`'s control.
- **Role privileges on the server.** Read-only is enforced by `pgread` and by
  PostgreSQL transactions, but you should still connect with the
  least-privilege role appropriate for triage.
- **Identifiers containing a dot.** The single-argument `schema.table` form
  splits at the first dot; use the two-argument `<schema> <table>` form when a
  schema name contains a dot. Names are matched exactly (no SQL case folding).
- **Dummy test credentials.** Passwords in the `e2e/` suite (for example
  `s3cr3t-pass` and `reader-pass`) belong to ephemeral local test containers
  created by the tests. They are not real credentials.

## Reporting a vulnerability

Please report suspected vulnerabilities privately through GitHub's private
vulnerability reporting:

1. Open the repository's **Security** tab on GitHub.
2. Click **Report a vulnerability** and describe the issue.

If private reporting is unavailable to you, contact the repository owner
through their GitHub profile before disclosing anything publicly. Do not open
a public issue for a suspected vulnerability.

Please include:

- the affected commit or version;
- the PostgreSQL version and connection mode (socket/TCP, TLS mode);
- exact steps or a minimal reproducer (commands, flags, environment
  variables, stdin/file input);
- what you expected to happen and what actually happened;
- the potential impact (for example: row value or literal leak, credential
  leak, bypass of read-only enforcement, TLS downgrade).

Do not attach real production data, real credentials, or real `.pgpass`
contents. Use synthetic canary strings instead.

Maintainers aim to acknowledge reports within a few days and to coordinate a
fix and disclosure timeline with the reporter. This is a small, pre-1.0
project: responses are best-effort, and there is no bug bounty.
