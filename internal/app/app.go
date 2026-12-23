// Package app implements the pgread command-line interface.
package app

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Aleserche/pgread/internal/catalog"
	"github.com/Aleserche/pgread/internal/pgerr"
	"github.com/Aleserche/pgread/internal/plan"

	"github.com/jackc/pgx/v5"
)

const (
	// Version is the output schema version.
	Version = 1
	// maxQueryBytes is the hard input limit for EXPLAIN queries.
	maxQueryBytes = 1 << 20

	second      = time.Second
	millisecond = time.Millisecond
	hour        = time.Hour
)

// BuildVersion is the pgread release version, injected by the Makefile via
// -ldflags "-X github.com/Aleserche/pgread/internal/app.BuildVersion=...".
// When empty or "dev", version output falls back to Go build info.
var BuildVersion = "dev"

func effectiveVersion() string {
	if BuildVersion != "" && BuildVersion != "dev" {
		return strings.TrimPrefix(BuildVersion, "v")
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return strings.TrimPrefix(bi.Main.Version, "v")
	}
	if BuildVersion != "" {
		return BuildVersion
	}
	return "dev"
}

type connFlags struct {
	service, host, dbname, user, sslmode string
	port                                 int
	timeout, lockTimeout                 time.Duration
	effectiveTimeout, effectiveLock      time.Duration
	set                                  map[string]bool
}

func newConnFlags() *connFlags {
	return &connFlags{
		timeout:     5 * second,
		lockTimeout: 500 * millisecond,
		set:         map[string]bool{},
	}
}

func (c *connFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&c.service, "service", "", "")
	fs.StringVar(&c.host, "host", "", "")
	fs.IntVar(&c.port, "port", 0, "")
	fs.StringVar(&c.dbname, "dbname", "", "")
	fs.StringVar(&c.user, "user", "", "")
	fs.StringVar(&c.sslmode, "sslmode", "", "")
	fs.DurationVar(&c.timeout, "timeout", c.timeout, "")
	fs.DurationVar(&c.lockTimeout, "lock-timeout", c.lockTimeout, "")
}

func (c *connFlags) recordSet(fs *flag.FlagSet) {
	fs.Visit(func(f *flag.Flag) { c.set[f.Name] = true })
}

func parsePort(s string) (int, bool) {
	p, err := strconv.Atoi(s)
	if err != nil || p < 1 || p > 65535 {
		return 0, false
	}
	return p, true
}

func osUserName() (string, *pgerr.Error) {
	u, err := user.Current()
	if err != nil || u.Username == "" {
		return "", pgerr.Config("user_unavailable", "could not determine the current user name; pass --user")
	}
	return u.Username, nil
}

func kvQuote(v string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range v {
		if r == '\\' || r == '\'' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('\'')
	return b.String()
}

func itoa(i int) string     { return strconv.Itoa(i) }
func itoa64(i int64) string { return strconv.FormatInt(i, 10) }

// peekFormat finds the requested --format early so that even flag-parsing and
// configuration errors are rendered in the requested output format.
func peekFormat(args []string) string {
	out := "human"
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return out
		case a == "--format" && i+1 < len(args):
			out = args[i+1]
		case strings.HasPrefix(a, "--format="):
			out = strings.TrimPrefix(a, "--format=")
		}
	}
	if out == "json" {
		return "json"
	}
	return "human"
}

// Run executes pgread and returns the process exit code.
func Run(args []string, in io.Reader, out, errOut io.Writer) int {
	if len(args) == 0 {
		printUsage(errOut)
		return 2
	}
	format := peekFormat(args[1:])
	renderErr := func(e *pgerr.Error) int {
		if format == "json" {
			_ = writeJSON(out, errorEnvelope{Version: Version, Kind: "error", Error: e})
		} else {
			fmt.Fprintf(errOut, "pgread: error: %s\n", e.Error())
		}
		if e.Code == "usage" || e.Code == "input" {
			return 2
		}
		return 1
	}

	switch args[0] {
	case "help", "-h", "--help":
		printUsage(out)
		return 0
	case "version", "-version", "--version":
		if len(args) != 1 {
			return renderErr(pgerr.Usage("too_many_arguments", "version takes no arguments"))
		}
		fmt.Fprintf(out, "pgread %s\n", effectiveVersion())
		return 0
	case "schema":
		if e := runSchema(args[1:], out); e != nil {
			return renderErr(e)
		}
		return 0
	case "explain":
		if e := runExplain(args[1:], in, out); e != nil {
			return renderErr(e)
		}
		return 0
	case "stats":
		if e := runStats(args[1:], out); e != nil {
			return renderErr(e)
		}
		return 0
	default:
		return renderErr(pgerr.Usage("unknown_command", "unknown command; use schema, explain, stats, or version"))
	}
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `pgread - read-only PostgreSQL triage helper

Usage:
  pgread schema  [connection flags] [--format human|json] [--without-extension-objects] [schema | schema.table | schema table]
  pgread explain [connection flags] [--format human|json] [--analyze] [--file PATH]
  pgread stats   [connection flags] [--format human|json] [--without-extension-objects] [schema | schema.table | schema table]
  pgread version
  pgread help

Commands:
  schema   list schemas, objects of a schema, or structural details of one relation
  explain  show the filtered plan of one SQL statement read from stdin or --file
  stats    show cumulative table/index statistics and sizes (never row values)
  version  print the pgread version

Connection flags (precedence: flags > service file > environment > defaults):
  --service NAME        section of ~/.pg_service.conf (or PGSERVICE)
  --host HOST           default localhost  (env PGHOST)
  --port PORT           default 5432       (env PGPORT)
  --dbname NAME         default = user     (env PGDATABASE)
  --user NAME           default = OS user  (env PGUSER)
  --sslmode MODE        default verify-full (env PGSSLMODE); disable|allow|prefer|require|verify-ca|verify-full
  --timeout DURATION    statement_timeout, default 5s (minimum 1ms)
  --lock-timeout DUR    lock_timeout, default 500ms (minimum 1ms)

Command flags:
  --format human|json   output format (default human)
  --analyze             explain only: execute inside READ ONLY and request BUFFERS (not allowed for superusers/file roles)
  --file PATH           explain only: read query from PATH instead of stdin
  --without-extension-objects  schema/stats: omit objects owned by extensions

Targets: schema, schema.table, or two positional arguments <schema> <table>
(the two-argument form handles schema names containing dots). Names match
exactly; unquoted SQL identifiers are not case-folded.

The password is read only from ~/.pgpass (or PGPASSFILE), which must be a
regular file with mode 0600 owned by you. PGPASSWORD and passwords inside
service files are ignored/refused. Query text is never accepted as a command
line argument and is never echoed. Output never contains row values, literals,
SQL expressions or raw server error messages.

Exit codes: 0 success, 1 runtime/config error, 2 usage/input error.
`)
}

func printSchemaUsage(w io.Writer) {
	fmt.Fprint(w, "Usage: pgread schema [connection flags] [--format human|json] [--without-extension-objects] [schema | schema.table | schema table]\n")
}

func printExplainUsage(w io.Writer) {
	fmt.Fprint(w, "Usage: pgread explain [connection flags] [--format human|json] [--analyze] [--file PATH] < query.sql\n")
}

func printStatsUsage(w io.Writer) {
	fmt.Fprint(w, "Usage: pgread stats [connection flags] [--format human|json] [--without-extension-objects] [schema | schema.table | schema table]\n")
}

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parseInterspersed allows flags and positional arguments in any order
// (the standard flag package stops at the first positional argument).
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if len(a) > 1 && a[0] == '-' {
			name := strings.TrimLeft(a, "-")
			hasVal := false
			if idx := strings.IndexByte(name, '='); idx >= 0 {
				name = name[:idx]
				hasVal = true
			}
			flags = append(flags, a)
			if hasVal {
				continue
			}
			f := fs.Lookup(name)
			if f == nil {
				continue
			}
			if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
				continue
			}
			if i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		pos = append(pos, a)
	}
	if err := fs.Parse(flags); err != nil {
		return nil, err
	}
	return pos, nil
}

func runSchema(args []string, out io.Writer) *pgerr.Error {
	fs := newFlagSet("schema")
	cf := newConnFlags()
	cf.register(fs)
	format := fs.String("format", "human", "")
	withoutExt := fs.Bool("without-extension-objects", false, "")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printSchemaUsage(out)
			return nil
		}
		return pgerr.Usage("invalid_flags", "invalid command-line flags")
	}
	if *format != "human" && *format != "json" {
		return pgerr.Usage("invalid_format", "--format must be human or json")
	}
	schemaName, tableName, isTable, terr := parseTargetArgs(pos)
	if terr != nil {
		return terr
	}
	cf.recordSet(fs)

	cfg, perr := resolveConn(cf)
	if perr != nil {
		return perr
	}
	ctx, cancel := context.WithTimeout(context.Background(), overallTimeout(cf))
	defer cancel()

	if len(pos) == 0 {
		var list []catalog.SchemaSummary
		if e := withTx(ctx, cfg, func(tx pgx.Tx) *pgerr.Error {
			var err error
			list, err = catalog.ListSchemas(ctx, tx)
			if err != nil {
				return pgerr.FromDB(err, "")
			}
			return nil
		}); e != nil {
			return e
		}
		if *format == "json" {
			if err := writeJSON(out, schemaListEnvelope{Version: Version, Kind: "schema_list", Schemas: list}); err != nil {
				return pgerr.Local("internal", "output_error", "could not write output")
			}
			return nil
		}
		return renderSchemaListHuman(out, list)
	}

	if isTable {
		var detail *catalog.TableDetail
		if e := withTx(ctx, cfg, func(tx pgx.Tx) *pgerr.Error {
			var err error
			detail, err = catalog.Table(ctx, tx, schemaName, tableName)
			if errors.Is(err, catalog.ErrNotFound) {
				return &pgerr.Error{Code: "not_found", Name: "relation_not_found", Message: "relation not found"}
			}
			if err != nil {
				return pgerr.FromDB(err, "")
			}
			return nil
		}); e != nil {
			return e
		}
		if *format == "json" {
			if err := writeJSON(out, tableDetailEnvelope{Version: Version, Kind: "table_detail", TableDetail: detail}); err != nil {
				return pgerr.Local("internal", "output_error", "could not write output")
			}
			return nil
		}
		return renderTableDetailHuman(out, detail)
	}

	var detail *catalog.SchemaDetail
	if e := withTx(ctx, cfg, func(tx pgx.Tx) *pgerr.Error {
		var err error
		detail, err = catalog.SchemaObjects(ctx, tx, schemaName)
		if errors.Is(err, catalog.ErrNotFound) {
			return &pgerr.Error{Code: "not_found", Name: "schema_not_found", Message: "schema not found"}
		}
		if err != nil {
			return pgerr.FromDB(err, "")
		}
		return nil
	}); e != nil {
		return e
	}
	if *withoutExt {
		filterSchemaDetail(detail)
	}
	if *format == "json" {
		if err := writeJSON(out, schemaDetailEnvelope{Version: Version, Kind: "schema_detail", SchemaDetail: detail}); err != nil {
			return pgerr.Local("internal", "output_error", "could not write output")
		}
		return nil
	}
	return renderSchemaDetailHuman(out, detail)
}

// parseTargetArgs accepts no target, one target (schema or schema.table), or
// two explicit positional arguments (<schema> <table>) which make schema names
// containing dots addressable.
func parseTargetArgs(pos []string) (schemaName, tableName string, isTable bool, e *pgerr.Error) {
	switch len(pos) {
	case 0:
		return "", "", false, nil
	case 1:
		schemaName, tableName, isTable = splitTarget(pos[0])
		if schemaName == "" || (isTable && tableName == "") {
			return "", "", false, pgerr.Usage("invalid_target", "target must be schema, schema.table, or schema table")
		}
		return schemaName, tableName, isTable, nil
	case 2:
		if pos[0] == "" || pos[1] == "" {
			return "", "", false, pgerr.Usage("invalid_target", "target must be schema, schema.table, or schema table")
		}
		return pos[0], pos[1], true, nil
	default:
		return "", "", false, pgerr.Usage("too_many_arguments", "accepts at most two target arguments: schema or schema table")
	}
}

func filterSchemaDetail(d *catalog.SchemaDetail) {
	rels := make([]catalog.Relation, 0, len(d.Relations))
	for _, r := range d.Relations {
		if !r.Extension {
			rels = append(rels, r)
		}
	}
	d.Relations = rels
	seqs := make([]catalog.Sequence, 0, len(d.Sequences))
	for _, s := range d.Sequences {
		if !s.Extension {
			seqs = append(seqs, s)
		}
	}
	d.Sequences = seqs
	enums := make([]catalog.EnumType, 0, len(d.EnumTypes))
	for _, e := range d.EnumTypes {
		if !e.Extension {
			enums = append(enums, e)
		}
	}
	d.EnumTypes = enums
	funcs := make([]catalog.Function, 0, len(d.Functions))
	for _, f := range d.Functions {
		if !f.Extension {
			funcs = append(funcs, f)
		}
	}
	d.Functions = funcs
}

func splitTarget(target string) (schema, table string, isTable bool) {
	idx := strings.IndexByte(target, '.')
	if idx < 0 {
		return target, "", false
	}
	return target[:idx], target[idx+1:], true
}

func runExplain(args []string, in io.Reader, out io.Writer) *pgerr.Error {
	fs := newFlagSet("explain")
	cf := newConnFlags()
	cf.register(fs)
	format := fs.String("format", "human", "")
	analyze := fs.Bool("analyze", false, "")
	file := fs.String("file", "", "")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printExplainUsage(out)
			return nil
		}
		return pgerr.Usage("invalid_flags", "invalid command-line flags")
	}
	if *format != "human" && *format != "json" {
		return pgerr.Usage("invalid_format", "--format must be human or json")
	}
	if len(pos) > 0 {
		return pgerr.Usage("query_on_command_line", "the query is read from stdin or --file, never from command-line arguments")
	}
	cf.recordSet(fs)

	query, perr := readQuery(*file, in)
	if perr != nil {
		return perr
	}

	cfg, perr := resolveConn(cf)
	if perr != nil {
		return perr
	}
	ctx, cancel := context.WithTimeout(context.Background(), overallTimeout(cf))
	defer cancel()

	var result *plan.Result
	if e := withTx(ctx, cfg, func(tx pgx.Tx) *pgerr.Error {
		if *analyze {
			blocked, err := analyzeBlocked(ctx, tx)
			if err != nil {
				return pgerr.FromDB(err, "")
			}
			if blocked {
				return &pgerr.Error{
					Code:    "config",
					Name:    "analyze_role_forbidden",
					Message: "EXPLAIN ANALYZE is not allowed for superusers or members of file-access server roles",
				}
			}
		}
		prefix := "EXPLAIN (FORMAT JSON"
		if *analyze {
			prefix += ", ANALYZE, BUFFERS"
		}
		prefix += ") "
		sqlText := prefix + query
		var raw []byte
		if err := tx.QueryRow(ctx, sqlText).Scan(&raw); err != nil {
			return pgerr.FromDBAt(err, query, utf8.RuneCountInString(prefix))
		}
		filtered, err := plan.Filter(raw)
		if err != nil {
			return &pgerr.Error{Code: "internal", Name: "invalid_plan", Message: "unexpected EXPLAIN output shape"}
		}
		result = filtered
		return nil
	}); e != nil {
		return e
	}

	if *format == "json" {
		if err := writeJSON(out, explainEnvelope{Version: Version, Kind: "explain", Analyze: *analyze, Result: result}); err != nil {
			return pgerr.Local("internal", "output_error", "could not write output")
		}
		return nil
	}
	return renderExplainHuman(out, *analyze, result)
}

func runStats(args []string, out io.Writer) *pgerr.Error {
	fs := newFlagSet("stats")
	cf := newConnFlags()
	cf.register(fs)
	format := fs.String("format", "human", "")
	withoutExt := fs.Bool("without-extension-objects", false, "")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printStatsUsage(out)
			return nil
		}
		return pgerr.Usage("invalid_flags", "invalid command-line flags")
	}
	if *format != "human" && *format != "json" {
		return pgerr.Usage("invalid_format", "--format must be human or json")
	}
	schemaName, tableName, isTable, terr := parseTargetArgs(pos)
	if terr != nil {
		return terr
	}
	cf.recordSet(fs)

	cfg, perr := resolveConn(cf)
	if perr != nil {
		return perr
	}
	ctx, cancel := context.WithTimeout(context.Background(), overallTimeout(cf))
	defer cancel()

	if len(pos) == 0 {
		var list *catalog.StatsList
		if e := withTx(ctx, cfg, func(tx pgx.Tx) *pgerr.Error {
			var err error
			list, err = catalog.StatsSchemas(ctx, tx, *withoutExt)
			if err != nil {
				return pgerr.FromDB(err, "")
			}
			return nil
		}); e != nil {
			return e
		}
		if *format == "json" {
			if err := writeJSON(out, statsListEnvelope{Version: Version, Kind: "stats_list", StatsList: list}); err != nil {
				return pgerr.Local("internal", "output_error", "could not write output")
			}
			return nil
		}
		return renderStatsListHuman(out, list)
	}

	if isTable {
		var detail *catalog.TableStatsDetail
		if e := withTx(ctx, cfg, func(tx pgx.Tx) *pgerr.Error {
			var err error
			detail, err = catalog.TableStatsDetailFor(ctx, tx, schemaName, tableName)
			if errors.Is(err, catalog.ErrNotFound) {
				return &pgerr.Error{Code: "not_found", Name: "relation_not_found", Message: "relation not found"}
			}
			if errors.Is(err, catalog.ErrStatsUnavailable) {
				return &pgerr.Error{Code: "not_found", Name: "stats_unavailable", Message: "statistics are not available for this relation"}
			}
			if err != nil {
				return pgerr.FromDB(err, "")
			}
			return nil
		}); e != nil {
			return e
		}
		if *format == "json" {
			if err := writeJSON(out, statsTableEnvelope{Version: Version, Kind: "stats_table", TableStatsDetail: detail}); err != nil {
				return pgerr.Local("internal", "output_error", "could not write output")
			}
			return nil
		}
		return renderStatsTableHuman(out, detail)
	}

	var detail *catalog.SchemaStats
	if e := withTx(ctx, cfg, func(tx pgx.Tx) *pgerr.Error {
		var err error
		detail, err = catalog.SchemaStatsFor(ctx, tx, schemaName, *withoutExt)
		if errors.Is(err, catalog.ErrNotFound) {
			return &pgerr.Error{Code: "not_found", Name: "schema_not_found", Message: "schema not found"}
		}
		if err != nil {
			return pgerr.FromDB(err, "")
		}
		return nil
	}); e != nil {
		return e
	}
	if *format == "json" {
		if err := writeJSON(out, statsDetailEnvelope{Version: Version, Kind: "stats_detail", SchemaStats: detail}); err != nil {
			return pgerr.Local("internal", "output_error", "could not write output")
		}
		return nil
	}
	return renderStatsSchemaHuman(out, detail)
}

// readQuery reads at most maxQueryBytes from file (or stdin when file is
// empty or "-"). Content is never echoed in errors.
func readQuery(file string, in io.Reader) (string, *pgerr.Error) {
	var r io.Reader = in
	if file != "" && file != "-" {
		f, err := os.Open(file)
		if err != nil {
			return "", pgerr.Input("query_file_unreadable", "could not open query file")
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, maxQueryBytes+1))
	if err != nil {
		return "", pgerr.Input("query_read_failed", "could not read query input")
	}
	if len(data) > maxQueryBytes {
		return "", pgerr.Input("query_too_large", "query exceeds the 1 MiB limit")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return "", pgerr.Input("empty_query", "query is empty")
	}
	return string(data), nil
}

// analyzeBlocked reports whether the current role is a superuser or a member
// of one of the predefined roles that can read/write server files or run
// server programs.
func analyzeBlocked(ctx context.Context, tx pgx.Tx) (bool, error) {
	const q = `
SELECT r.rolsuper
    OR pg_catalog.pg_has_role(current_user, 'pg_read_server_files', 'MEMBER')
    OR pg_catalog.pg_has_role(current_user, 'pg_execute_server_program', 'MEMBER')
    OR pg_catalog.pg_has_role(current_user, 'pg_write_server_files', 'MEMBER')
FROM pg_catalog.pg_roles r
WHERE r.rolname = current_user`
	var blocked bool
	err := tx.QueryRow(ctx, q).Scan(&blocked)
	return blocked, err
}

func overallTimeout(cf *connFlags) time.Duration {
	// statement/lock timeouts are enforced server-side; the client deadline is
	// a backstop against a hung connection and scales with them.
	t := cf.effectiveTimeout + cf.effectiveLock + 60*second
	if t < 60*second {
		t = 60 * second
	}
	return t
}

func withTx(ctx context.Context, cfg *pgx.ConnConfig, fn func(pgx.Tx) *pgerr.Error) *pgerr.Error {
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return pgerr.FromDB(err, "")
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 2*second)
	defer closeCancel()
	defer conn.Close(closeCtx)

	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return pgerr.FromDB(err, "")
	}
	defer func() {
		_ = tx.Rollback(closeCtx)
	}()
	if e := fn(tx); e != nil {
		return e
	}
	if err := tx.Rollback(closeCtx); err != nil {
		return pgerr.FromDB(err, "")
	}
	return nil
}
