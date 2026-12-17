// Package pgpass implements strict loading and matching of PostgreSQL password
// files. Any permission, ownership or format problem is a hard error; no
// content from the file is ever included in error messages.
package pgpass

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
)

var (
	// ErrPerms means the password file is not a regular 0600 file owned by the
	// current user.
	ErrPerms = errors.New("password file must be a regular file with mode 0600 owned by the current user")
	// ErrMalformed means the file could not be parsed.
	ErrMalformed = errors.New("password file is malformed")
	// ErrNotFound means an explicitly requested password file does not exist.
	ErrNotFound = errors.New("password file not found")
	// ErrTooLarge means the file exceeds a sane size limit.
	ErrTooLarge = errors.New("password file is too large")
)

const maxFileSize = 1 << 20

type entry struct {
	host, port, database, user, password string
}

// File is a parsed password file.
type File struct {
	entries []entry
}

// Load reads the password file at path. If explicit is false and the file does
// not exist, an empty File is returned. uid is the expected owner (os.Geteuid).
func Load(path string, explicit bool, uid int) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		if !explicit && errors.Is(err, os.ErrNotExist) {
			return &File{}, nil
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, ErrMalformed
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, ErrMalformed
	}
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0o600 {
		return nil, ErrPerms
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); !ok || int(sys.Uid) != uid {
		return nil, ErrPerms
	}
	if st.Size() > maxFileSize {
		return nil, ErrTooLarge
	}

	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, ErrMalformed
	}
	if len(data) > maxFileSize {
		return nil, ErrTooLarge
	}

	out := &File{}
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	sc.Buffer(make([]byte, 0, 64*1024), maxFileSize)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields, ok := splitFields(line)
		if !ok || len(fields) != 5 {
			return nil, ErrMalformed
		}
		out.entries = append(out.entries, entry{
			host: fields[0], port: fields[1], database: fields[2],
			user: fields[3], password: fields[4],
		})
	}
	if err := sc.Err(); err != nil {
		return nil, ErrMalformed
	}
	return out, nil
}

// splitFields splits a pgpass line on unescaped colons. Backslash escapes the
// next character (used for "\:" and "\\").
func splitFields(line string) ([]string, bool) {
	var fields []string
	var cur strings.Builder
	escaped := false
	for _, r := range line {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\':
			escaped = true
		case r == ':':
			fields = append(fields, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	if escaped {
		return nil, false
	}
	fields = append(fields, cur.String())
	return fields, true
}

// Password returns the first matching password. host should be the hostname
// used for the connection; for Unix-domain sockets pass "localhost".
func (f *File) Password(host string, port int, database, user string) (string, bool) {
	if f == nil {
		return "", false
	}
	portStr := strconv.Itoa(port)
	for _, e := range f.entries {
		if match(e.host, host) && match(e.port, portStr) && match(e.database, database) && match(e.user, user) {
			return e.password, true
		}
	}
	return "", false
}

func match(pattern, value string) bool {
	return pattern == "*" || pattern == value
}
