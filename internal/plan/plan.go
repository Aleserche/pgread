// Package plan filters EXPLAIN (FORMAT JSON) output down to a strict allowlist
// of structural fields. Any field that can carry expressions or literals
// (Filter, Index Cond, Output, Sort Key, ...) is dropped, even if an allowed
// field happens to have an unexpected JSON type.
package plan

import (
	"encoding/json"
	"errors"
)

// ErrInvalidPlan means the server output was not a JSON plan array.
var ErrInvalidPlan = errors.New("unexpected EXPLAIN JSON shape")

// Node is the filtered plan node. Only structural fields exist here.
type Node struct {
	NodeType            string             `json:"node_type,omitempty"`
	RelationName        string             `json:"relation_name,omitempty"`
	Schema              string             `json:"schema,omitempty"`
	IndexName           string             `json:"index_name,omitempty"`
	ScanDirection       string             `json:"scan_direction,omitempty"`
	JoinType            string             `json:"join_type,omitempty"`
	Strategy            string             `json:"strategy,omitempty"`
	ParentRelationship  string             `json:"parent_relationship,omitempty"`
	CTEName             string             `json:"cte_name,omitempty"`
	SubplanName         string             `json:"subplan_name,omitempty"`
	ParallelAware       *bool              `json:"parallel_aware,omitempty"`
	PlanRows            *float64           `json:"plan_rows,omitempty"`
	PlanWidth           *float64           `json:"plan_width,omitempty"`
	StartupCost         *float64           `json:"startup_cost,omitempty"`
	TotalCost           *float64           `json:"total_cost,omitempty"`
	RowsRemovedByFilter *float64           `json:"rows_removed_by_filter,omitempty"`
	ActualRows          *float64           `json:"actual_rows,omitempty"`
	ActualLoops         *float64           `json:"actual_loops,omitempty"`
	ActualStartupTime   *float64           `json:"actual_startup_time,omitempty"`
	ActualTotalTime     *float64           `json:"actual_total_time,omitempty"`
	WorkersPlanned      *float64           `json:"workers_planned,omitempty"`
	WorkersLaunched     *float64           `json:"workers_launched,omitempty"`
	SortSpaceUsed       *float64           `json:"sort_space_used,omitempty"`
	SortSpaceType       string             `json:"sort_space_type,omitempty"`
	Buffers             map[string]float64 `json:"buffers,omitempty"`
	Plans               []*Node            `json:"plans,omitempty"`
}

// Result is the filtered top-level EXPLAIN output.
type Result struct {
	Plan          *Node    `json:"plan"`
	PlanningTime  *float64 `json:"planning_time_ms,omitempty"`
	ExecutionTime *float64 `json:"execution_time_ms,omitempty"`
}

// Filter parses the raw JSON document returned by EXPLAIN (FORMAT JSON) and
// keeps only allowlisted fields.
func Filter(raw []byte) (*Result, error) {
	var top []json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil || len(top) == 0 {
		return nil, ErrInvalidPlan
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(top[0], &obj); err != nil || obj == nil {
		return nil, ErrInvalidPlan
	}
	planRaw, ok := obj["Plan"]
	if !ok {
		return nil, ErrInvalidPlan
	}
	node, ok := filterNode(planRaw)
	if !ok || node == nil {
		return nil, ErrInvalidPlan
	}
	res := &Result{
		Plan:          node,
		PlanningTime:  number(obj["Planning Time"]),
		ExecutionTime: number(obj["Execution Time"]),
	}
	return res, nil
}

func filterNode(raw json.RawMessage) (*Node, bool) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, false
	}
	nodeType := str(obj["Node Type"])
	if nodeType == "" {
		return nil, false
	}
	n := &Node{
		NodeType:            nodeType,
		RelationName:        str(obj["Relation Name"]),
		Schema:              str(obj["Schema"]),
		IndexName:           str(obj["Index Name"]),
		ScanDirection:       str(obj["Scan Direction"]),
		JoinType:            str(obj["Join Type"]),
		Strategy:            str(obj["Strategy"]),
		ParentRelationship:  str(obj["Parent Relationship"]),
		CTEName:             str(obj["CTE Name"]),
		SubplanName:         str(obj["Subplan Name"]),
		ParallelAware:       boolean(obj["Parallel Aware"]),
		PlanRows:            number(obj["Plan Rows"]),
		PlanWidth:           number(obj["Plan Width"]),
		StartupCost:         number(obj["Startup Cost"]),
		TotalCost:           number(obj["Total Cost"]),
		RowsRemovedByFilter: number(obj["Rows Removed by Filter"]),
		ActualRows:          number(obj["Actual Rows"]),
		ActualLoops:         number(obj["Actual Loops"]),
		ActualStartupTime:   number(obj["Actual Startup Time"]),
		ActualTotalTime:     number(obj["Actual Total Time"]),
		WorkersPlanned:      number(obj["Workers Planned"]),
		WorkersLaunched:     number(obj["Workers Launched"]),
		SortSpaceUsed:       number(obj["Sort Space Used"]),
		SortSpaceType:       str(obj["Sort Space Type"]),
		Buffers:             buffers(obj),
	}
	if plansRaw, ok := obj["Plans"]; ok {
		var children []json.RawMessage
		if err := json.Unmarshal(plansRaw, &children); err == nil {
			for _, c := range children {
				if cn, ok := filterNode(c); ok && cn != nil {
					n.Plans = append(n.Plans, cn)
				}
			}
		}
	}
	return n, true
}

func str(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

func boolean(raw json.RawMessage) *bool {
	if len(raw) == 0 {
		return nil
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil
	}
	return &b
}

func number(raw json.RawMessage) *float64 {
	if len(raw) == 0 {
		return nil
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil
	}
	return &f
}

var bufferKeys = map[string]string{
	"Shared Hit Blocks":     "shared_hit",
	"Shared Read Blocks":    "shared_read",
	"Shared Dirtied Blocks": "shared_dirtied",
	"Shared Written Blocks": "shared_written",
	"Local Hit Blocks":      "local_hit",
	"Local Read Blocks":     "local_read",
	"Local Dirtied Blocks":  "local_dirtied",
	"Local Written Blocks":  "local_written",
	"Temp Read Blocks":      "temp_read",
	"Temp Written Blocks":   "temp_written",
}

// buffers collects allowlisted buffer counters. PostgreSQL emits them as
// direct node fields ("Shared Hit Blocks", ...); a nested "Buffers" object is
// also accepted for forward compatibility. Unknown keys are dropped.
func buffers(obj map[string]json.RawMessage) map[string]float64 {
	out := map[string]float64{}
	collect := func(m map[string]json.RawMessage) {
		for k, outKey := range bufferKeys {
			raw, ok := m[k]
			if !ok {
				continue
			}
			f := number(raw)
			if f == nil {
				continue
			}
			out[outKey] = *f
		}
	}
	if raw, ok := obj["Buffers"]; ok {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err == nil {
			collect(m)
		}
	}
	collect(obj)
	if len(out) == 0 {
		return nil
	}
	return out
}
