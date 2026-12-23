// Package servicefile parses PostgreSQL service files (~/.pg_service.conf)
// strictly. Passwords and passfile redirections inside service files are
// rejected by design; only connection parameters are accepted.
package servicefile

import (
	"bufio"
	"errors"
	"os"
	"strings"
	"syscall"
)

var (
	// ErrNotFound means the service file or the requested section is missing.
	ErrNotFound = errors.New("service not found")
	// ErrMalformed means the service file could not be parsed.
	ErrMalformed = errors.New("service file is malformed")
	// ErrPerms means the service file has unsafe ownership or permissions.
	ErrPerms = errors.New("service file must be a regular file owned by you or root and not writable by group or others")
	// ErrSecretKey means the section contains a forbidden secret-bearing key.
	ErrSecretKey = errors.New("service file must not contain password or passfile")
	// ErrTooLarge means the service file exceeds a sane size limit.
	ErrTooLarge = errors.New("service file is too large")
)

const maxFileSize = 1 << 20

var allowedKeys = map[string]bool{
	"host":    true,
	"port":    true,
	"dbname":  true,
	"user":    true,
	"sslmode": true,
}

var forbiddenSecretKeys = map[string]bool{
	"password": true,
	"passfile": true,
}

// Load returns the key/value pairs of the named service section.
func Load(path, service string, uid int) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, ErrMalformed
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxFileSize {
		return nil, ErrMalformed
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || (int(sys.Uid) != uid && sys.Uid != 0) || st.Mode().Perm()&0o022 != 0 {
		return nil, ErrPerms
	}

	sections := map[string]map[string]string{}
	current := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), maxFileSize)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimRight(sc.Text(), "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") || len(line) < 3 {
				return nil, ErrMalformed
			}
			current = strings.TrimSpace(line[1 : len(line)-1])
			if current == "" {
				return nil, ErrMalformed
			}
			if _, ok := sections[current]; !ok {
				sections[current] = map[string]string{}
			}
			continue
		}
		if current == "" {
			return nil, ErrMalformed
		}
		key, value, ok := parseKV(line)
		if !ok {
			return nil, ErrMalformed
		}
		if forbiddenSecretKeys[key] {
			return nil, ErrSecretKey
		}
		if !allowedKeys[key] {
			// Unknown parameters are ignored rather than forwarded; they could
			// otherwise point pgread at other files or override its policy.
			continue
		}
		sections[current][key] = value
	}
	if err := sc.Err(); err != nil {
		return nil, ErrMalformed
	}
	sec, ok := sections[service]
	if !ok {
		return nil, ErrNotFound
	}
	return sec, nil
}

func parseKV(line string) (key, value string, ok bool) {
	eq := strings.IndexByte(line, '=')
	if eq <= 0 {
		return "", "", false
	}
	key = strings.ToLower(strings.TrimSpace(line[:eq]))
	if key == "" {
		return "", "", false
	}
	raw := strings.TrimSpace(line[eq+1:])
	if raw == "" {
		return key, "", true
	}
	if raw[0] == '\'' {
		// Single-quoted value with backslash escapes; must be closed and
		// followed only by whitespace/an optional comment.
		var b strings.Builder
		escaped := false
		closed := false
		i := 1
		for ; i < len(raw); i++ {
			c := raw[i]
			switch {
			case escaped:
				b.WriteByte(c)
				escaped = false
			case c == '\\':
				escaped = true
			case c == '\'':
				closed = true
			default:
				b.WriteByte(c)
			}
			if closed {
				break
			}
		}
		if !closed || escaped {
			return "", "", false
		}
		rest := strings.TrimSpace(raw[i+1:])
		if rest != "" && !strings.HasPrefix(rest, "#") {
			return "", "", false
		}
		return key, b.String(), true
	}
	if idx := strings.Index(raw, " #"); idx >= 0 {
		raw = strings.TrimSpace(raw[:idx])
	}
	return key, raw, true
}
