package plan

import (
	"encoding/json"
	"strings"
	"testing"
)

const sample = `[
  {
    "Plan": {
      "Node Type": "Index Scan",
      "Relation Name": "customers",
      "Schema": "app",
      "Index Name": "idx_email",
      "Filter": "(email = 'CANARY_FILTER'::text)",
      "Index Cond": "(email = 'CANARY_COND'::text)",
      "Output": ["CANARY_OUTPUT"],
      "Sort Key": ["CANARY_SORT KEY"],
      "Plan Rows": 1,
      "Plan Width": 32,
      "Startup Cost": 0.15,
      "Total Cost": 8.17,
      "Parallel Aware": false,
      "Rows Removed by Filter": 7,
      "Actual Rows": 1,
      "Actual Loops": 1,
      "Actual Startup Time": 0.01,
      "Actual Total Time": 0.02,
      "Buffers": {"Shared Hit Blocks": 3, "Bad": "CANARY_BUFFER", "Shared Read Blocks": 1},
      "Plans": [
        {
          "Node Type": "Seq Scan",
          "Relation Name": "orders",
          "Hash Cond": "(id = 'CANARY_HASH')",
          "Plan Rows": "CANARY_WRONGTYPE",
          "Plan Width": 8,
          "Unknown Field": "CANARY_UNKNOWN"
        }
      ],
      "Mystery": "CANARY_MYSTERY"
    },
    "Planning Time": 0.123,
    "Execution Time": 0.456,
    "Secret": "CANARY_TOP"
  }
]`

func TestFilter(t *testing.T) {
	res, err := Filter([]byte(sample))
	if err != nil {
		t.Fatalf("Filter: %v", err)
	}
	if res.Plan.NodeType != "Index Scan" || res.Plan.RelationName != "customers" || res.Plan.IndexName != "idx_email" {
		t.Errorf("unexpected node: %+v", res.Plan)
	}
	if res.Plan.PlanRows == nil || *res.Plan.PlanRows != 1 || res.Plan.TotalCost == nil || *res.Plan.TotalCost != 8.17 {
		t.Errorf("numeric fields not preserved")
	}
	if res.Plan.ParallelAware == nil || *res.Plan.ParallelAware != false {
		t.Errorf("ParallelAware not preserved")
	}
	if res.Plan.RowsRemovedByFilter == nil || *res.Plan.RowsRemovedByFilter != 7 {
		t.Errorf("RowsRemovedByFilter not preserved")
	}
	if len(res.Plan.Buffers) != 2 || res.Plan.Buffers["Shared Hit Blocks"] != 3 {
		t.Errorf("Buffers: %#v", res.Plan.Buffers)
	}
	if _, ok := res.Plan.Buffers["Bad"]; ok {
		t.Errorf("non-numeric buffer entry kept")
	}
	if len(res.Plan.Plans) != 1 {
		t.Fatalf("children: %d", len(res.Plan.Plans))
	}
	child := res.Plan.Plans[0]
	if child.NodeType != "Seq Scan" || child.PlanRows != nil {
		t.Errorf("wrongly-typed allowed field should be dropped: %+v", child)
	}
	if res.PlanningTime == nil || *res.PlanningTime != 0.123 || res.ExecutionTime == nil || *res.ExecutionTime != 0.456 {
		t.Errorf("timings missing")
	}

	out, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "CANARY") {
		t.Errorf("canary leaked into filtered output: %s", out)
	}
	for _, forbidden := range []string{`"filter":`, `"index_cond":`, `"output":`, `"sort_key":`, `"hash_cond":`, `"mystery":`, `"secret":`} {
		if strings.Contains(string(out), forbidden) {
			t.Errorf("forbidden key %q present: %s", forbidden, out)
		}
	}
}

func TestFilterInvalid(t *testing.T) {
	for _, raw := range []string{"", "{}", "[]", `[{"NoPlan": 1}]`, `[{"Plan": "x"}]`} {
		if _, err := Filter([]byte(raw)); err == nil {
			t.Errorf("expected error for %q", raw)
		}
	}
}
