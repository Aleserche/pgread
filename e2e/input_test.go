package e2e

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExplainInputErrors(t *testing.T) {
	t.Run("query_on_command_line", func(t *testing.T) {
		res := runCLI(t, []string{"explain", "--format", "json", "SELECT 1"}, "")
		errObj, _ := requireJSONError(t, res, 2)
		if errObj.Code != "usage" {
			t.Errorf("error code = %q, want usage", errObj.Code)
		}
		if errObj.Name != "query_on_command_line" {
			t.Errorf("error name = %q, want query_on_command_line", errObj.Name)
		}
	})

	t.Run("empty_query", func(t *testing.T) {
		args := []string{"explain", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		res := runCLI(t, args, "")
		errObj, _ := requireJSONError(t, res, 2)
		if errObj.Name != "empty_query" {
			t.Errorf("error name = %q, want empty_query", errObj.Name)
		}
	})

	t.Run("query_too_large", func(t *testing.T) {
		args := []string{"explain", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		res := runCLI(t, args, strings.Repeat("#", (1<<20)+1))
		errObj, _ := requireJSONError(t, res, 2)
		if errObj.Name != "query_too_large" {
			t.Errorf("error name = %q, want query_too_large", errObj.Name)
		}
	})

	t.Run("submillisecond_timeouts", func(t *testing.T) {
		for _, tc := range []struct {
			flag string
			val  string
			name string
		}{
			{"--timeout", "500us", "invalid_timeout"},
			{"--lock-timeout", "1us", "invalid_lock_timeout"},
		} {
			args := []string{"explain", tc.flag, tc.val, "--format", "json"}
			args = append(args, connFlagsFor("tester")...)
			res := runCLI(t, args, "SELECT 1")
			errObj, _ := requireJSONError(t, res, 2)
			if errObj.Code != "usage" {
				t.Errorf("%s: error code = %q, want usage", tc.flag, errObj.Code)
			}
			if errObj.Name != tc.name {
				t.Errorf("%s: error name = %q, want %q", tc.flag, errObj.Name, tc.name)
			}
		}
	})

	t.Run("multi_statement", func(t *testing.T) {
		args := []string{"explain", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		res := runCLI(t, args, "SELECT 1; SELECT 2")
		errObj, _ := requireJSONError(t, res, 1)
		if errObj.Code != "42601" {
			t.Errorf("error code = %q, want 42601", errObj.Code)
		}
	})

	t.Run("syntax_error_columns", func(t *testing.T) {
		args := []string{"explain", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		res := runCLI(t, args, "SELECT * FROM")
		errObj, _ := requireJSONError(t, res, 1)
		if errObj.Code != "42601" {
			t.Errorf("error code = %q, want 42601", errObj.Code)
		}
		if errObj.Name != "syntax_error" {
			t.Errorf("error name = %q, want syntax_error", errObj.Name)
		}
		if errObj.Line != 1 || errObj.Column != 14 {
			t.Errorf("error position = %d:%d, want 1:14", errObj.Line, errObj.Column)
		}
	})

	t.Run("undefined_table_sanitized", func(t *testing.T) {
		args := []string{"explain", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		res := runCLI(t, args, "SELECT * FROM app.nope")
		errObj, _ := requireJSONError(t, res, 1)
		if errObj.Code != "42P01" {
			t.Errorf("error code = %q, want 42P01", errObj.Code)
		}
		if errObj.Name != "undefined_table" {
			t.Errorf("error name = %q, want undefined_table", errObj.Name)
		}

		var top map[string]json.RawMessage
		if err := json.Unmarshal([]byte(res.stdout), &top); err != nil {
			t.Fatalf("error output is not JSON: %v", err)
		}
		var rawErr map[string]json.RawMessage
		if err := json.Unmarshal(top["error"], &rawErr); err != nil {
			t.Fatalf("error field is not a JSON object: %v", err)
		}
		allowedKeys := map[string]bool{
			"code": true, "name": true, "message": true, "line": true, "column": true,
		}
		for k := range rawErr {
			if !allowedKeys[k] {
				t.Errorf("unexpected key %q in sanitized error object", k)
			}
		}
		lower := strings.ToLower(res.stdout)
		if strings.Contains(lower, "relation") {
			t.Errorf("error JSON leaked raw server message text containing 'relation'")
		}
		if strings.Contains(res.stdout, "app.nope") || strings.Contains(lower, "does not exist") {
			t.Errorf("error JSON leaked query/object name or raw server message")
		}
	})
}
