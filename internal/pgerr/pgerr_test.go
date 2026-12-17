package pgerr

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestLineCol(t *testing.T) {
	q := "SELECT 1\nFROM t\nWHERE x = 'é'"
	cases := []struct {
		pos       int
		line, col int
		ok        bool
	}{
		{1, 1, 1, true},
		{10, 2, 1, true},
		{17, 3, 1, true},
		{28, 3, 12, true}, // the two-byte rune 'é' counts as one column
		{29, 3, 13, true},
		{0, 0, 0, false},
		{30, 3, 14, true}, // position at end of input
		{31, 0, 0, false},
		{100, 0, 0, false},
	}
	for _, c := range cases {
		line, col, ok := lineCol(q, c.pos)
		if ok != c.ok || line != c.line || col != c.col {
			t.Errorf("lineCol(%d) = %d,%d,%v; want %d,%d,%v", c.pos, line, col, ok, c.line, c.col, c.ok)
		}
	}
}

func TestFromDBPgError(t *testing.T) {
	err := &pgconn.PgError{Code: "42601", Message: "syntax error at or near \"CANARY_SECRET\"", Position: 40, Detail: "CANARY_DETAIL"}
	e := FromDBAt(err, "SELECT *\nFROM nope WHERE", 22)
	if e.Code != "42601" || e.Name != "syntax_error" {
		t.Fatalf("unexpected: %+v", e)
	}
	if e.Line != 2 || e.Column != 9 {
		t.Errorf("position: line=%d col=%d", e.Line, e.Column)
	}
	raw, _ := json.Marshal(e)
	if string(raw) == "" || containsAny(string(raw), "CANARY") {
		t.Errorf("server text leaked: %s", raw)
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
	}
	return false
}

func TestFromDBUnknownCode(t *testing.T) {
	e := FromDB(&pgconn.PgError{Code: "P0001", Message: "CANARY"}, "")
	if e.Code != "P0001" || e.Name != "sqlstate" {
		t.Errorf("unexpected: %+v", e)
	}
	raw, _ := json.Marshal(e)
	if containsAny(string(raw), "CANARY") {
		t.Errorf("leaked: %s", raw)
	}
}

func TestTransportClassification(t *testing.T) {
	cases := []struct {
		err  error
		name string
	}{
		{context.DeadlineExceeded, "connection_timeout"},
		{&tls.CertificateVerificationError{Err: errors.New("CANARY_CERT")}, "tls_verification_failed"},
		{x509.UnknownAuthorityError{}, "tls_verification_failed"},
		{syscall.ECONNREFUSED, "connection_refused"},
		{errors.New("dial tcp 10.0.0.5:5432: CANARY_RAW"), "connection_failed"},
	}
	for _, c := range cases {
		e := FromDB(c.err, "")
		if e.Name != c.name {
			t.Errorf("%v: got %s want %s", c.err, e.Name, c.name)
		}
		if e.Code != "connection" {
			t.Errorf("code: %s", e.Code)
		}
		raw, _ := json.Marshal(e)
		if containsAny(string(raw), "CANARY", "10.0.0.5") {
			t.Errorf("transport details leaked: %s", raw)
		}
	}
}

func TestErrorString(t *testing.T) {
	e := &Error{Code: "42P01", Name: "undefined_table"}
	if got := e.Error(); got != "undefined_table (42P01)" {
		t.Errorf("got %q", got)
	}
	e = &Error{Code: "42601", Name: "syntax_error", Line: 2, Column: 5}
	if got := e.Error(); got != "syntax_error (42601) at line 2, column 5" {
		t.Errorf("got %q", got)
	}
	e = Config("bad", "bad config")
	if got := e.Error(); got != "bad config (config: bad)" {
		t.Errorf("got %q", got)
	}
}
