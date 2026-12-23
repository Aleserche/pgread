package e2e

import (
	"strings"
	"testing"
)

func checkTableStatsNonNegative(t *testing.T, ts tableStats) {
	t.Helper()
	counters := map[string]int64{
		"seq_scan":            ts.SeqScan,
		"seq_tup_read":        ts.SeqTupRead,
		"idx_scan":            ts.IDXScan,
		"idx_tup_fetch":       ts.IDXTupFetch,
		"n_tup_ins":           ts.NTupIns,
		"n_tup_upd":           ts.NTupUpd,
		"n_tup_del":           ts.NTupDel,
		"n_tup_hot_upd":       ts.NTupHotUpd,
		"n_live_tup":          ts.NLiveTup,
		"n_dead_tup":          ts.NDeadTup,
		"n_mod_since_analyze": ts.NModSinceAnalyze,
		"vacuum_count":        ts.VacuumCount,
		"autovacuum_count":    ts.AutovacuumCount,
		"analyze_count":       ts.AnalyzeCount,
		"autoanalyze_count":   ts.AutoanalyzeCount,
		"heap_blks_read":      ts.HeapBlksRead,
		"heap_blks_hit":       ts.HeapBlksHit,
		"relation_bytes":      ts.RelationBytes,
		"indexes_bytes":       ts.IndexesBytes,
		"toast_bytes":         ts.ToastBytes,
		"total_bytes":         ts.TotalBytes,
	}
	for name, v := range counters {
		if v < 0 {
			t.Errorf("table %s counter %s = %d, want non-negative", ts.Name, name, v)
		}
	}
}

func TestStatsList(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		args := []string{"stats", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}

		env := decodeJSON[statsListEnvelope](t, res.stdout)
		if env.Version != 1 {
			t.Errorf("version = %d, want 1", env.Version)
		}
		if env.Kind != "stats_list" {
			t.Errorf("kind = %q, want stats_list", env.Kind)
		}
		if env.StatsReset != nil && *env.StatsReset == "" {
			t.Errorf("stats_reset is present but empty")
		}

		var app *schemaStatsSummary
		for i := range env.Schemas {
			if env.Schemas[i].Schema == "app" {
				app = &env.Schemas[i]
				break
			}
		}
		if app == nil {
			t.Fatalf("stats schemas missing app: %+v", env.Schemas)
		}
		if app.Tables < 3 {
			t.Errorf("app tables = %d, want at least 3", app.Tables)
		}
		if app.LiveTuples < 0 {
			t.Errorf("app live_tuples = %d, want non-negative", app.LiveTuples)
		}
		if app.DeadTuples < 0 {
			t.Errorf("app dead_tuples = %d, want non-negative", app.DeadTuples)
		}
		if app.TotalBytes <= 0 {
			t.Errorf("app total_bytes = %d, want > 0", app.TotalBytes)
		}

		lower := strings.ToLower(res.stdout)
		if strings.Contains(lower, `"query"`) {
			t.Errorf("stats JSON contains forbidden query field")
		}
		if strings.Contains(lower, "application_name") {
			t.Errorf("stats JSON contains forbidden application_name")
		}
	})

	t.Run("human", func(t *testing.T) {
		args := []string{"stats"}
		args = append(args, connFlagsFor("tester")...)
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		for _, want := range []string{"stats reset:", "app"} {
			if !strings.Contains(res.stdout, want) {
				t.Errorf("human stats output missing %q: %s", want, redactForLog(res.stdout))
			}
		}
	})
}

func TestStatsSchema(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		args := []string{"stats", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}

		env := decodeJSON[statsDetailEnvelope](t, res.stdout)
		if env.Version != 1 {
			t.Errorf("version = %d, want 1", env.Version)
		}
		if env.Kind != "stats_detail" {
			t.Errorf("kind = %q, want stats_detail", env.Kind)
		}
		if env.Schema != "app" {
			t.Errorf("schema = %q, want app", env.Schema)
		}

		customers, ok := findTableStats(env.Tables, "customers")
		if !ok {
			t.Fatalf("stats tables missing customers: %+v", env.Tables)
		}
		if customers.Schema != "app" {
			t.Errorf("customers schema = %q, want app", customers.Schema)
		}
		if customers.TotalBytes <= 0 {
			t.Errorf("customers total_bytes = %d, want > 0", customers.TotalBytes)
		}
		if customers.RelationBytes <= 0 {
			t.Errorf("customers relation_bytes = %d, want > 0", customers.RelationBytes)
		}
		if customers.IndexesBytes <= 0 {
			t.Errorf("customers indexes_bytes = %d, want > 0", customers.IndexesBytes)
		}
		checkTableStatsNonNegative(t, customers)

		if _, ok := findTableStats(env.Tables, "metrics"); !ok {
			t.Errorf("stats tables missing metrics: %+v", env.Tables)
		}
	})

	t.Run("json_without_extension", func(t *testing.T) {
		args := []string{"stats", "--format", "json", "--without-extension-objects"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		env := decodeJSON[statsDetailEnvelope](t, res.stdout)
		if env.Schema != "app" || len(env.Tables) == 0 {
			t.Errorf("filtered app stats = %+v, want app tables", env)
		}
		if _, ok := findTableStats(env.Tables, "customers"); !ok {
			t.Errorf("filtered app stats missing customers: %+v", env.Tables)
		}
	})

	t.Run("human", func(t *testing.T) {
		args := []string{"stats"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		for _, want := range []string{"schema: app", "customers", "sizes:"} {
			if !strings.Contains(res.stdout, want) {
				t.Errorf("human schema stats output missing %q: %s", want, redactForLog(res.stdout))
			}
		}
	})
}

func TestStatsTable(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		args := []string{"stats", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app.customers")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}

		env := decodeJSON[statsTableEnvelope](t, res.stdout)
		if env.Version != 1 {
			t.Errorf("version = %d, want 1", env.Version)
		}
		if env.Kind != "stats_table" {
			t.Errorf("kind = %q, want stats_table", env.Kind)
		}
		if env.Schema != "app" || env.Name != "customers" {
			t.Errorf("table = %s.%s, want app.customers", env.Schema, env.Name)
		}
		if env.TotalBytes <= 0 {
			t.Errorf("total_bytes = %d, want > 0", env.TotalBytes)
		}
		if env.IndexesBytes <= 0 {
			t.Errorf("indexes_bytes = %d, want > 0", env.IndexesBytes)
		}
		checkTableStatsNonNegative(t, env.tableStats)

		pkey, ok := findIndexStats(env.Indexes, "customers_pkey")
		if !ok {
			t.Fatalf("index stats missing customers_pkey: %+v", env.Indexes)
		}
		if !pkey.Unique {
			t.Errorf("customers_pkey unique = false, want true")
		}
		if !pkey.Valid {
			t.Errorf("customers_pkey valid = false, want true")
		}
		if pkey.SizeBytes <= 0 {
			t.Errorf("customers_pkey size_bytes = %d, want > 0", pkey.SizeBytes)
		}
		counters := map[string]int64{
			"idx_scan":      pkey.IDXScan,
			"idx_tup_read":  pkey.IDXTupRead,
			"idx_tup_fetch": pkey.IDXTupFetch,
			"idx_blks_read": pkey.IDXBlksRead,
			"idx_blks_hit":  pkey.IDXBlksHit,
			"size_bytes":    pkey.SizeBytes,
		}
		for name, v := range counters {
			if v < 0 {
				t.Errorf("customers_pkey %s = %d, want non-negative", name, v)
			}
		}
	})

	t.Run("human", func(t *testing.T) {
		args := []string{"stats"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app.customers")
		res := runCLI(t, args, "")
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		for _, want := range []string{"indexes:", "customers_pkey"} {
			if !strings.Contains(res.stdout, want) {
				t.Errorf("human table stats output missing %q: %s", want, redactForLog(res.stdout))
			}
		}
	})

	t.Run("view_stats_unavailable", func(t *testing.T) {
		args := []string{"stats", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app.v_customers")
		res := runCLI(t, args, "")
		errObj, _ := requireJSONError(t, res, 1)
		if errObj.Code != "not_found" {
			t.Errorf("error code = %q, want not_found", errObj.Code)
		}
		if errObj.Name != "stats_unavailable" {
			t.Errorf("error name = %q, want stats_unavailable", errObj.Name)
		}
	})

	t.Run("missing_relation", func(t *testing.T) {
		args := []string{"stats", "--format", "json"}
		args = append(args, connFlagsFor("tester")...)
		args = append(args, "app.nosuch")
		res := runCLI(t, args, "")
		errObj, _ := requireJSONError(t, res, 1)
		if errObj.Code != "not_found" {
			t.Errorf("error code = %q, want not_found", errObj.Code)
		}
		if errObj.Name != "relation_not_found" {
			t.Errorf("error name = %q, want relation_not_found", errObj.Name)
		}
	})
}
