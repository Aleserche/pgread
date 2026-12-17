package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

type cliResult struct {
	stdout   string
	stderr   string
	exitCode int
}

type runConfig struct {
	env               map[string]string
	setupHome         func(t *testing.T, home string)
	skipDefaultPgpass bool
}

type runOption func(*runConfig)

func withEnv(key, value string) runOption {
	return func(c *runConfig) {
		if c.env == nil {
			c.env = map[string]string{}
		}
		c.env[key] = value
	}
}

func withHomeSetup(fn func(t *testing.T, home string)) runOption {
	return func(c *runConfig) { c.setupHome = fn }
}

func withoutDefaultPgpass() runOption {
	return func(c *runConfig) { c.skipDefaultPgpass = true }
}

var forbiddenOutputMarkers = []string{"CANARY", superPassword, readerPass}

func assertOutputSafe(t *testing.T, res cliResult) {
	t.Helper()
	streams := []struct {
		name string
		text string
	}{
		{"stdout", res.stdout},
		{"stderr", res.stderr},
	}
	for _, stream := range streams {
		for _, marker := range forbiddenOutputMarkers {
			if strings.Contains(stream.text, marker) {
				t.Errorf("%s contains forbidden marker %q", stream.name, marker)
			}
		}
	}
}

func redactForLog(s string) string {
	for _, marker := range forbiddenOutputMarkers {
		s = strings.ReplaceAll(s, marker, "[REDACTED]")
	}
	return s
}

func writePgpass(t *testing.T, home, content string) {
	t.Helper()
	path := filepath.Join(home, ".pgpass")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("writing .pgpass: %v", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatalf("chmod .pgpass: %v", err)
	}
}

func defaultPgpass() string {
	port := strconv.Itoa(pgPort)
	return "127.0.0.1:" + port + ":*:tester:" + superPassword + "\n" +
		"127.0.0.1:" + port + ":*:reader:" + readerPass + "\n"
}

func runCLI(t *testing.T, args []string, stdin string, opts ...runOption) cliResult {
	t.Helper()
	cfg := runConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}

	home := t.TempDir()
	if !cfg.skipDefaultPgpass {
		writePgpass(t, home, defaultPgpass())
	}
	if cfg.setupHome != nil {
		cfg.setupHome(t, home)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, args...)
	env := []string{
		"HOME=" + home,
		"PATH=" + os.Getenv("PATH"),
	}
	keys := make([]string, 0, len(cfg.env))
	for k := range cfg.env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, k+"="+cfg.env[k])
	}
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if ctx.Err() != nil {
				t.Fatalf("pgread timed out: %v", ctx.Err())
			}
			exitCode = exitErr.ExitCode()
		} else {
			t.Fatalf("failed to run pgread: %v", err)
		}
	}

	res := cliResult{
		stdout:   stdout.String(),
		stderr:   stderr.String(),
		exitCode: exitCode,
	}
	assertOutputSafe(t, res)
	return res
}

func connFlagsFor(user string) []string {
	return []string{
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(pgPort),
		"--dbname", dbName,
		"--user", user,
		"--sslmode", "disable",
	}
}

func requireExit(t *testing.T, res cliResult, want int) {
	t.Helper()
	if res.exitCode != want {
		t.Fatalf("exit code = %d, want %d\nstdout: %s\nstderr: %s",
			res.exitCode, want, redactForLog(res.stdout), redactForLog(res.stderr))
	}
}

func decodeJSON[T any](t *testing.T, s string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("invalid JSON output: %v\noutput: %s", err, redactForLog(s))
	}
	return v
}

type cliError struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	Message string `json:"message"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
}

type errorEnvelope struct {
	Version int       `json:"version"`
	Kind    string    `json:"kind"`
	Error   *cliError `json:"error"`
}

func requireJSONError(t *testing.T, res cliResult, wantExit int) (cliError, errorEnvelope) {
	t.Helper()
	requireExit(t, res, wantExit)
	if res.stderr != "" {
		t.Errorf("expected empty stderr for JSON error, got: %s", redactForLog(res.stderr))
	}
	env := decodeJSON[errorEnvelope](t, res.stdout)
	if env.Version != 1 {
		t.Errorf("error envelope version = %d, want 1", env.Version)
	}
	if env.Kind != "error" {
		t.Errorf("error envelope kind = %q, want %q", env.Kind, "error")
	}
	if env.Error == nil {
		t.Fatalf("error envelope has no error object: %s", redactForLog(res.stdout))
	}
	return *env.Error, env
}

type schemaSummary struct {
	Name      string `json:"name"`
	Relations int    `json:"relations"`
}

type schemaListEnvelope struct {
	Version int             `json:"version"`
	Kind    string          `json:"kind"`
	Schemas []schemaSummary `json:"schemas"`
}

type relation struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type function struct {
	Name    string `json:"name"`
	Args    string `json:"args"`
	Returns string `json:"returns"`
	Kind    string `json:"kind"`
}

type schemaDetailEnvelope struct {
	Version   int        `json:"version"`
	Kind      string     `json:"kind"`
	Schema    string     `json:"schema"`
	Relations []relation `json:"relations"`
	Sequences []string   `json:"sequences"`
	EnumTypes []string   `json:"enum_types"`
	Functions []function `json:"functions"`
}

type column struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	NotNull bool   `json:"not_null"`
}

type index struct {
	Name          string   `json:"name"`
	Method        string   `json:"method"`
	Unique        bool     `json:"unique"`
	Columns       []string `json:"columns"`
	Include       []string `json:"include"`
	HasExpression bool     `json:"has_expression"`
}

type constraint struct {
	Name             string   `json:"name"`
	Type             string   `json:"type"`
	Columns          []string `json:"columns"`
	References       string   `json:"references"`
	ReferenceColumns []string `json:"reference_columns"`
}

type tableDetailEnvelope struct {
	Version       int          `json:"version"`
	Kind          string       `json:"kind"`
	Schema        string       `json:"schema"`
	Name          string       `json:"name"`
	RelationKind  string       `json:"relation_kind"`
	Columns       []column     `json:"columns"`
	Indexes       []index      `json:"indexes"`
	Constraints   []constraint `json:"constraints"`
	BaseRelations []relation   `json:"base_relations"`
	Triggers      []string     `json:"triggers"`
}

type planNode struct {
	NodeType     string     `json:"node_type"`
	RelationName string     `json:"relation_name"`
	Schema       string     `json:"schema"`
	IndexName    string     `json:"index_name"`
	ActualRows   *float64   `json:"actual_rows"`
	ActualLoops  *float64   `json:"actual_loops"`
	PlanRows     *float64   `json:"plan_rows"`
	TotalCost    *float64   `json:"total_cost"`
	Plans        []planNode `json:"plans"`
}

type explainEnvelope struct {
	Version       int      `json:"version"`
	Kind          string   `json:"kind"`
	Analyze       bool     `json:"analyze"`
	Plan          planNode `json:"plan"`
	PlanningTime  *float64 `json:"planning_time_ms"`
	ExecutionTime *float64 `json:"execution_time_ms"`
}

var allowedExplainTopKeys = map[string]bool{
	"version": true, "kind": true, "analyze": true, "plan": true,
	"planning_time_ms": true, "execution_time_ms": true,
}

// Allowed plan keys are exactly the structural allowlist from the contract.
var allowedPlanNodeKeys = map[string]bool{
	"node_type": true, "relation_name": true, "schema": true,
	"index_name": true, "scan_direction": true, "join_type": true,
	"strategy": true, "parent_relationship": true, "cte_name": true,
	"subplan_name": true, "parallel_aware": true, "plan_rows": true,
	"plan_width": true, "startup_cost": true, "total_cost": true,
	"rows_removed_by_filter": true, "actual_rows": true,
	"actual_loops": true, "actual_startup_time": true,
	"actual_total_time": true, "workers_planned": true,
	"workers_launched": true, "sort_space_used": true,
	"sort_space_type": true, "buffers": true, "plans": true,
}

func validateExplainJSONShape(t *testing.T, stdout string) {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &top); err != nil {
		t.Fatalf("invalid explain JSON: %v", err)
	}
	for k := range top {
		if !allowedExplainTopKeys[k] {
			t.Errorf("unexpected top-level explain key %q", k)
		}
	}
	rawPlan, ok := top["plan"]
	if !ok {
		t.Fatalf("explain JSON has no plan")
	}
	var plan map[string]json.RawMessage
	if err := json.Unmarshal(rawPlan, &plan); err != nil {
		t.Fatalf("invalid plan JSON: %v", err)
	}
	validatePlanNodeKeys(t, plan)
}

func validatePlanNodeKeys(t *testing.T, node map[string]json.RawMessage) {
	t.Helper()
	for k, v := range node {
		if !allowedPlanNodeKeys[k] {
			t.Errorf("plan node contains disallowed key %q", k)
		}
		if k == "plans" {
			var children []map[string]json.RawMessage
			if err := json.Unmarshal(v, &children); err != nil {
				t.Errorf("plan plans field is not a JSON array of objects: %v", err)
				continue
			}
			for _, child := range children {
				validatePlanNodeKeys(t, child)
			}
		}
	}
}

func findRelation(rels []relation, name string) (relation, bool) {
	for _, r := range rels {
		if r.Name == name {
			return r, true
		}
	}
	return relation{}, false
}

func findFunction(funcs []function, name string) (function, bool) {
	for _, f := range funcs {
		if f.Name == name {
			return f, true
		}
	}
	return function{}, false
}

func findColumn(cols []column, name string) (column, bool) {
	for _, c := range cols {
		if c.Name == name {
			return c, true
		}
	}
	return column{}, false
}

func findIndex(idxs []index, name string) (index, bool) {
	for _, idx := range idxs {
		if idx.Name == name {
			return idx, true
		}
	}
	return index{}, false
}

func findConstraint(cons []constraint, name string) (constraint, bool) {
	for _, c := range cons {
		if c.Name == name {
			return c, true
		}
	}
	return constraint{}, false
}

func superQueryInt(t *testing.T, query string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	connStr := fmt.Sprintf("postgres://tester:%s@127.0.0.1:%d/%s?sslmode=disable", superPassword, pgPort, dbName)
	conn, err := pgx.Connect(ctx, connStr)
	if err != nil {
		t.Fatalf("connecting directly for verification: %v", err)
	}
	defer conn.Close(context.Background())
	var n int
	if err := conn.QueryRow(ctx, query).Scan(&n); err != nil {
		t.Fatalf("verification query failed: %v", err)
	}
	return n
}
