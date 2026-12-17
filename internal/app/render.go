package app

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"pgread/internal/catalog"
	"pgread/internal/pgerr"
	"pgread/internal/plan"
)

type errorEnvelope struct {
	Version int          `json:"version"`
	Kind    string       `json:"kind"`
	Error   *pgerr.Error `json:"error"`
}

type schemaListEnvelope struct {
	Version int                     `json:"version"`
	Kind    string                  `json:"kind"`
	Schemas []catalog.SchemaSummary `json:"schemas"`
}

type schemaDetailEnvelope struct {
	Version int    `json:"version"`
	Kind    string `json:"kind"`
	*catalog.SchemaDetail
}

type tableDetailEnvelope struct {
	Version int    `json:"version"`
	Kind    string `json:"kind"`
	*catalog.TableDetail
}

type explainEnvelope struct {
	Version int    `json:"version"`
	Kind    string `json:"kind"`
	Analyze bool   `json:"analyze"`
	*plan.Result
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func renderSchemaListHuman(w io.Writer, list []catalog.SchemaSummary) *pgerr.Error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SCHEMA\tRELATIONS")
	for _, s := range list {
		fmt.Fprintf(tw, "%s\t%d\n", safe(s.Name), s.Relations)
	}
	if err := tw.Flush(); err != nil {
		return outputErr()
	}
	return nil
}

func renderSchemaDetailHuman(w io.Writer, d *catalog.SchemaDetail) *pgerr.Error {
	var b strings.Builder
	fmt.Fprintf(&b, "schema: %s\n", safe(d.Schema))
	b.WriteString("relations:\n")
	for _, r := range d.Relations {
		fmt.Fprintf(&b, "  %s  %s\n", safe(r.Name), safe(r.Kind))
	}
	if len(d.Relations) == 0 {
		b.WriteString("  (none)\n")
	}
	b.WriteString("sequences:\n")
	if len(d.Sequences) == 0 {
		b.WriteString("  (none)\n")
	}
	for _, s := range d.Sequences {
		fmt.Fprintf(&b, "  %s\n", safe(s))
	}
	b.WriteString("enum types:\n")
	if len(d.EnumTypes) == 0 {
		b.WriteString("  (none)\n")
	}
	for _, s := range d.EnumTypes {
		fmt.Fprintf(&b, "  %s\n", safe(s))
	}
	b.WriteString("functions:\n")
	if len(d.Functions) == 0 {
		b.WriteString("  (none)\n")
	}
	for _, f := range d.Functions {
		fmt.Fprintf(&b, "  %s(%s) -> %s  [%s]\n", safe(f.Name), safe(f.Args), safe(f.Returns), safe(f.Kind))
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return outputErr()
	}
	return nil
}

func renderTableDetailHuman(w io.Writer, d *catalog.TableDetail) *pgerr.Error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s.%s  [%s]\n", safe(d.Schema), safe(d.Name), safe(d.Kind))

	b.WriteString("columns:\n")
	for _, c := range d.Columns {
		null := "NULL"
		if c.NotNull {
			null = "NOT NULL"
		}
		fmt.Fprintf(&b, "  %s  %s  %s\n", safe(c.Name), safe(c.Type), null)
	}
	if len(d.Columns) == 0 {
		b.WriteString("  (none)\n")
	}

	b.WriteString("indexes:\n")
	for _, idx := range d.Indexes {
		uniq := ""
		if idx.Unique {
			uniq = " UNIQUE"
		}
		expr := ""
		if idx.HasExpression {
			expr = " (expression)"
		}
		inc := ""
		if len(idx.Include) > 0 {
			inc = " INCLUDE(" + safe(strings.Join(idx.Include, ", ")) + ")"
		}
		fmt.Fprintf(&b, "  %s  %s%s  (%s)%s%s\n", safe(idx.Name), safe(idx.Method), uniq, safe(strings.Join(idx.Columns, ", ")), inc, expr)
	}
	if len(d.Indexes) == 0 {
		b.WriteString("  (none)\n")
	}

	b.WriteString("constraints:\n")
	for _, c := range d.Constraints {
		cols := ""
		if len(c.Columns) > 0 {
			cols = " (" + safe(strings.Join(c.Columns, ", ")) + ")"
		}
		ref := ""
		if c.References != "" {
			ref = " -> " + safe(c.References)
			if len(c.ReferenceColumns) > 0 {
				ref += "(" + safe(strings.Join(c.ReferenceColumns, ", ")) + ")"
			}
		}
		fmt.Fprintf(&b, "  %s  %s%s%s\n", safe(c.Name), safe(c.Type), cols, ref)
	}
	if len(d.Constraints) == 0 {
		b.WriteString("  (none)\n")
	}

	if len(d.BaseRelations) > 0 {
		b.WriteString("base relations:\n")
		for _, r := range d.BaseRelations {
			fmt.Fprintf(&b, "  %s  %s\n", safe(r.Name), safe(r.Kind))
		}
	}

	b.WriteString("triggers:\n")
	if len(d.Triggers) == 0 {
		b.WriteString("  (none)\n")
	}
	for _, t := range d.Triggers {
		fmt.Fprintf(&b, "  %s\n", safe(t))
	}

	if _, err := io.WriteString(w, b.String()); err != nil {
		return outputErr()
	}
	return nil
}

func renderExplainHuman(w io.Writer, analyze bool, res *plan.Result) *pgerr.Error {
	var b strings.Builder
	renderPlanNode(&b, res.Plan, 0)
	if res.PlanningTime != nil {
		fmt.Fprintf(&b, "Planning Time: %s ms\n", num(*res.PlanningTime))
	}
	if res.ExecutionTime != nil {
		fmt.Fprintf(&b, "Execution Time: %s ms\n", num(*res.ExecutionTime))
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return outputErr()
	}
	return nil
}

func renderPlanNode(b *strings.Builder, n *plan.Node, depth int) {
	if n == nil {
		return
	}
	pad := strings.Repeat("  ", depth)
	var parts []string
	if n.NodeType != "" {
		parts = append(parts, safe(n.NodeType))
	}
	if n.JoinType != "" {
		parts = append(parts, "join="+safe(n.JoinType))
	}
	if n.RelationName != "" {
		rel := "on " + safe(n.RelationName)
		if n.Schema != "" {
			rel = "on " + safe(n.Schema) + "." + safe(n.RelationName)
		}
		parts = append(parts, rel)
	}
	if n.IndexName != "" {
		parts = append(parts, "using "+safe(n.IndexName))
	}
	if n.ScanDirection != "" {
		parts = append(parts, safe(n.ScanDirection))
	}
	if n.Strategy != "" {
		parts = append(parts, "strategy="+safe(n.Strategy))
	}
	if n.CTEName != "" {
		parts = append(parts, "cte="+safe(n.CTEName))
	}
	if n.SubplanName != "" {
		parts = append(parts, safe(n.SubplanName))
	}
	b.WriteString(pad)
	b.WriteString(strings.Join(parts, " "))

	var stats []string
	if n.StartupCost != nil && n.TotalCost != nil {
		stats = append(stats, fmt.Sprintf("cost=%s..%s", num(*n.StartupCost), num(*n.TotalCost)))
	}
	if n.PlanRows != nil {
		stats = append(stats, "rows="+num(*n.PlanRows))
	}
	if n.PlanWidth != nil {
		stats = append(stats, "width="+num(*n.PlanWidth))
	}
	if len(stats) > 0 {
		fmt.Fprintf(b, " (%s)", strings.Join(stats, " "))
	}
	var actual []string
	if n.ActualStartupTime != nil && n.ActualTotalTime != nil {
		actual = append(actual, fmt.Sprintf("time=%s..%s", num(*n.ActualStartupTime), num(*n.ActualTotalTime)))
	}
	if n.ActualRows != nil {
		actual = append(actual, "rows="+num(*n.ActualRows))
	}
	if n.ActualLoops != nil {
		actual = append(actual, "loops="+num(*n.ActualLoops))
	}
	if len(actual) > 0 {
		fmt.Fprintf(b, " (actual %s)", strings.Join(actual, " "))
	}
	if n.WorkersPlanned != nil || n.WorkersLaunched != nil {
		var w []string
		if n.WorkersPlanned != nil {
			w = append(w, "planned="+num(*n.WorkersPlanned))
		}
		if n.WorkersLaunched != nil {
			w = append(w, "launched="+num(*n.WorkersLaunched))
		}
		fmt.Fprintf(b, " (workers %s)", strings.Join(w, " "))
	}
	b.WriteByte('\n')

	if len(n.Buffers) > 0 {
		keys := make([]string, 0, len(n.Buffers))
		for k := range n.Buffers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		kv := make([]string, 0, len(keys))
		for _, k := range keys {
			kv = append(kv, safe(k)+"="+num(n.Buffers[k]))
		}
		fmt.Fprintf(b, "%s  buffers: %s\n", pad, strings.Join(kv, " "))
	}
	for _, c := range n.Plans {
		renderPlanNode(b, c, depth+1)
	}
}

func num(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func outputErr() *pgerr.Error {
	return pgerr.Local("internal", "output_error", "could not write output")
}

// safe neutralizes control characters (including ESC) in server-provided
// identifiers before they are written to a terminal. JSON output does not
// need this because encoding/json escapes control characters itself.
func safe(s string) string {
	needs := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			needs = true
			break
		}
	}
	if !needs {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			b.WriteByte('?')
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
