package app

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Aleserche/pgread/internal/catalog"
	"github.com/Aleserche/pgread/internal/pgerr"
	"github.com/Aleserche/pgread/internal/plan"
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

type statsListEnvelope struct {
	Version int    `json:"version"`
	Kind    string `json:"kind"`
	*catalog.StatsList
}

type statsDetailEnvelope struct {
	Version int    `json:"version"`
	Kind    string `json:"kind"`
	*catalog.SchemaStats
}

type statsTableEnvelope struct {
	Version int    `json:"version"`
	Kind    string `json:"kind"`
	*catalog.TableStatsDetail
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
		fmt.Fprintf(&b, "  %s  %s%s\n", safe(r.Name), safe(r.Kind), extensionMark(r.Extension))
	}
	if len(d.Relations) == 0 {
		b.WriteString("  (none)\n")
	}
	b.WriteString("sequences:\n")
	if len(d.Sequences) == 0 {
		b.WriteString("  (none)\n")
	}
	for _, s := range d.Sequences {
		fmt.Fprintf(&b, "  %s%s\n", safe(s.Name), extensionMark(s.Extension))
	}
	b.WriteString("enum types:\n")
	if len(d.EnumTypes) == 0 {
		b.WriteString("  (none)\n")
	}
	for _, e := range d.EnumTypes {
		fmt.Fprintf(&b, "  %s%s\n", safe(e.Name), extensionMark(e.Extension))
	}
	b.WriteString("functions:\n")
	if len(d.Functions) == 0 {
		b.WriteString("  (none)\n")
	}
	for _, f := range d.Functions {
		fmt.Fprintf(&b, "  %s(%s) -> %s  [%s]%s\n", safe(f.Name), safe(f.Args), safe(f.Returns), safe(f.Kind), extensionMark(f.Extension))
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return outputErr()
	}
	return nil
}

func extensionMark(ext bool) string {
	if ext {
		return "  [extension]"
	}
	return ""
}

func renderTableDetailHuman(w io.Writer, d *catalog.TableDetail) *pgerr.Error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s.%s  [%s]%s\n", safe(d.Schema), safe(d.Name), safe(d.Kind), extensionMark(d.Extension))
	if d.RowSecurity {
		b.WriteString("row security: enabled\n")
	}
	if d.ForceRowSecurity {
		b.WriteString("row security: forced\n")
	}

	b.WriteString("columns:\n")
	for _, c := range d.Columns {
		null := "NULL"
		if c.NotNull {
			null = "NOT NULL"
		}
		extra := ""
		if c.Identity != "" {
			extra += "  IDENTITY " + strings.ToUpper(strings.ReplaceAll(safe(c.Identity), "_", " "))
		}
		if c.Generated != "" {
			extra += "  GENERATED " + strings.ToUpper(safe(c.Generated))
		}
		fmt.Fprintf(&b, "  %s  %s  %s%s\n", safe(c.Name), safe(c.Type), null, extra)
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
		extra := ""
		if !c.Validated {
			extra += "  NOT VALID"
		}
		if c.Deferrable {
			extra += "  DEFERRABLE"
		}
		fmt.Fprintf(&b, "  %s  %s%s%s%s\n", safe(c.Name), safe(c.Type), cols, ref, extra)
	}
	if len(d.Constraints) == 0 {
		b.WriteString("  (none)\n")
	}

	if len(d.BaseRelations) > 0 {
		b.WriteString("base relations:\n")
		for _, r := range d.BaseRelations {
			fmt.Fprintf(&b, "  %s  %s%s\n", safe(r.Name), safe(r.Kind), extensionMark(r.Extension))
		}
	}

	b.WriteString("triggers:\n")
	if len(d.Triggers) == 0 {
		b.WriteString("  (none)\n")
	}
	for _, t := range d.Triggers {
		fmt.Fprintf(&b, "  %s  %s  %s  %s  %s", safe(t.Name), safe(t.Timing), safe(strings.Join(t.Events, ", ")), safe(t.Level), safe(t.Enabled))
		if t.Function != "" {
			fmt.Fprintf(&b, "  %s", safe(t.Function))
		}
		b.WriteByte('\n')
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

func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	v := float64(n)
	idx := -1
	for v >= unit && idx < len(units)-1 {
		v /= unit
		idx++
	}
	return strconv.FormatFloat(v, 'f', 1, 64) + " " + units[idx]
}

func formatTime(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}

func formatOptInt(v *int64) string {
	if v == nil {
		return "-"
	}
	return strconv.FormatInt(*v, 10)
}

func renderStatsListHuman(w io.Writer, list *catalog.StatsList) *pgerr.Error {
	var b strings.Builder
	fmt.Fprintf(&b, "stats reset: %s\n", formatTime(list.StatsReset))
	tw := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SCHEMA\tTABLES\tLIVE_TUPLES\tDEAD_TUPLES\tSIZE")
	for _, s := range list.Schemas {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%s\n", safe(s.Schema), s.Tables, s.LiveTuples, s.DeadTuples, formatBytes(s.TotalBytes))
	}
	if err := tw.Flush(); err != nil {
		return outputErr()
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return outputErr()
	}
	return nil
}

func writeTableStatsLines(b *strings.Builder, ts *catalog.TableStats, indent string) {
	fmt.Fprintf(b, "%ssizes: relation=%s  indexes=%s  toast=%s  total=%s\n",
		indent, formatBytes(ts.RelationBytes), formatBytes(ts.IndexesBytes), formatBytes(ts.ToastBytes), formatBytes(ts.TotalBytes))
	fmt.Fprintf(b, "%sscans: seq=%d  seq_tup_read=%d  idx=%d  idx_tup_fetch=%d\n",
		indent, ts.SeqScan, ts.SeqTuplesRead, ts.IndexScan, ts.IndexTuplesFetched)
	fmt.Fprintf(b, "%stuples: live=%d  dead=%d  ins=%d  upd=%d  del=%d  hot_upd=%d  mod_since_analyze=%d\n",
		indent, ts.LiveTuples, ts.DeadTuples, ts.TuplesInserted, ts.TuplesUpdated, ts.TuplesDeleted, ts.TuplesHotUpdated, ts.ModSinceAnalyze)
	fmt.Fprintf(b, "%sio: heap_blks_read=%d  heap_blks_hit=%d\n", indent, ts.HeapBlocksRead, ts.HeapBlocksHit)
	fmt.Fprintf(b, "%smaintenance: last_vacuum=%s  last_autovacuum=%s  last_analyze=%s  last_autoanalyze=%s\n",
		indent, formatTime(ts.LastVacuum), formatTime(ts.LastAutovacuum), formatTime(ts.LastAnalyze), formatTime(ts.LastAutoanalyze))
	fmt.Fprintf(b, "%scounts: vacuum=%d  autovacuum=%d  analyze=%d  autoanalyze=%d\n",
		indent, ts.VacuumCount, ts.AutovacuumCount, ts.AnalyzeCount, ts.AutoanalyzeCount)
	if ts.LastSeqScan != nil || ts.LastIndexScan != nil || ts.InsertsSinceVacuum != nil {
		fmt.Fprintf(b, "%sextended: last_seq_scan=%s  last_idx_scan=%s  n_ins_since_vacuum=%s\n",
			indent, formatTime(ts.LastSeqScan), formatTime(ts.LastIndexScan), formatOptInt(ts.InsertsSinceVacuum))
	}
}

func renderStatsSchemaHuman(w io.Writer, d *catalog.SchemaStats) *pgerr.Error {
	var b strings.Builder
	fmt.Fprintf(&b, "schema: %s\n", safe(d.Schema))
	b.WriteString("tables:\n")
	if len(d.Tables) == 0 {
		b.WriteString("  (none)\n")
	}
	for i := range d.Tables {
		ts := &d.Tables[i]
		fmt.Fprintf(&b, "  %s%s\n", safe(ts.Name), extensionMark(ts.Extension))
		writeTableStatsLines(&b, ts, "    ")
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return outputErr()
	}
	return nil
}

func renderStatsTableHuman(w io.Writer, d *catalog.TableStatsDetail) *pgerr.Error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s.%s%s\n", safe(d.Schema), safe(d.Name), extensionMark(d.Extension))
	writeTableStatsLines(&b, &d.TableStats, "  ")
	b.WriteString("indexes:\n")
	if len(d.Indexes) == 0 {
		b.WriteString("  (none)\n")
	}
	for _, idx := range d.Indexes {
		state := "valid"
		if !idx.Valid {
			state = "invalid"
		}
		uniq := ""
		if idx.Unique {
			uniq = " unique"
		}
		fmt.Fprintf(&b, "  %s  [%s%s]  size=%s  idx_scan=%d  idx_tup_read=%d  idx_tup_fetch=%d  idx_blks_read=%d  idx_blks_hit=%d\n",
			safe(idx.Name), state, uniq, formatBytes(idx.SizeBytes), idx.IndexScan, idx.IndexTuplesRead, idx.IndexTuplesFetched, idx.BlocksRead, idx.BlocksHit)
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return outputErr()
	}
	return nil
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
