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
	if app.Relations != 4 {
		t.Errorf("app relations = %d, want 4", app.Relations)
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
			"metrics":     "table",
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

		if len(env.Sequences) != 2 {
			t.Errorf("sequences = %+v, want 2 entries", env.Sequences)
		}
		for _, wantName := range []string{"metrics_id_seq", "seq1"} {
			seq, ok := findSequence(env.Sequences, wantName)
			if !ok {
				t.Errorf("sequences missing %q", wantName)
				continue
			}
			if seq.Extension {
				t.Errorf("sequence %q extension = true, want false", wantName)
			}
		}

		if len(env.EnumTypes) != 1 {
			t.Errorf("enum_types = %+v, want 1 entry", env.EnumTypes)
		}
		mood, ok := findEnum(env.EnumTypes, "mood")
		if !ok {
			t.Errorf("enum_types missing mood")
		} else if mood.Extension {
			t.Errorf("enum type mood extension = true, want false")
		}

		if len(env.Functions) != 5 {
			t.Errorf("functions = %+v, want 5 entries", env.Functions)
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
		addInt, ok := findFunction(env.Functions, "add_int")
		if !ok {
			t.Errorf("functions missing add_int")
		} else if addInt.Kind != "function" {
			t.Errorf("function add_int kind = %q, want function", addInt.Kind)
		}
		totalSum, ok := findFunction(env.Functions, "total_sum")
		if !ok {
			t.Errorf("functions missing total_sum")
		} else if totalSum.Kind != "aggregate" {
			t.Errorf("function total_sum kind = %q, want aggregate", totalSum.Kind)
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
			"customers", "orders", "v_customers", "metrics",
			"table", "view",
			"seq1", "metrics_id_seq", "mood",
			"leaky", "echo_int", "trg_fn", "add_int", "total_sum",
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
			if !c.Validated {
				t.Errorf("constraint %q validated = false, want true", c.Name)
			}
			if c.Deferrable {
				t.Errorf("constraint %q deferrable = true, want false", c.Name)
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

		if len(env.Triggers) != 1 {
			t.Errorf("triggers = %+v, want 1 entry", env.Triggers)
		}
		trg, ok := findTrigger(env.Triggers, "trg_customers")
		if !ok {
			t.Errorf("triggers missing trg_customers")
		} else {
			if trg.Timing != "before" {
				t.Errorf("trigger timing = %q, want before", trg.Timing)
			}
			if !slices.Equal(trg.Events, []string{"insert"}) {
				t.Errorf("trigger events = %v, want [insert]", trg.Events)
			}
			if trg.Level != "row" {
				t.Errorf("trigger level = %q, want row", trg.Level)
			}
			if trg.Enabled != "origin" {
				t.Errorf("trigger enabled = %q, want origin", trg.Enabled)
			}
			if trg.Function != "app.trg_fn" {
				t.Errorf("trigger function = %q, want app.trg_fn", trg.Function)
			}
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
			"before",
			"app.trg_fn",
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
	if !fk.Validated {
		t.Errorf("foreign key validated = false, want true")
	}
	if fk.Deferrable {
		t.Errorf("foreign key deferrable = true, want false")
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

func TestSchemaMetricsMetadata(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		args := []string{"schema", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app.metrics")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}

		env := decodeJSON[tableDetailEnvelope](t, res.stdout)
		if env.Version != 1 || env.Kind != "table_detail" {
			t.Errorf("version/kind = %d/%q, want 1/table_detail", env.Version, env.Kind)
		}
		if env.Schema != "app" || env.Name != "metrics" {
			t.Errorf("table = %s.%s, want app.metrics", env.Schema, env.Name)
		}
		if env.RelationKind != "table" {
			t.Errorf("relation_kind = %q, want table", env.RelationKind)
		}
		if env.Extension {
			t.Errorf("extension = true, want false")
		}
		if !env.RowSecurity {
			t.Errorf("row_security = false, want true")
		}
		if !env.ForceRowSecurity {
			t.Errorf("force_row_security = false, want true")
		}

		id, ok := findColumn(env.Columns, "id")
		if !ok {
			t.Errorf("columns missing id: %+v", env.Columns)
		} else {
			if id.Identity != "by_default" {
				t.Errorf("column id identity = %q, want by_default", id.Identity)
			}
			if !id.NotNull {
				t.Errorf("column id not_null = false, want true")
			}
		}
		doubled, ok := findColumn(env.Columns, "doubled")
		if !ok {
			t.Errorf("columns missing doubled: %+v", env.Columns)
		} else if doubled.Generated != "stored" {
			t.Errorf("column doubled generated = %q, want stored", doubled.Generated)
		}
		label, ok := findColumn(env.Columns, "label")
		if !ok {
			t.Errorf("columns missing label: %+v", env.Columns)
		} else if label.Type != "text" || !label.NotNull {
			t.Errorf("column label = %+v, want text NOT NULL", label)
		}

		uq, ok := findConstraint(env.Constraints, "metrics_label_uq")
		if !ok {
			t.Errorf("constraints missing metrics_label_uq: %+v", env.Constraints)
		} else {
			if uq.Type != "unique" {
				t.Errorf("metrics_label_uq type = %q, want unique", uq.Type)
			}
			if !uq.Validated {
				t.Errorf("metrics_label_uq validated = false, want true")
			}
			if !uq.Deferrable {
				t.Errorf("metrics_label_uq deferrable = false, want true")
			}
		}
		nn, ok := findConstraint(env.Constraints, "metrics_label_nn")
		if !ok {
			t.Errorf("constraints missing metrics_label_nn: %+v", env.Constraints)
		} else {
			if nn.Type != "check" {
				t.Errorf("metrics_label_nn type = %q, want check", nn.Type)
			}
			if nn.Validated {
				t.Errorf("metrics_label_nn validated = true, want false")
			}
			if nn.Deferrable {
				t.Errorf("metrics_label_nn deferrable = true, want false")
			}
		}
	})

	t.Run("human", func(t *testing.T) {
		args := []string{"schema"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app.metrics")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		for _, want := range []string{
			"app.metrics  [table]",
			"IDENTITY BY DEFAULT",
			"GENERATED STORED",
			"row security: enabled",
			"row security: forced",
			"NOT VALID",
			"DEFERRABLE",
			"metrics_label_uq",
			"metrics_label_nn",
		} {
			if !strings.Contains(res.stdout, want) {
				t.Errorf("human metrics output missing %q", want)
			}
		}
	})
}

func TestSchemaExtensionFiltering(t *testing.T) {
	t.Run("json_with_extension", func(t *testing.T) {
		args := []string{"schema", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "ext")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		env := decodeJSON[schemaDetailEnvelope](t, res.stdout)
		if len(env.Functions) == 0 {
			t.Fatalf("ext schema functions = empty, want extension functions")
		}
		foundExt := false
		for _, fn := range env.Functions {
			if fn.Extension {
				foundExt = true
				break
			}
		}
		if !foundExt {
			t.Errorf("ext schema has no function with extension=true: %+v", env.Functions)
		}
	})

	t.Run("json_without_extension", func(t *testing.T) {
		args := []string{"schema", "--format", "json", "--without-extension-objects"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "ext")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		if strings.Contains(res.stdout, `"extension":true`) {
			t.Errorf("filtered output still contains extension=true: %s", redactForLog(res.stdout))
		}
		env := decodeJSON[schemaDetailEnvelope](t, res.stdout)
		if env.Relations == nil || len(env.Relations) != 0 {
			t.Errorf("relations = %+v, want non-nil empty", env.Relations)
		}
		if env.Sequences == nil || len(env.Sequences) != 0 {
			t.Errorf("sequences = %+v, want non-nil empty", env.Sequences)
		}
		if env.EnumTypes == nil || len(env.EnumTypes) != 0 {
			t.Errorf("enum_types = %+v, want non-nil empty", env.EnumTypes)
		}
		if env.Functions == nil || len(env.Functions) != 0 {
			t.Errorf("functions = %+v, want non-nil empty", env.Functions)
		}
	})

	t.Run("human_with_extension", func(t *testing.T) {
		args := []string{"schema"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "ext")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		if !strings.Contains(res.stdout, "[extension]") {
			t.Errorf("human ext output missing [extension]: %s", redactForLog(res.stdout))
		}
	})

	t.Run("human_without_extension", func(t *testing.T) {
		args := []string{"schema", "--without-extension-objects"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "ext")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		if strings.Contains(res.stdout, "[extension]") {
			t.Errorf("human filtered output still contains [extension]: %s", redactForLog(res.stdout))
		}
	})
}

func TestSchemaTwoArgTarget(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		args := []string{"schema", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "dot.schema", "t1")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		env := decodeJSON[tableDetailEnvelope](t, res.stdout)
		if env.Schema != "dot.schema" || env.Name != "t1" {
			t.Errorf("table = %s.%s, want dot.schema.t1", env.Schema, env.Name)
		}
		if env.RelationKind != "table" {
			t.Errorf("relation_kind = %q, want table", env.RelationKind)
		}
	})

	t.Run("human", func(t *testing.T) {
		args := []string{"schema"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "dot.schema", "t1")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		if !strings.Contains(res.stdout, "dot.schema.t1  [table]") {
			t.Errorf("human output missing dot.schema.t1 [table]: %s", redactForLog(res.stdout))
		}
	})

	t.Run("single_arg_dotted_schema_does_not_resolve", func(t *testing.T) {
		args := []string{"schema", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "dot.schema.t1")
		res := runCLI(t, args, "")
		errObj, _ := requireJSONError(t, res, 1)
		if errObj.Code != "not_found" {
			t.Errorf("error code = %q, want not_found", errObj.Code)
		}
		if errObj.Name != "relation_not_found" && errObj.Name != "schema_not_found" {
			t.Errorf("error name = %q, want relation_not_found or schema_not_found", errObj.Name)
		}
	})
}

func TestVersion(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"version"}} {
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("%v: expected empty stderr, got: %s", args, redactForLog(res.stderr))
		}
		if res.stdout != "pgread 0.1.0\n" {
			t.Errorf("%v: stdout = %q, want %q", args, res.stdout, "pgread 0.1.0\n")
		}
	}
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
