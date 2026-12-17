// Package catalog reads structural metadata from PostgreSQL system catalogs.
// It never selects data from user tables and never reads expression-bearing
// columns (defaults, check expressions, view definitions, function bodies,
// comments, enum labels, partition bounds).
package catalog

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ErrNotFound is returned when the requested relation does not exist.
var ErrNotFound = errors.New("relation not found")

// SchemaSummary is one entry of the schema list.
type SchemaSummary struct {
	Name      string `json:"name"`
	Relations int    `json:"relations"`
}

// Relation is a structural reference to a relation.
type Relation struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// Function is a function signature without its body.
type Function struct {
	Name    string `json:"name"`
	Args    string `json:"args"`
	Returns string `json:"returns"`
	Kind    string `json:"kind"`
}

// SchemaDetail lists the objects of one schema.
type SchemaDetail struct {
	Schema    string     `json:"schema"`
	Relations []Relation `json:"relations"`
	Sequences []string   `json:"sequences"`
	EnumTypes []string   `json:"enum_types"`
	Functions []Function `json:"functions"`
}

// Column is a table/view column.
type Column struct {
	attnum  int16
	Name    string `json:"name"`
	Type    string `json:"type"`
	NotNull bool   `json:"not_null"`
}

// Index is a structural index description.
type Index struct {
	Name          string   `json:"name"`
	Method        string   `json:"method"`
	Unique        bool     `json:"unique"`
	Columns       []string `json:"columns"`
	Include       []string `json:"include,omitempty"`
	HasExpression bool     `json:"has_expression,omitempty"`
}

// Constraint is a structural constraint description.
type Constraint struct {
	Name             string   `json:"name"`
	Type             string   `json:"type"`
	Columns          []string `json:"columns"`
	References       string   `json:"references,omitempty"`
	ReferenceColumns []string `json:"reference_columns,omitempty"`
}

// TableDetail is the full structural description of one relation.
type TableDetail struct {
	Schema        string       `json:"schema"`
	Name          string       `json:"name"`
	Kind          string       `json:"relation_kind"`
	Columns       []Column     `json:"columns"`
	Indexes       []Index      `json:"indexes"`
	Constraints   []Constraint `json:"constraints"`
	BaseRelations []Relation   `json:"base_relations,omitempty"`
	Triggers      []string     `json:"triggers"`
}

var relKindNames = map[byte]string{
	'r': "table",
	'p': "partitioned_table",
	'v': "view",
	'm': "materialized_view",
	'f': "foreign_table",
	'S': "sequence",
}

func kindName(k byte) string {
	if n, ok := relKindNames[k]; ok {
		return n
	}
	return "relation"
}

// ListSchemas returns non-system schemas with their relation counts.
func ListSchemas(ctx context.Context, tx pgx.Tx) ([]SchemaSummary, error) {
	const q = `
SELECT n.nspname,
       (SELECT count(*) FROM pg_catalog.pg_class c
         WHERE c.relnamespace = n.oid AND c.relkind IN ('r','p','v','m','f'))::int
FROM pg_catalog.pg_namespace n
WHERE n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
ORDER BY n.nspname`
	rows, err := tx.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SchemaSummary{}
	for rows.Next() {
		var s SchemaSummary
		if err := rows.Scan(&s.Name, &s.Relations); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SchemaObjects returns the structural objects of a schema.
func SchemaObjects(ctx context.Context, tx pgx.Tx, schema string) (*SchemaDetail, error) {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname = $1)`, schema).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	d := &SchemaDetail{
		Schema:    schema,
		Relations: []Relation{},
		Sequences: []string{},
		EnumTypes: []string{},
		Functions: []Function{},
	}

	rows, err := tx.Query(ctx, `
SELECT c.relname, c.relkind::text
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relkind IN ('r','p','v','m','f')
ORDER BY c.relname`, schema)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			rows.Close()
			return nil, err
		}
		rel := Relation{Name: name}
		if len(kind) > 0 {
			rel.Kind = kindName(kind[0])
		}
		d.Relations = append(d.Relations, rel)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rows, err = tx.Query(ctx, `
SELECT c.relname
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relkind = 'S'
ORDER BY c.relname`, schema)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		d.Sequences = append(d.Sequences, name)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rows, err = tx.Query(ctx, `
SELECT t.typname
FROM pg_catalog.pg_type t
JOIN pg_catalog.pg_namespace n ON n.oid = t.typnamespace
WHERE n.nspname = $1 AND t.typtype = 'e'
ORDER BY t.typname`, schema)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		d.EnumTypes = append(d.EnumTypes, name)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rows, err = tx.Query(ctx, `
SELECT p.proname,
       pg_catalog.oidvectortypes(p.proargtypes),
       CASE WHEN p.proretset THEN 'setof ' ELSE '' END || pg_catalog.format_type(p.prorettype, NULL),
       p.prokind::text
FROM pg_catalog.pg_proc p
JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = $1 AND p.prokind IN ('f','p')
ORDER BY p.proname, 2`, schema)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name, args, rets, kind string
		if err := rows.Scan(&name, &args, &rets, &kind); err != nil {
			rows.Close()
			return nil, err
		}
		f := Function{Name: name, Args: args, Returns: rets}
		switch kind {
		case "p":
			f.Kind = "procedure"
		default:
			f.Kind = "function"
		}
		d.Functions = append(d.Functions, f)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	return d, nil
}

// Table returns the structural description of schema.name.
func Table(ctx context.Context, tx pgx.Tx, schema, name string) (*TableDetail, error) {
	var oid uint32
	var kind string
	err := tx.QueryRow(ctx, `
SELECT c.oid, c.relkind::text
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relname = $2 AND c.relkind IN ('r','p','v','m','f')`, schema, name).Scan(&oid, &kind)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	d := &TableDetail{
		Schema:      schema,
		Name:        name,
		Kind:        kindName(kind[0]),
		Columns:     []Column{},
		Indexes:     []Index{},
		Constraints: []Constraint{},
		Triggers:    []string{},
	}

	// Columns.
	rows, err := tx.Query(ctx, `
SELECT a.attnum, a.attname, pg_catalog.format_type(a.atttypid, a.atttypmod), a.attnotnull
FROM pg_catalog.pg_attribute a
WHERE a.attrelid = $1 AND a.attnum > 0 AND NOT a.attisdropped
ORDER BY a.attnum`, oid)
	if err != nil {
		return nil, err
	}
	attnames := map[int16]string{}
	for rows.Next() {
		var col Column
		if err := rows.Scan(&col.attnum, &col.Name, &col.Type, &col.NotNull); err != nil {
			rows.Close()
			return nil, err
		}
		attnames[col.attnum] = col.Name
		d.Columns = append(d.Columns, col)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	colsFromAttnums := func(nums []int16) []string {
		out := make([]string, 0, len(nums))
		for _, n := range nums {
			if name, ok := attnames[n]; ok {
				out = append(out, name)
			} else {
				out = append(out, "?")
			}
		}
		return out
	}

	// Indexes. indkey is an int2vector rendered as space-separated attnums;
	// 0 marks an expression (never shown). Columns beyond indnkeyatts are
	// INCLUDE columns.
	rows, err = tx.Query(ctx, `
SELECT ic.relname, am.amname, i.indisunique, i.indnkeyatts, i.indkey::text
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_class ic ON ic.oid = i.indexrelid
JOIN pg_catalog.pg_am am ON am.oid = ic.relam
WHERE i.indrelid = $1
ORDER BY ic.relname`, oid)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var idx Index
		var nkey int16
		var indkey string
		if err := rows.Scan(&idx.Name, &idx.Method, &idx.Unique, &nkey, &indkey); err != nil {
			rows.Close()
			return nil, err
		}
		idx.Columns = []string{}
		for i, f := range strings.Fields(indkey) {
			num, convErr := strconv.Atoi(f)
			if convErr != nil {
				rows.Close()
				return nil, convErr
			}
			isKey := i < int(nkey)
			var colName string
			if num == 0 {
				if isKey {
					idx.HasExpression = true
				}
				continue
			}
			colName = attnames[int16(num)]
			if colName == "" {
				colName = "?"
			}
			if isKey {
				idx.Columns = append(idx.Columns, colName)
			} else {
				idx.Include = append(idx.Include, colName)
			}
		}
		d.Indexes = append(d.Indexes, idx)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	// Constraints: type, columns and FK target only; no expression text.
	rows, err = tx.Query(ctx, `
SELECT con.conname, con.contype::text,
       COALESCE(con.conkey, '{}'::smallint[]),
       COALESCE(con.confkey, '{}'::smallint[]),
       con.confrelid
FROM pg_catalog.pg_constraint con
WHERE con.conrelid = $1 AND con.contype <> 'n'
ORDER BY con.conname`, oid)
	if err != nil {
		return nil, err
	}
	type rawConstraint struct {
		c         Constraint
		conkey    []int16
		confkey   []int16
		confrelid uint32
	}
	var raws []rawConstraint
	for rows.Next() {
		var rc rawConstraint
		var ctype string
		if err := rows.Scan(&rc.c.Name, &ctype, &rc.conkey, &rc.confkey, &rc.confrelid); err != nil {
			rows.Close()
			return nil, err
		}
		rc.c.Type = constraintType(ctype)
		raws = append(raws, rc)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	for _, rc := range raws {
		rc.c.Columns = colsFromAttnums(rc.conkey)
		if rc.confrelid != 0 {
			var refSchema, refName string
			err := tx.QueryRow(ctx, `
SELECT n.nspname, c.relname
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE c.oid = $1`, rc.confrelid).Scan(&refSchema, &refName)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
			if err == nil {
				rc.c.References = refSchema + "." + refName
				rc.c.ReferenceColumns = []string{}
				frows, ferr := tx.Query(ctx, `
SELECT a.attnum, a.attname
FROM pg_catalog.pg_attribute a
WHERE a.attrelid = $1 AND a.attnum > 0 AND NOT a.attisdropped`, rc.confrelid)
				if ferr != nil {
					return nil, ferr
				}
				refNames := map[int16]string{}
				for frows.Next() {
					var num int16
					var aname string
					if scanErr := frows.Scan(&num, &aname); scanErr != nil {
						frows.Close()
						return nil, scanErr
					}
					refNames[num] = aname
				}
				if ferr := frows.Err(); ferr != nil {
					frows.Close()
					return nil, ferr
				}
				frows.Close()
				for _, num := range rc.confkey {
					if aname, ok := refNames[num]; ok {
						rc.c.ReferenceColumns = append(rc.c.ReferenceColumns, aname)
					} else {
						rc.c.ReferenceColumns = append(rc.c.ReferenceColumns, "?")
					}
				}
			}
		}
		d.Constraints = append(d.Constraints, rc.c)
	}

	// Base relations for views and materialized views.
	if kind == "v" || kind == "m" {
		rows, err = tx.Query(ctx, `
SELECT DISTINCT cn.nspname, c.relname, c.relkind::text
FROM pg_catalog.pg_rewrite r
JOIN pg_catalog.pg_depend d
  ON d.classid = 'pg_catalog.pg_rewrite'::regclass AND d.objid = r.oid
 AND d.refclassid = 'pg_catalog.pg_class'::regclass
JOIN pg_catalog.pg_class c ON c.oid = d.refobjid
JOIN pg_catalog.pg_namespace cn ON cn.oid = c.relnamespace
WHERE r.ev_class = $1 AND c.oid <> $1 AND c.relkind IN ('r','p','v','m','f')
ORDER BY 1, 2`, oid)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var s, n, k string
			if err := rows.Scan(&s, &n, &k); err != nil {
				rows.Close()
				return nil, err
			}
			rel := Relation{Name: n}
			if len(k) > 0 {
				rel.Kind = kindName(k[0])
			}
			rel.Name = s + "." + n
			d.BaseRelations = append(d.BaseRelations, rel)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	// Trigger names only.
	rows, err = tx.Query(ctx, `
SELECT tgname FROM pg_catalog.pg_trigger
WHERE tgrelid = $1 AND NOT tgisinternal
ORDER BY tgname`, oid)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var tname string
		if err := rows.Scan(&tname); err != nil {
			rows.Close()
			return nil, err
		}
		d.Triggers = append(d.Triggers, tname)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	return d, nil
}

func constraintType(c string) string {
	switch c {
	case "p":
		return "primary_key"
	case "u":
		return "unique"
	case "f":
		return "foreign_key"
	case "c":
		return "check"
	case "x":
		return "exclusion"
	case "n":
		return "not_null"
	default:
		return "constraint"
	}
}
