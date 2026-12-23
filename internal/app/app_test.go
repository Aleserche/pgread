package app

import (
	"bytes"
	"flag"
	"strings"
	"testing"
	"time"

	"github.com/Aleserche/pgread/internal/catalog"
)

func TestSafe(t *testing.T) {
	if got := safe("plain_name"); got != "plain_name" {
		t.Errorf("safe(plain) = %q", got)
	}
	got := safe("a\x1b[31mb\x07\nc\x7f")
	if got != "a?[31mb??c?" {
		t.Errorf("safe(control) = %q", got)
	}
	if strings.ContainsRune(safe("x\x1b[2Jy"), '\x1b') {
		t.Errorf("ESC survived")
	}
}

func TestPeekFormat(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--format", "json"}, "json"},
		{[]string{"--format=json"}, "json"},
		{[]string{"--format", "human"}, "human"},
		{[]string{}, "human"},
		{[]string{"--format", "xml"}, "human"},
		{[]string{"--", "--format", "json"}, "human"},
	}
	for _, c := range cases {
		if got := peekFormat(c.args); got != c.want {
			t.Errorf("peekFormat(%v) = %q, want %q", c.args, got, c.want)
		}
	}
}

func TestParseInterspersed(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	fs.SetOutput(new(bytes.Buffer))
	host := fs.String("host", "", "")
	analyze := fs.Bool("analyze", false, "")
	format := fs.String("format", "human", "")
	pos, err := parseInterspersed(fs, []string{"app.customers", "--host", "h", "extra", "--format=json", "--analyze"})
	if err != nil {
		t.Fatal(err)
	}
	if *host != "h" || !*analyze || *format != "json" {
		t.Errorf("flags: host=%q analyze=%v format=%q", *host, *analyze, *format)
	}
	if len(pos) != 2 || pos[0] != "app.customers" || pos[1] != "extra" {
		t.Errorf("pos: %v", pos)
	}
}

func TestSplitTarget(t *testing.T) {
	s, tb, isTable := splitTarget("app")
	if isTable || s != "app" {
		t.Errorf("app: %q %q %v", s, tb, isTable)
	}
	s, tb, isTable = splitTarget("app.customers.old")
	if !isTable || s != "app" || tb != "customers.old" {
		t.Errorf("app.customers.old: %q %q %v", s, tb, isTable)
	}
}

func TestReadQuery(t *testing.T) {
	q, e := readQuery("", strings.NewReader("SELECT 1"))
	if e != nil || q != "SELECT 1" {
		t.Errorf("got %q, %v", q, e)
	}
	_, e = readQuery("", strings.NewReader(" \n\t "))
	if e == nil || e.Name != "empty_query" || e.Code != "input" {
		t.Errorf("empty: %v", e)
	}
	_, e = readQuery("", bytes.NewReader(bytes.Repeat([]byte("#"), maxQueryBytes+1)))
	if e == nil || e.Name != "query_too_large" {
		t.Errorf("too large: %v", e)
	}
	_, e = readQuery("/nonexistent/path/query.sql", strings.NewReader(""))
	if e == nil || e.Name != "query_file_unreadable" {
		t.Errorf("missing file: %v", e)
	}
}

func TestKVQuote(t *testing.T) {
	if got := kvQuote(`a b'c\d`); got != `'a b\'c\\d'` {
		t.Errorf("kvQuote = %s", got)
	}
}

func TestEffectiveVersion(t *testing.T) {
	old := BuildVersion
	t.Cleanup(func() { BuildVersion = old })

	BuildVersion = "0.1.0"
	if got := effectiveVersion(); got != "0.1.0" {
		t.Errorf("version = %q, want 0.1.0", got)
	}
	BuildVersion = "v1.2.3"
	if got := effectiveVersion(); got != "1.2.3" {
		t.Errorf("version = %q, want 1.2.3", got)
	}
}

func TestParseTargetArgs(t *testing.T) {
	cases := []struct {
		pos     []string
		schema  string
		table   string
		isTable bool
		errName string
	}{
		{nil, "", "", false, ""},
		{[]string{"app"}, "app", "", false, ""},
		{[]string{"app.customers"}, "app", "customers", true, ""},
		{[]string{"dot.schema", "t1"}, "dot.schema", "t1", true, ""},
		{[]string{"dot.schema", ""}, "", "", false, "invalid_target"},
		{[]string{".foo"}, "", "", false, "invalid_target"},
		{[]string{"a", "b", "c"}, "", "", false, "too_many_arguments"},
	}
	for _, c := range cases {
		schema, table, isTable, e := parseTargetArgs(c.pos)
		if c.errName != "" {
			if e == nil || e.Name != c.errName || e.Code != "usage" {
				t.Errorf("parseTargetArgs(%v) err = %v, want usage/%s", c.pos, e, c.errName)
			}
			continue
		}
		if e != nil {
			t.Errorf("parseTargetArgs(%v): unexpected error %v", c.pos, e)
			continue
		}
		if schema != c.schema || table != c.table || isTable != c.isTable {
			t.Errorf("parseTargetArgs(%v) = (%q, %q, %v), want (%q, %q, %v)",
				c.pos, schema, table, isTable, c.schema, c.table, c.isTable)
		}
	}
}

func TestTimeoutValidationMinimum(t *testing.T) {
	for _, c := range []struct {
		flag string
		set  func(*connFlags)
		name string
	}{
		{"timeout", func(c *connFlags) { c.timeout = 500 * time.Microsecond }, "invalid_timeout"},
		{"lock-timeout", func(c *connFlags) { c.lockTimeout = time.Microsecond }, "invalid_lock_timeout"},
	} {
		cf := newConnFlags()
		cf.set[c.flag] = true
		c.set(cf)
		if _, e := resolveConn(cf); e == nil || e.Name != c.name || e.Code != "usage" {
			t.Errorf("%s: got %v, want usage/%s", c.flag, e, c.name)
		}
	}
}

func TestFilterSchemaDetail(t *testing.T) {
	d := &catalog.SchemaDetail{
		Schema:    "s",
		Relations: []catalog.Relation{{Name: "t"}, {Name: "ext_t", Extension: true}},
		Sequences: []catalog.Sequence{{Name: "seq"}, {Name: "ext_seq", Extension: true}},
		EnumTypes: []catalog.EnumType{{Name: "e"}, {Name: "ext_e", Extension: true}},
		Functions: []catalog.Function{{Name: "f"}, {Name: "ext_f", Extension: true}},
	}
	filterSchemaDetail(d)
	if len(d.Relations) != 1 || d.Relations[0].Name != "t" {
		t.Errorf("relations = %+v", d.Relations)
	}
	if len(d.Sequences) != 1 || d.Sequences[0].Name != "seq" {
		t.Errorf("sequences = %+v", d.Sequences)
	}
	if len(d.EnumTypes) != 1 || d.EnumTypes[0].Name != "e" {
		t.Errorf("enum types = %+v", d.EnumTypes)
	}
	if len(d.Functions) != 1 || d.Functions[0].Name != "f" {
		t.Errorf("functions = %+v", d.Functions)
	}
}

func TestFormatBytes(t *testing.T) {
	for in, want := range map[int64]string{
		0:       "0 B",
		1023:    "1023 B",
		1024:    "1.0 KiB",
		1536:    "1.5 KiB",
		1 << 20: "1.0 MiB",
	} {
		if got := formatBytes(in); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", in, got, want)
		}
	}
}
