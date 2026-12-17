package e2e

import (
	"slices"
	"strings"
	"testing"
)

func TestSchemaList(t *testing.T) {
	args := []string{"schema", "--format", "json"}
	args = append(args, connFlagsFor("tester")...)
	res := runCLI(t, args, "")
	requireExit(t, res, 0)
	if res.stderr != "" {
		t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
	}

	env := decodeJSON[schemaListEnvelope](t, res.stdout)
	if env.Version != 1 {
		t.Errorf("version = %d, want 1", env.Version)
	}
	if env.Kind != "schema_list" {
		t.Errorf("kind = %q, want %q", env.Kind, "schema_list")
	}
	byName := map[string]schemaSummary{}
	for _, s := range env.Schemas {
		byName[s.Name] = s
	}
	app, ok := byName["app"]
	if !ok {
		t.Fatalf("schemas missing app: %+v", env.Schemas)
	}
	if app.Relations != 3 {
		t.Errorf("app relations = %d, want 3", app.Relations)
	}
	if _, ok := byName["public"]; !ok {
		t.Errorf("schemas missing public: %+v", env.Schemas)
	}
}

func TestSchemaAppDetail(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		args := []string{"schema", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}

		env := decodeJSON[schemaDetailEnvelope](t, res.stdout)
		if env.Version != 1 {
			t.Errorf("version = %d, want 1", env.Version)
		}
		if env.Kind != "schema_detail" {
			t.Errorf("kind = %q, want %q", env.Kind, "schema_detail")
		}
		if env.Schema != "app" {
			t.Errorf("schema = %q, want app", env.Schema)
		}

		wantRelations := map[string]string{
			"customers":   "table",
			"orders":      "table",
			"v_customers": "view",
		}
		if len(env.Relations) != len(wantRelations) {
			t.Errorf("relations = %+v, want %d entries", env.Relations, len(wantRelations))
		}
		for name, kind := range wantRelations {
			rel, ok := findRelation(env.Relations, name)
			if !ok {
				t.Errorf("relations missing %q", name)
				continue
			}
			if rel.Kind != kind {
				t.Errorf("relation %q kind = %q, want %q", name, rel.Kind, kind)
			}
		}

		if !slices.Equal(env.Sequences, []string{"seq1"}) {
			t.Errorf("sequences = %v, want [seq1]", env.Sequences)
		}
		if !slices.Equal(env.EnumTypes, []string{"mood"}) {
			t.Errorf("enum_types = %v, want [mood]", env.EnumTypes)
		}

		if len(env.Functions) != 3 {
			t.Errorf("functions = %+v, want 3 entries", env.Functions)
		}
		wantFuncs := []struct {
			name, args, returns, kind string
		}{
			{"leaky", "integer", "integer", "function"},
			{"echo_int", "integer", "integer", "function"},
			{"trg_fn", "", "trigger", "function"},
		}
		for _, want := range wantFuncs {
			fn, ok := findFunction(env.Functions, want.name)
			if !ok {
				t.Errorf("functions missing %q", want.name)
				continue
			}
			if fn.Args != want.args {
				t.Errorf("function %s args = %q, want %q", want.name, fn.Args, want.args)
			}
			if fn.Returns != want.returns {
				t.Errorf("function %s returns = %q, want %q", want.name, fn.Returns, want.returns)
			}
			if fn.Kind != want.kind {
				t.Errorf("function %s kind = %q, want %q", want.name, fn.Kind, want.kind)
			}
		}
	})

	t.Run("human", func(t *testing.T) {
		args := []string{"schema"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		for _, want := range []string{
			"schema: app",
			"customers", "orders", "v_customers",
			"table", "view",
			"seq1", "mood",
			"leaky", "echo_int", "trg_fn",
			"integer", "trigger",
		} {
			if !strings.Contains(res.stdout, want) {
				t.Errorf("human schema output missing %q", want)
			}
		}
	})
}

func TestSchemaCustomersTable(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		args := []string{"schema", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app.customers")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}

		env := decodeJSON[tableDetailEnvelope](t, res.stdout)
		if env.Version != 1 {
			t.Errorf("version = %d, want 1", env.Version)
		}
		if env.Kind != "table_detail" {
			t.Errorf("kind = %q, want %q", env.Kind, "table_detail")
		}
		if env.Schema != "app" || env.Name != "customers" {
			t.Errorf("table = %s.%s, want app.customers", env.Schema, env.Name)
		}
		if env.RelationKind != "table" {
			t.Errorf("relation_kind = %q, want %q", env.RelationKind, "table")
		}

		wantColumns := []column{
			{Name: "id", Type: "integer", NotNull: true},
			{Name: "email", Type: "text", NotNull: true},
			{Name: "ssn", Type: "text", NotNull: false},
			{Name: "mood", Type: "app.mood", NotNull: false},
		}
		if len(env.Columns) != len(wantColumns) {
			t.Errorf("columns = %+v, want %+v", env.Columns, wantColumns)
		}
		for _, want := range wantColumns {
			got, ok := findColumn(env.Columns, want.Name)
			if !ok {
				t.Errorf("columns missing %q", want.Name)
				continue
			}
			if got.Type != want.Type {
				t.Errorf("column %s type = %q, want %q", want.Name, got.Type, want.Type)
			}
			if got.NotNull != want.NotNull {
				t.Errorf("column %s not_null = %v, want %v", want.Name, got.NotNull, want.NotNull)
			}
		}

		if len(env.Indexes) != 4 {
			t.Errorf("indexes = %+v, want 4 entries", env.Indexes)
		}
		pkey, ok := findIndex(env.Indexes, "customers_pkey")
		if !ok {
			t.Errorf("indexes missing customers_pkey")
		} else {
			if !pkey.Unique {
				t.Errorf("customers_pkey unique = false, want true")
			}
			if !slices.Equal(pkey.Columns, []string{"id"}) {
				t.Errorf("customers_pkey columns = %v, want [id]", pkey.Columns)
			}
			if pkey.HasExpression {
				t.Errorf("customers_pkey has_expression = true, want false")
			}
		}
		uq, ok := findIndex(env.Indexes, "uq_email")
		if !ok {
			t.Errorf("indexes missing uq_email")
		} else {
			if !uq.Unique {
				t.Errorf("uq_email unique = false, want true")
			}
			if !slices.Equal(uq.Columns, []string{"email"}) {
				t.Errorf("uq_email columns = %v, want [email]", uq.Columns)
			}
		}
		inc, ok := findIndex(env.Indexes, "idx_customers_ssn")
		if !ok {
			t.Errorf("indexes missing idx_customers_ssn")
		} else {
			if inc.Unique {
				t.Errorf("idx_customers_ssn unique = true, want false")
			}
			if !slices.Equal(inc.Columns, []string{"ssn"}) {
				t.Errorf("idx_customers_ssn columns = %v, want [ssn]", inc.Columns)
			}
			if !slices.Equal(inc.Include, []string{"email"}) {
				t.Errorf("idx_customers_ssn include = %v, want [email]", inc.Include)
			}
			if inc.HasExpression {
				t.Errorf("idx_customers_ssn has_expression = true, want false")
			}
		}
		expr, ok := findIndex(env.Indexes, "idx_customers_email")
		if !ok {
			t.Errorf("indexes missing idx_customers_email")
		} else {
			if !expr.HasExpression {
				t.Errorf("idx_customers_email has_expression = false, want true")
			}
			if len(expr.Columns) != 0 {
				t.Errorf("idx_customers_email columns = %v, want empty", expr.Columns)
			}
		}

		if len(env.Constraints) != 3 {
			t.Errorf("constraints = %+v, want 3 entries", env.Constraints)
		}
		for _, c := range env.Constraints {
			if c.Type == "not_null" {
				t.Errorf("constraints must not contain not_null constraints: %+v", c)
			}
		}
		pk, ok := findConstraint(env.Constraints, "customers_pkey")
		if !ok {
			t.Errorf("constraints missing customers_pkey")
		} else if pk.Type != "primary_key" || !slices.Equal(pk.Columns, []string{"id"}) {
			t.Errorf("customers_pkey constraint = %+v, want primary_key on [id]", pk)
		}
		uqc, ok := findConstraint(env.Constraints, "uq_email")
		if !ok {
			t.Errorf("constraints missing uq_email")
		} else if uqc.Type != "unique" || !slices.Equal(uqc.Columns, []string{"email"}) {
			t.Errorf("uq_email constraint = %+v, want unique on [email]", uqc)
		}
		chk, ok := findConstraint(env.Constraints, "ssn_not_canary")
		if !ok {
			t.Errorf("constraints missing ssn_not_canary")
		} else if chk.Type != "check" || !slices.Equal(chk.Columns, []string{"ssn"}) {
			t.Errorf("ssn_not_canary constraint = %+v, want check on [ssn]", chk)
		}

		if !slices.Equal(env.Triggers, []string{"trg_customers"}) {
			t.Errorf("triggers = %v, want [trg_customers]", env.Triggers)
		}
		if len(env.BaseRelations) != 0 {
			t.Errorf("base_relations = %+v, want none", env.BaseRelations)
		}
	})

	t.Run("human", func(t *testing.T) {
		args := []string{"schema"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app.customers")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		for _, want := range []string{
			"app.customers  [table]",
			"id  integer  NOT NULL",
			"email  text  NOT NULL",
			"ssn  text  NULL",
			"mood  app.mood  NULL",
			"customers_pkey",
			"uq_email",
			"idx_customers_ssn",
			"INCLUDE(email)",
			"idx_customers_email",
			"(expression)",
			"ssn_not_canary  check (ssn)",
			"trg_customers",
		} {
			if !strings.Contains(res.stdout, want) {
				t.Errorf("human table output missing %q", want)
			}
		}
	})
}

func TestSchemaOrdersForeignKey(t *testing.T) {
	args := []string{"schema", "--format", "json"}
	args = append(args, connFlagsFor("tester")...)
	args = append(args, "app.orders")
	res := runCLI(t, args, "")
	requireExit(t, res, 0)
	if res.stderr != "" {
		t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
	}

	env := decodeJSON[tableDetailEnvelope](t, res.stdout)
	if env.Version != 1 || env.Kind != "table_detail" {
		t.Errorf("version/kind = %d/%q, want 1/table_detail", env.Version, env.Kind)
	}
	if env.Schema != "app" || env.Name != "orders" {
		t.Errorf("table = %s.%s, want app.orders", env.Schema, env.Name)
	}
	var fk *constraint
	for i := range env.Constraints {
		if env.Constraints[i].Type == "foreign_key" {
			fk = &env.Constraints[i]
			break
		}
	}
	if fk == nil {
		t.Fatalf("orders constraints missing foreign_key: %+v", env.Constraints)
	}
	if !slices.Equal(fk.Columns, []string{"customer_id"}) {
		t.Errorf("foreign key columns = %v, want [customer_id]", fk.Columns)
	}
	if fk.References != "app.customers" {
		t.Errorf("foreign key references = %q, want %q", fk.References, "app.customers")
	}
	if !slices.Equal(fk.ReferenceColumns, []string{"id"}) {
		t.Errorf("foreign key reference_columns = %v, want [id]", fk.ReferenceColumns)
	}
	if _, ok := findConstraint(env.Constraints, "orders_pkey"); !ok {
		t.Errorf("orders constraints missing orders_pkey: %+v", env.Constraints)
	}
}

func TestSchemaView(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		args := []string{"schema", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app.v_customers")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		if strings.Contains(res.stdout, "CANARY_VIEWDEF") {
			t.Errorf("view definition literal leaked into output")
		}

		env := decodeJSON[tableDetailEnvelope](t, res.stdout)
		if env.Version != 1 || env.Kind != "table_detail" {
			t.Errorf("version/kind = %d/%q, want 1/table_detail", env.Version, env.Kind)
		}
		if env.Schema != "app" || env.Name != "v_customers" {
			t.Errorf("view = %s.%s, want app.v_customers", env.Schema, env.Name)
		}
		if env.RelationKind != "view" {
			t.Errorf("relation_kind = %q, want %q", env.RelationKind, "view")
		}
		rel, ok := findRelation(env.BaseRelations, "app.customers")
		if !ok {
			t.Fatalf("base_relations missing app.customers: %+v", env.BaseRelations)
		}
		if rel.Kind != "table" {
			t.Errorf("base relation kind = %q, want %q", rel.Kind, "table")
		}
	})

	t.Run("human_reports_view_kind", func(t *testing.T) {
		args := []string{"schema"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app.v_customers")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		for _, want := range []string{
			"app.v_customers  [view]",
			"base relations:",
			"app.customers  table",
		} {
			if !strings.Contains(res.stdout, want) {
				t.Errorf("human view output missing %q", want)
			}
		}
	})
}

func TestSchemaNotFound(t *testing.T) {
	t.Run("schema", func(t *testing.T) {
		args := []string{"schema", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "nosuch")
		res := runCLI(t, args, "")
		errObj, _ := requireJSONError(t, res, 1)
		if errObj.Name != "schema_not_found" {
			t.Errorf("error name = %q, want schema_not_found", errObj.Name)
		}
	})

	t.Run("relation", func(t *testing.T) {
		args := []string{"schema", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app.nosuch")
		res := runCLI(t, args, "")
		errObj, _ := requireJSONError(t, res, 1)
		if errObj.Name != "relation_not_found" {
			t.Errorf("error name = %q, want relation_not_found", errObj.Name)
		}
	})
}
