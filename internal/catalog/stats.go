package catalog

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// ErrStatsUnavailable is returned when a relation exists but has no row in
// the user statistics views (for example views, sequences or foreign tables).
var ErrStatsUnavailable = errors.New("statistics are not available for relation")

// StatsList is the overview of table statistics across schemas.
type StatsList struct {
	StatsReset *time.Time           `json:"stats_reset"`
	Schemas    []SchemaStatsSummary `json:"schemas"`
}

// SchemaStatsSummary is one schema's aggregate table statistics.
type SchemaStatsSummary struct {
	Schema     string `json:"schema"`
	Tables     int    `json:"tables"`
	LiveTuples int64  `json:"live_tuples"`
	DeadTuples int64  `json:"dead_tuples"`
	TotalBytes int64  `json:"total_bytes"`
}

// SchemaStats lists the table statistics of one schema.
type SchemaStats struct {
	Schema string       `json:"schema"`
	Tables []TableStats `json:"tables"`
}

// TableStats is the statistics row of one table.
type TableStats struct {
	Schema             string     `json:"schema"`
	Name               string     `json:"name"`
	Extension          bool       `json:"extension,omitempty"`
	SeqScan            int64      `json:"seq_scan"`
	SeqTuplesRead      int64      `json:"seq_tup_read"`
	IndexScan          int64      `json:"idx_scan"`
	IndexTuplesFetched int64      `json:"idx_tup_fetch"`
	TuplesInserted     int64      `json:"n_tup_ins"`
	TuplesUpdated      int64      `json:"n_tup_upd"`
	TuplesDeleted      int64      `json:"n_tup_del"`
	TuplesHotUpdated   int64      `json:"n_tup_hot_upd"`
	LiveTuples         int64      `json:"n_live_tup"`
	DeadTuples         int64      `json:"n_dead_tup"`
	ModSinceAnalyze    int64      `json:"n_mod_since_analyze"`
	LastVacuum         *time.Time `json:"last_vacuum,omitempty"`
	LastAutovacuum     *time.Time `json:"last_autovacuum,omitempty"`
	LastAnalyze        *time.Time `json:"last_analyze,omitempty"`
	LastAutoanalyze    *time.Time `json:"last_autoanalyze,omitempty"`
	VacuumCount        int64      `json:"vacuum_count"`
	AutovacuumCount    int64      `json:"autovacuum_count"`
	AnalyzeCount       int64      `json:"analyze_count"`
	AutoanalyzeCount   int64      `json:"autoanalyze_count"`
	HeapBlocksRead     int64      `json:"heap_blks_read"`
	HeapBlocksHit      int64      `json:"heap_blks_hit"`
	RelationBytes      int64      `json:"relation_bytes"`
	IndexesBytes       int64      `json:"indexes_bytes"`
	ToastBytes         int64      `json:"toast_bytes"`
	TotalBytes         int64      `json:"total_bytes"`
	LastSeqScan        *time.Time `json:"last_seq_scan,omitempty"`
	LastIndexScan      *time.Time `json:"last_idx_scan,omitempty"`
	InsertsSinceVacuum *int64     `json:"n_ins_since_vacuum,omitempty"`
}

// IndexStats is the statistics row of one index.
type IndexStats struct {
	Name               string `json:"name"`
	Unique             bool   `json:"unique"`
	Valid              bool   `json:"valid"`
	IndexScan          int64  `json:"idx_scan"`
	IndexTuplesRead    int64  `json:"idx_tup_read"`
	IndexTuplesFetched int64  `json:"idx_tup_fetch"`
	BlocksRead         int64  `json:"idx_blks_read"`
	BlocksHit          int64  `json:"idx_blks_hit"`
	SizeBytes          int64  `json:"size_bytes"`
}

// TableStatsDetail is the statistics of one table together with its indexes.
type TableStatsDetail struct {
	TableStats
	Indexes []IndexStats `json:"indexes"`
}

type statsCaps struct {
	lastSeqScan    bool
	lastIdxScan    bool
	insSinceVacuum bool
}

// detectStatsCaps checks which optional pg_stat_user_tables columns exist.
// last_seq_scan and last_idx_scan were added in PostgreSQL 16, and
// n_ins_since_vacuum in PostgreSQL 16 as well.
func detectStatsCaps(ctx context.Context, tx pgx.Tx) (statsCaps, error) {
	var c statsCaps
	err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute
                WHERE attrelid = 'pg_catalog.pg_stat_user_tables'::regclass
                  AND attname = 'last_seq_scan' AND NOT attisdropped),
       EXISTS (SELECT 1 FROM pg_catalog.pg_attribute
                WHERE attrelid = 'pg_catalog.pg_stat_user_tables'::regclass
                  AND attname = 'last_idx_scan' AND NOT attisdropped),
       EXISTS (SELECT 1 FROM pg_catalog.pg_attribute
                WHERE attrelid = 'pg_catalog.pg_stat_user_tables'::regclass
                  AND attname = 'n_ins_since_vacuum' AND NOT attisdropped)`).Scan(&c.lastSeqScan, &c.lastIdxScan, &c.insSinceVacuum)
	if err != nil {
		return statsCaps{}, err
	}
	return c, nil
}

// tableStatsSelect builds the shared table statistics query prefix. The only
// variation is the static selection of optional columns based on capability
// flags; no user-supplied value is ever interpolated into SQL.
func tableStatsSelect(caps statsCaps) string {
	var b strings.Builder
	b.WriteString(`
SELECT s.schemaname, s.relname,
       COALESCE(s.seq_scan,0),
       COALESCE(s.seq_tup_read,0),
       COALESCE(s.idx_scan,0),
       COALESCE(s.idx_tup_fetch,0),
       COALESCE(s.n_tup_ins,0),
       COALESCE(s.n_tup_upd,0),
       COALESCE(s.n_tup_del,0),
       COALESCE(s.n_tup_hot_upd,0),
       COALESCE(s.n_live_tup,0),
       COALESCE(s.n_dead_tup,0),
       COALESCE(s.n_mod_since_analyze,0),
       s.last_vacuum,
       s.last_autovacuum,
       s.last_analyze,
       s.last_autoanalyze,
       COALESCE(s.vacuum_count,0),
       COALESCE(s.autovacuum_count,0),
       COALESCE(s.analyze_count,0),
       COALESCE(s.autoanalyze_count,0),
       COALESCE(st.heap_blks_read,0),
       COALESCE(st.heap_blks_hit,0),
       pg_catalog.pg_relation_size(c.oid),
       pg_catalog.pg_indexes_size(c.oid),
       pg_catalog.pg_total_relation_size(c.oid) - pg_catalog.pg_relation_size(c.oid) - pg_catalog.pg_indexes_size(c.oid),
       pg_catalog.pg_total_relation_size(c.oid),`)
	if caps.lastSeqScan {
		b.WriteString("\n       s.last_seq_scan,")
	} else {
		b.WriteString("\n       NULL::timestamptz,")
	}
	if caps.lastIdxScan {
		b.WriteString("\n       s.last_idx_scan,")
	} else {
		b.WriteString("\n       NULL::timestamptz,")
	}
	if caps.insSinceVacuum {
		b.WriteString("\n       s.n_ins_since_vacuum,")
	} else {
		b.WriteString("\n       NULL::bigint,")
	}
	b.WriteString(`
       EXISTS (SELECT 1 FROM pg_catalog.pg_depend d
                WHERE d.classid = 'pg_catalog.pg_class'::regclass
                  AND d.objid = c.oid AND d.deptype = 'e')
FROM pg_catalog.pg_stat_user_tables s
JOIN pg_catalog.pg_class c ON c.oid = s.relid
LEFT JOIN pg_catalog.pg_statio_user_tables st ON st.relid = s.relid`)
	return b.String()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func timestamptzPtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

// scanTableStats scans the 31 shared table statistics columns.
func scanTableStats(row rowScanner, caps statsCaps) (*TableStats, error) {
	var ts TableStats
	var lastVacuum, lastAutovacuum, lastAnalyze, lastAutoanalyze pgtype.Timestamptz
	var lastSeqScan, lastIdxScan pgtype.Timestamptz
	var insSinceVacuum pgtype.Int8
	err := row.Scan(
		&ts.Schema,
		&ts.Name,
		&ts.SeqScan,
		&ts.SeqTuplesRead,
		&ts.IndexScan,
		&ts.IndexTuplesFetched,
		&ts.TuplesInserted,
		&ts.TuplesUpdated,
		&ts.TuplesDeleted,
		&ts.TuplesHotUpdated,
		&ts.LiveTuples,
		&ts.DeadTuples,
		&ts.ModSinceAnalyze,
		&lastVacuum,
		&lastAutovacuum,
		&lastAnalyze,
		&lastAutoanalyze,
		&ts.VacuumCount,
		&ts.AutovacuumCount,
		&ts.AnalyzeCount,
		&ts.AutoanalyzeCount,
		&ts.HeapBlocksRead,
		&ts.HeapBlocksHit,
		&ts.RelationBytes,
		&ts.IndexesBytes,
		&ts.ToastBytes,
		&ts.TotalBytes,
		&lastSeqScan,
		&lastIdxScan,
		&insSinceVacuum,
		&ts.Extension,
	)
	if err != nil {
		return nil, err
	}
	ts.LastVacuum = timestamptzPtr(lastVacuum)
	ts.LastAutovacuum = timestamptzPtr(lastAutovacuum)
	ts.LastAnalyze = timestamptzPtr(lastAnalyze)
	ts.LastAutoanalyze = timestamptzPtr(lastAutoanalyze)
	if caps.lastSeqScan {
		ts.LastSeqScan = timestamptzPtr(lastSeqScan)
	}
	if caps.lastIdxScan {
		ts.LastIndexScan = timestamptzPtr(lastIdxScan)
	}
	if caps.insSinceVacuum && insSinceVacuum.Valid {
		v := insSinceVacuum.Int64
		ts.InsertsSinceVacuum = &v
	}
	return &ts, nil
}

// StatsSchemas returns the database stats reset time and per-schema table
// statistics summaries.
func StatsSchemas(ctx context.Context, tx pgx.Tx, withoutExtensions bool) (*StatsList, error) {
	var reset pgtype.Timestamptz
	err := tx.QueryRow(ctx, `
SELECT stats_reset
FROM pg_catalog.pg_stat_database
WHERE datname = current_database()`).Scan(&reset)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	out := &StatsList{
		StatsReset: timestamptzPtr(reset),
		Schemas:    []SchemaStatsSummary{},
	}

	rows, err := tx.Query(ctx, `
SELECT n.nspname,
       count(*)::int,
       COALESCE(sum(s.n_live_tup),0)::bigint,
       COALESCE(sum(s.n_dead_tup),0)::bigint,
       COALESCE(sum(pg_catalog.pg_total_relation_size(c.oid)),0)::bigint
FROM pg_catalog.pg_stat_user_tables s
JOIN pg_catalog.pg_class c ON c.oid = s.relid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
  AND (NOT $1::bool OR NOT EXISTS (
        SELECT 1 FROM pg_catalog.pg_depend d
        WHERE d.classid = 'pg_catalog.pg_class'::regclass
          AND d.objid = c.oid AND d.deptype = 'e'))
GROUP BY n.nspname
ORDER BY n.nspname`, withoutExtensions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s SchemaStatsSummary
		if err := rows.Scan(&s.Schema, &s.Tables, &s.LiveTuples, &s.DeadTuples, &s.TotalBytes); err != nil {
			return nil, err
		}
		out.Schemas = append(out.Schemas, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// SchemaStatsFor returns table statistics for every table in a schema.
func SchemaStatsFor(ctx context.Context, tx pgx.Tx, schema string, withoutExtensions bool) (*SchemaStats, error) {
	var exists bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname = $1)`, schema).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}

	caps, err := detectStatsCaps(ctx, tx)
	if err != nil {
		return nil, err
	}

	query := tableStatsSelect(caps) + `
WHERE s.schemaname = $1
  AND (NOT $2::bool OR NOT EXISTS (
        SELECT 1 FROM pg_catalog.pg_depend d
        WHERE d.classid = 'pg_catalog.pg_class'::regclass
          AND d.objid = c.oid AND d.deptype = 'e'))
ORDER BY s.relname`
	rows, err := tx.Query(ctx, query, schema, withoutExtensions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &SchemaStats{
		Schema: schema,
		Tables: []TableStats{},
	}
	for rows.Next() {
		ts, err := scanTableStats(rows, caps)
		if err != nil {
			return nil, err
		}
		out.Tables = append(out.Tables, *ts)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// TableStatsDetailFor returns statistics for one table and all its indexes.
func TableStatsDetailFor(ctx context.Context, tx pgx.Tx, schema, name string) (*TableStatsDetail, error) {
	caps, err := detectStatsCaps(ctx, tx)
	if err != nil {
		return nil, err
	}

	query := tableStatsSelect(caps) + `
WHERE s.schemaname = $1 AND s.relname = $2`
	ts, err := scanTableStats(tx.QueryRow(ctx, query, schema, name), caps)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			var kind string
			relErr := tx.QueryRow(ctx, `
SELECT c.relkind::text
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relname = $2`, schema, name).Scan(&kind)
			if errors.Is(relErr, pgx.ErrNoRows) {
				return nil, ErrNotFound
			}
			if relErr != nil {
				return nil, relErr
			}
			return nil, ErrStatsUnavailable
		}
		return nil, err
	}

	out := &TableStatsDetail{
		TableStats: *ts,
		Indexes:    []IndexStats{},
	}

	rows, err := tx.Query(ctx, `
SELECT i.indexrelname,
       COALESCE(i.idx_scan,0),
       COALESCE(i.idx_tup_read,0),
       COALESCE(i.idx_tup_fetch,0),
       COALESCE(st.idx_blks_read,0),
       COALESCE(st.idx_blks_hit,0),
       pg_catalog.pg_relation_size(i.indexrelid),
       ix.indisunique,
       ix.indisvalid
FROM pg_catalog.pg_stat_user_indexes i
JOIN pg_catalog.pg_index ix ON ix.indexrelid = i.indexrelid
LEFT JOIN pg_catalog.pg_statio_user_indexes st ON st.indexrelid = i.indexrelid
WHERE i.schemaname = $1 AND i.relname = $2
ORDER BY i.indexrelname`, schema, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var idx IndexStats
		if err := rows.Scan(&idx.Name, &idx.IndexScan, &idx.IndexTuplesRead, &idx.IndexTuplesFetched, &idx.BlocksRead, &idx.BlocksHit, &idx.SizeBytes, &idx.Unique, &idx.Valid); err != nil {
			return nil, err
		}
		out.Indexes = append(out.Indexes, idx)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
