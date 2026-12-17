// Package pgerr defines the only error type that ever reaches user-facing
// output. It is deliberately incapable of carrying server messages, query
// text, literals, connection strings or credentials: only a SQLSTATE-style
// code, a static symbolic name, an optional source position and a static,
// human-authored message.
package pgerr

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Error is the sanitized error representation. All fields are safe to print.
type Error struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	Message string `json:"message,omitempty"` // static text authored by pgread only
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
}

func (e *Error) Error() string {
	var b strings.Builder
	if e.Message != "" {
		b.WriteString(e.Message)
		fmt.Fprintf(&b, " (%s: %s)", e.Code, e.Name)
	} else {
		fmt.Fprintf(&b, "%s (%s)", e.Name, e.Code)
	}
	if e.Line > 0 {
		fmt.Fprintf(&b, " at line %d, column %d", e.Line, e.Column)
	}
	return b.String()
}

// Local builds an error whose message is a static string authored by pgread.
// Never pass user-controlled or server-controlled text here.
func Local(code, name, message string) *Error {
	return &Error{Code: code, Name: name, Message: message}
}

// Config returns a configuration error.
func Config(name, message string) *Error { return Local("config", name, message) }

// Input returns an input error.
func Input(name, message string) *Error { return Local("input", name, message) }

// Usage returns a usage error.
func Usage(name, message string) *Error { return Local("usage", name, message) }

// sqlstateNames maps frequent SQLSTATE codes to symbolic names. Unknown codes
// are reported as "sqlstate" with the code itself preserved.
var sqlstateNames = map[string]string{
	"08000": "connection_exception",
	"08003": "connection_does_not_exist",
	"08006": "connection_failure",
	"08P01": "protocol_violation",
	"22012": "division_by_zero",
	"22023": "invalid_parameter_value",
	"22P02": "invalid_text_representation",
	"25006": "read_only_sql_transaction",
	"28000": "invalid_authorization_specification",
	"28P01": "invalid_password",
	"3D000": "invalid_catalog_name",
	"3F000": "invalid_schema_name",
	"40001": "serialization_failure",
	"42501": "insufficient_privilege",
	"42601": "syntax_error",
	"42703": "undefined_column",
	"42704": "undefined_object",
	"42883": "undefined_function",
	"42P01": "undefined_table",
	"42P07": "duplicate_table",
	"42P18": "indeterminate_datatype",
	"53300": "too_many_connections",
	"55P03": "lock_not_available",
	"57014": "query_canceled",
	"57P01": "admin_shutdown",
	"57P03": "cannot_connect_now",
}

func nameForCode(code string) string {
	if n, ok := sqlstateNames[code]; ok {
		return n
	}
	return "sqlstate"
}

// FromDB converts any error returned by pgx into a sanitized *Error.
// query, when non-empty, is used only to translate a server-reported character
// position into line/column numbers; the query text itself is never copied
// into the result.
func FromDB(err error, query string) *Error { return FromDBAt(err, query, 0) }

// FromDBAt is FromDB for a query that was sent with a static prefix of
// offsetRunes characters (e.g. "EXPLAIN (FORMAT JSON) "); PostgreSQL reports
// error positions relative to the complete statement text.
func FromDBAt(err error, query string, offsetRunes int) *Error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		e := &Error{Code: pgErr.Code, Name: nameForCode(pgErr.Code)}
		pos := int(pgErr.Position) - offsetRunes
		if pos > 0 && query != "" {
			if line, col, ok := lineCol(query, pos); ok {
				e.Line, e.Column = line, col
			}
		}
		return e
	}
	return classifyTransport(err)
}

// classifyTransport maps connection-level failures to static categories
// without ever including addresses, hostnames, certificate subjects or raw
// Go error strings.
func classifyTransport(err error) *Error {
	mk := func(name, message string) *Error {
		return &Error{Code: "connection", Name: name, Message: message}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return mk("connection_timeout", "connection timed out")
	case errors.Is(err, context.Canceled):
		return mk("connection_canceled", "operation canceled")
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return mk("dns_error", "could not resolve host")
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return mk("connection_timeout", "connection timed out")
	}
	var certVerifyErr *tls.CertificateVerificationError
	if errors.As(err, &certVerifyErr) {
		return mk("tls_verification_failed", "server certificate verification failed")
	}
	var unknownAuthority x509.UnknownAuthorityError
	var hostnameErr x509.HostnameError
	var certInvalid x509.CertificateInvalidError
	if errors.As(err, &unknownAuthority) || errors.As(err, &hostnameErr) || errors.As(err, &certInvalid) {
		return mk("tls_verification_failed", "server certificate verification failed")
	}
	var recordErr tls.RecordHeaderError
	if errors.As(err, &recordErr) {
		return mk("tls_error", "TLS handshake failed")
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return mk("connection_refused", "connection refused")
	}
	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		return mk("connection_reset", "connection reset")
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return mk("connection_failed", "could not connect")
	}
	msg := err.Error()
	for _, marker := range []string{"tls:", "x509:", "certificate"} {
		if strings.Contains(msg, marker) {
			return mk("tls_error", "TLS error")
		}
	}
	// Remaining cases are usually protocol-level failures during startup
	// (authentication rejected, server too old, etc.).
	return mk("connection_failed", "connection failed")
}

// lineCol converts a 1-based character offset (as reported in PgError.Position)
// into 1-based line and column numbers. Columns count characters, not bytes.
func lineCol(query string, pos int) (line, col int, ok bool) {
	if pos <= 0 {
		return 0, 0, false
	}
	line, col = 1, 0
	n := 0
	for _, r := range query {
		if r == '\r' {
			continue
		}
		if n == pos-1 {
			return line, col + 1, true
		}
		if r == '\n' {
			line++
			col = 0
		} else {
			col++
		}
		n++
	}
	if n == pos-1 {
		// Position at end of input (e.g. "syntax error at end of input").
		return line, col + 1, true
	}
	return 0, 0, false
}

// As extracts a sanitized *Error from err. Any other error is downgraded to a
// generic internal error so that raw text cannot leak by accident.
func As(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return &Error{Code: "internal", Name: "internal_error", Message: "internal error"}
}

// IsCategory reports whether err is a sanitized *Error (used by tests).
func IsCategory(err error) bool {
	var e *Error
	return errors.As(err, &e)
}

var _ = time.Second
