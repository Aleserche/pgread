package e2e

import (
	"strconv"
	"strings"
	"testing"
)

func TestExplainFilteredPlan(t *testing.T) {
	const query = "SELECT * FROM app.customers WHERE email = 'CANARY_QUERY_LITERAL_XYZ'"

	t.Run("json", func(t *testing.T) {
		args := []string{"explain", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		res := runCLI(t, args, query)
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}

		validateExplainJSONShape(t, res.stdout)
		env := decodeJSON[explainEnvelope](t, res.stdout)
		if env.Version != 1 {
			t.Errorf("version = %d, want 1", env.Version)
		}
		if env.Kind != "explain" {
			t.Errorf("kind = %q, want explain", env.Kind)
		}
		if env.Analyze {
			t.Errorf("analyze = true, want false")
		}
		if !strings.Contains(env.Plan.NodeType, "Scan") {
			t.Errorf("plan node_type = %q, want it to contain Scan", env.Plan.NodeType)
		}
		if strings.Contains(res.stdout, `"filter"`) || strings.Contains(res.stdout, `"index_cond"`) {
			t.Errorf("explain JSON contains filter/index_cond field")
		}
	})

	t.Run("human", func(t *testing.T) {
		args := []string{"explain"}
		args = append(args, connFlagsFor("tester")...)
		res := runCLI(t, args, query)
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		if !strings.Contains(res.stdout, "Scan") {
			t.Errorf("human explain output missing Scan: %s", redactForLog(res.stdout))
		}
		lower := strings.ToLower(res.stdout)
		if strings.Contains(lower, "filter") || strings.Contains(lower, "index cond") {
			t.Errorf("human explain output contains expression field: %s", redactForLog(res.stdout))
		}
	})
}

func TestExplainSyntaxErrorPosition(t *testing.T) {
	const query = "SELECT *\nFROM app.customers WHERE email ="
	args := []string{"explain", "--format", "json"}
	args = append(args, connFlagsFor("tester")...)
	res := runCLI(t, args, query)
	errObj, _ := requireJSONError(t, res, 1)
	if errObj.Code != "42601" {
		t.Errorf("error code = %q, want 42601", errObj.Code)
	}
	if errObj.Name != "syntax_error" {
		t.Errorf("error name = %q, want syntax_error", errObj.Name)
	}
	if errObj.Line != 2 || errObj.Column != 33 {
		t.Errorf("error position = %d:%d, want 2:33", errObj.Line, errObj.Column)
	}
}

func TestExplainAnalyzeAsReader(t *testing.T) {
	const query = "SELECT * FROM app.customers WHERE id = 1"
	args := []string{"explain", "--analyze", "--format", "json"}
	args = append(args, connFlagsFor("reader")...)
	res := runCLI(t, args, query)
	requireExit(t, res, 0)
	if res.stderr != "" {
		t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
	}

	validateExplainJSONShape(t, res.stdout)
	env := decodeJSON[explainEnvelope](t, res.stdout)
	if env.Version != 1 || env.Kind != "explain" {
		t.Errorf("version/kind = %d/%q, want 1/explain", env.Version, env.Kind)
	}
	if !env.Analyze {
		t.Errorf("analyze = false, want true")
	}
	if env.Plan.ActualRows == nil {
		t.Errorf("actual_rows is missing from plan: %s", redactForLog(res.stdout))
	}
	if env.Plan.ActualLoops == nil {
		t.Errorf("actual_loops is missing from plan: %s", redactForLog(res.stdout))
	}
	if !strings.Contains(res.stdout, `"actual_rows"`) {
		t.Errorf("JSON output missing actual_rows key")
	}
	if !strings.Contains(res.stdout, `"actual_loops"`) {
		t.Errorf("JSON output missing actual_loops key")
	}
	if !strings.Contains(res.stdout, `"buffers"`) {
		t.Errorf("JSON output missing buffers key")
	}
	if !planHasBuffers(env.Plan) {
		t.Errorf("plan tree has no non-empty buffers map: %s", redactForLog(res.stdout))
	}
}

func planHasBuffers(n planNode) bool {
	if len(n.Buffers) > 0 {
		return true
	}
	for _, child := range n.Plans {
		if planHasBuffers(child) {
			return true
		}
	}
	return false
}

func TestExplainAnalyzeForbiddenForSuperuser(t *testing.T) {
	args := []string{"explain", "--analyze", "--format", "json"}
	args = append(args, connFlagsFor("tester")...)
	res := runCLI(t, args, "SELECT 1")
	errObj, _ := requireJSONError(t, res, 1)
	if errObj.Code != "config" {
		t.Errorf("error code = %q, want config", errObj.Code)
	}
	if errObj.Name != "analyze_role_forbidden" {
		t.Errorf("error name = %q, want analyze_role_forbidden", errObj.Name)
	}
}

func TestExplainAnalyzeDMLReadOnly(t *testing.T) {
	args := []string{"explain", "--analyze", "--format", "json"}
	args = append(args, connFlagsFor("reader")...)
	res := runCLI(t, args, "DELETE FROM app.customers WHERE id = 1")
	errObj, _ := requireJSONError(t, res, 1)
	if errObj.Code != "25006" {
		t.Errorf("error code = %q, want 25006", errObj.Code)
	}
	if errObj.Name != "read_only_sql_transaction" {
		t.Errorf("error name = %q, want read_only_sql_transaction", errObj.Name)
	}

	if n := superQueryInt(t, "SELECT count(*) FROM app.customers WHERE id = 1"); n != 1 {
		t.Errorf("row id=1 count after DELETE attempt = %d, want 1", n)
	}
}

func TestExplainDefaultTLSVerification(t *testing.T) {
	args := []string{
		"explain", "--format", "json",
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(pgPort),
		"--dbname", dbName,
		"--user", "tester",
	}
	res := runCLI(t, args, "SELECT 1")
	errObj, _ := requireJSONError(t, res, 1)
	if errObj.Code != "connection" {
		t.Errorf("error code = %q, want connection (name=%q message=%q)", errObj.Code, errObj.Name, errObj.Message)
	}
}

func TestExplainTimeout(t *testing.T) {
	args := []string{"explain", "--analyze", "--format", "json", "--timeout", "100ms"}
	args = append(args, connFlagsFor("reader")...)
	res := runCLI(t, args, "SELECT pg_sleep(2)")
	errObj, _ := requireJSONError(t, res, 1)
	if errObj.Code != "57014" {
		t.Errorf("error code = %q, want 57014", errObj.Code)
	}
	if errObj.Name != "query_canceled" {
		t.Errorf("error name = %q, want query_canceled", errObj.Name)
	}
}
