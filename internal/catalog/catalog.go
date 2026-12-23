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
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Extension bool   `json:"extension,omitempty"`
}

// Function is a function signature without its body.
type Function struct {
	Name      string `json:"name"`
	Args      string `json:"args"`
	Returns   string `json:"returns"`
	Kind      string `json:"kind"`
	Extension bool   `json:"extension,omitempty"`
}

// Sequence is a structural reference to a sequence.
type Sequence struct {
	Name      string `json:"name"`
	Extension bool   `json:"extension,omitempty"`
}

// EnumType is a structural reference to an enum type.
type EnumType struct {
	Name      string `json:"name"`
	Extension bool   `json:"extension,omitempty"`
}

// SchemaDetail lists the objects of one schema.
type SchemaDetail struct {
	Schema    string     `json:"schema"`
	Relations []Relation `json:"relations"`
	Sequences []Sequence `json:"sequences"`
	EnumTypes []EnumType `json:"enum_types"`
	Functions []Function `json:"functions"`
}

// Column is a table/view column.
type Column struct {
	attnum    int16
	Name      string `json:"name"`
	Type      string `json:"type"`
	NotNull   bool   `json:"not_null"`
	Identity  string `json:"identity,omitempty"`
	Generated string `json:"generated,omitempty"`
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
	Validated        bool     `json:"validated"`
	Deferrable       bool     `json:"deferrable,omitempty"`
}

// Trigger is a structural trigger description.
type Trigger struct {
	Name     string   `json:"name"`
	Timing   string   `json:"timing"`             // before | after | instead_of
	Events   []string `json:"events"`             // subset of insert, delete, update, truncate in that order
	Level    string   `json:"level"`              // row | statement
	Enabled  string   `json:"enabled"`            // origin | disabled | replica | always
	Function string   `json:"function,omitempty"` // schema-qualified trigger function identifier
}

// TableDetail is the full structural description of one relation.
type TableDetail struct {
	Schema           string       `json:"schema"`
	Name             string       `json:"name"`
	Kind             string       `json:"relation_kind"`
	Columns          []Column     `json:"columns"`
	Indexes          []Index      `json:"indexes"`
	Constraints      []Constraint `json:"constraints"`
	BaseRelations    []Relation   `json:"base_relations,omitempty"`
	Triggers         []Trigger    `json:"triggers"`
	Extension        bool         `json:"extension,omitempty"`
	RowSecurity      bool         `json:"row_security,omitempty"`
	ForceRowSecurity bool         `json:"force_row_security,omitempty"`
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
		Sequences: []Sequence{},
		EnumTypes: []EnumType{},
		Functions: []Function{},
	}

	rows, err := tx.Query(ctx, `
SELECT c.relname, c.relkind::text,
       EXISTS (SELECT 1 FROM pg_catalog.pg_depend d
                WHERE d.classid = 'pg_catalog.pg_class'::regclass
                  AND d.objid = c.oid AND d.deptype = 'e')
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relkind IN ('r','p','v','m','f')
ORDER BY c.relname`, schema)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name, kind string
		var ext bool
		if err := rows.Scan(&name, &kind, &ext); err != nil {
			rows.Close()
			return nil, err
		}
		rel := Relation{Name: name, Extension: ext}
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
SELECT c.relname,
       EXISTS (SELECT 1 FROM pg_catalog.pg_depend d
                WHERE d.classid = 'pg_catalog.pg_class'::regclass
                  AND d.objid = c.oid AND d.deptype = 'e')
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relkind = 'S'
ORDER BY c.relname`, schema)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var seq Sequence
		if err := rows.Scan(&seq.Name, &seq.Extension); err != nil {
			rows.Close()
			return nil, err
		}
		d.Sequences = append(d.Sequences, seq)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rows, err = tx.Query(ctx, `
SELECT t.typname,
       EXISTS (SELECT 1 FROM pg_catalog.pg_depend d
                WHERE d.classid = 'pg_catalog.pg_type'::regclass
                  AND d.objid = t.oid AND d.deptype = 'e')
FROM pg_catalog.pg_type t
JOIN pg_catalog.pg_namespace n ON n.oid = t.typnamespace
WHERE n.nspname = $1 AND t.typtype = 'e'
ORDER BY t.typname`, schema)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var et EnumType
		if err := rows.Scan(&et.Name, &et.Extension); err != nil {
			rows.Close()
			return nil, err
		}
		d.EnumTypes = append(d.EnumTypes, et)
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
       p.prokind::text,
       EXISTS (SELECT 1 FROM pg_catalog.pg_depend d
                WHERE d.classid = 'pg_catalog.pg_proc'::regclass
                  AND d.objid = p.oid AND d.deptype = 'e')
FROM pg_catalog.pg_proc p
JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = $1 AND p.prokind IN ('f','p','a','w')
ORDER BY p.proname, 2`, schema)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name, args, rets, kind string
		var ext bool
		if err := rows.Scan(&name, &args, &rets, &kind, &ext); err != nil {
			rows.Close()
			return nil, err
		}
		f := Function{Name: name, Args: args, Returns: rets, Extension: ext}
		switch kind {
		case "p":
			f.Kind = "procedure"
		case "a":
			f.Kind = "aggregate"
		case "w":
			f.Kind = "window"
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
	var rowSecurity, forceRowSecurity, extension bool
	err := tx.QueryRow(ctx, `
SELECT c.oid, c.relkind::text, c.relrowsecurity, c.relforcerowsecurity,
       EXISTS (SELECT 1 FROM pg_catalog.pg_depend d
                WHERE d.classid = 'pg_catalog.pg_class'::regclass
                  AND d.objid = c.oid AND d.deptype = 'e')
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relname = $2 AND c.relkind IN ('r','p','v','m','f')`, schema, name).Scan(&oid, &kind, &rowSecurity, &forceRowSecurity, &extension)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	d := &TableDetail{
		Schema:           schema,
		Name:             name,
		Kind:             kindName(kind[0]),
		Columns:          []Column{},
		Indexes:          []Index{},
		Constraints:      []Constraint{},
		Triggers:         []Trigger{},
		Extension:        extension,
		RowSecurity:      rowSecurity,
		ForceRowSecurity: forceRowSecurity,
	}

	// Columns.
	rows, err := tx.Query(ctx, `
SELECT a.attnum, a.attname, pg_catalog.format_type(a.atttypid, a.atttypmod), a.attnotnull,
       a.attidentity::text, a.attgenerated::text
FROM pg_catalog.pg_attribute a
WHERE a.attrelid = $1 AND a.attnum > 0 AND NOT a.attisdropped
ORDER BY a.attnum`, oid)
	if err != nil {
		return nil, err
	}
	attnames := map[int16]string{}
	for rows.Next() {
		var col Column
		var identity, generated string
		if err := rows.Scan(&col.attnum, &col.Name, &col.Type, &col.NotNull, &identity, &generated); err != nil {
			rows.Close()
			return nil, err
		}
		switch identity {
		case "a":
			col.Identity = "always"
		case "d":
			col.Identity = "by_default"
		}
		switch generated {
		case "s":
			col.Generated = "stored"
		case "v":
			col.Generated = "virtual"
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
       con.confrelid,
       con.convalidated,
       con.condeferrable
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
		if err := rows.Scan(&rc.c.Name, &ctype, &rc.conkey, &rc.confkey, &rc.confrelid, &rc.c.Validated, &rc.c.Deferrable); err != nil {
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

	// Batched FK target lookups.
	var refOIDs []uint32
	seenRef := map[uint32]bool{}
	for _, rc := range raws {
		if rc.confrelid != 0 && !seenRef[rc.confrelid] {
			seenRef[rc.confrelid] = true
			refOIDs = append(refOIDs, rc.confrelid)
		}
	}
	type refRelation struct {
		Schema string
		Name   string
	}
	refRels := map[uint32]refRelation{}
	refAttrs := map[uint32]map[int16]string{}
	if len(refOIDs) > 0 {
		rows, err = tx.Query(ctx, `
SELECT c.oid, n.nspname, c.relname
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE c.oid = ANY($1::oid[])`, refOIDs)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var refOID uint32
			var rel refRelation
			if err := rows.Scan(&refOID, &rel.Schema, &rel.Name); err != nil {
				rows.Close()
				return nil, err
			}
			refRels[refOID] = rel
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()

		rows, err = tx.Query(ctx, `
SELECT a.attrelid, a.attnum, a.attname
FROM pg_catalog.pg_attribute a
WHERE a.attrelid = ANY($1::oid[]) AND a.attnum > 0 AND NOT a.attisdropped`, refOIDs)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var relOID uint32
			var num int16
			var aname string
			if err := rows.Scan(&relOID, &num, &aname); err != nil {
				rows.Close()
				return nil, err
			}
			if refAttrs[relOID] == nil {
				refAttrs[relOID] = map[int16]string{}
			}
			refAttrs[relOID][num] = aname
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	for _, rc := range raws {
		rc.c.Columns = colsFromAttnums(rc.conkey)
		if rc.confrelid != 0 {
			if rel, ok := refRels[rc.confrelid]; ok {
				rc.c.References = rel.Schema + "." + rel.Name
				rc.c.ReferenceColumns = []string{}
				refNames := refAttrs[rc.confrelid]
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

	// Triggers: structural metadata only.
	rows, err = tx.Query(ctx, `
SELECT t.tgname, t.tgtype, t.tgenabled::text, n.nspname, p.proname
FROM pg_catalog.pg_trigger t
JOIN pg_catalog.pg_proc p ON p.oid = t.tgfoid
JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
WHERE t.tgrelid = $1 AND NOT t.tgisinternal
ORDER BY t.tgname`, oid)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var tname, tgenabled, nspname, proname string
		var tgtype int16
		if err := rows.Scan(&tname, &tgtype, &tgenabled, &nspname, &proname); err != nil {
			rows.Close()
			return nil, err
		}
		tr := Trigger{
			Name:     tname,
			Events:   []string{},
			Function: nspname + "." + proname,
		}
		switch {
		case tgtype&(1<<6) != 0:
			tr.Timing = "instead_of"
		case tgtype&(1<<1) != 0:
			tr.Timing = "before"
		default:
			tr.Timing = "after"
		}
		if tgtype&1 != 0 {
			tr.Level = "row"
		} else {
			tr.Level = "statement"
		}
		if tgtype&(1<<2) != 0 {
			tr.Events = append(tr.Events, "insert")
		}
		if tgtype&(1<<3) != 0 {
			tr.Events = append(tr.Events, "delete")
		}
		if tgtype&(1<<4) != 0 {
			tr.Events = append(tr.Events, "update")
		}
		if tgtype&(1<<5) != 0 {
			tr.Events = append(tr.Events, "truncate")
		}
		switch tgenabled {
		case "O":
			tr.Enabled = "origin"
		case "D":
			tr.Enabled = "disabled"
		case "R":
			tr.Enabled = "replica"
		case "A":
			tr.Enabled = "always"
		default:
			tr.Enabled = "unknown"
		}
		d.Triggers = append(d.Triggers, tr)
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
