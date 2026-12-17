package pgpass

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, dir, name, content string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadAndMatch(t *testing.T) {
	dir := t.TempDir()
	content := "# comment\n\n" +
		"db.example:5433:app:alice:pa\\:ss\\\\word\n" +
		"db.example:5433:app:bob:second\n" +
		"*:*:*:*:wildpass\n"
	p := writeFile(t, dir, ".pgpass", content, 0o600)
	f, err := Load(p, true, os.Geteuid())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cases := []struct {
		host, db, user string
		port           int
		want           string
		ok             bool
	}{
		{"db.example", "app", "alice", 5433, "pa:ss\\word", true},
		{"db.example", "app", "bob", 5433, "second", true},
		{"other", "whatever", "carol", 5432, "wildpass", true},
		{"db.example", "app", "alice", 5432, "wildpass", true}, // first match wins
	}
	for _, c := range cases {
		got, ok := f.Password(c.host, c.port, c.db, c.user)
		if ok != c.ok || got != c.want {
			t.Errorf("Password(%q,%d,%q,%q) = %q,%v; want %q,%v", c.host, c.port, c.db, c.user, got, ok, c.want, c.ok)
		}
	}
}

func TestPermissions(t *testing.T) {
	dir := t.TempDir()
	for _, mode := range []os.FileMode{0o644, 0o640, 0o604, 0o660, 0o400} {
		p := writeFile(t, dir, "f", "*:*:*:*:x\n", mode)
		if _, err := Load(p, true, os.Geteuid()); !errors.Is(err, ErrPerms) {
			t.Errorf("mode %o: got %v, want ErrPerms", mode, err)
		}
	}
	// Directory is rejected.
	p := filepath.Join(dir, "dir")
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p, true, os.Geteuid()); !errors.Is(err, ErrPerms) {
		t.Errorf("directory: got %v, want ErrPerms", err)
	}
	// Wrong uid is rejected.
	p = writeFile(t, dir, "ok", "*:*:*:*:x\n", 0o600)
	if _, err := Load(p, true, os.Geteuid()+1); !errors.Is(err, ErrPerms) {
		t.Errorf("wrong uid: got %v, want ErrPerms", err)
	}
}

func TestMissingAndMalformed(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "nope")
	f, err := Load(missing, false, os.Geteuid())
	if err != nil || len(f.entries) != 0 {
		t.Errorf("non-explicit missing: %v, entries=%d", err, len(f.entries))
	}
	if _, err := Load(missing, true, os.Geteuid()); !errors.Is(err, ErrNotFound) {
		t.Errorf("explicit missing: got %v, want ErrNotFound", err)
	}
	for _, bad := range []string{"only:four:fields:here\n", "*:*:*:u:pass\\\n", "a:b\n"} {
		p := writeFile(t, dir, "bad", bad, 0o600)
		if _, err := Load(p, true, os.Geteuid()); !errors.Is(err, ErrMalformed) {
			t.Errorf("content %q: got %v, want ErrMalformed", bad, err)
		}
	}
}
