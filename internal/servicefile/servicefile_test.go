package servicefile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, content string) string {
	t.Helper()
	return writeMode(t, content, 0o600)
}

func writeMode(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "pg_service.conf")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoad(t *testing.T) {
	p := write(t, `
# comment
[prod]
host = db.example
port = 5433
dbname = 'my app'
user = alice
sslmode = verify-full
unknown_key = ignored

[other]
host=other
`)
	uid := os.Geteuid()
	svc, err := Load(p, "prod", uid)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := map[string]string{"host": "db.example", "port": "5433", "dbname": "my app", "user": "alice", "sslmode": "verify-full"}
	for k, v := range want {
		if svc[k] != v {
			t.Errorf("%s = %q, want %q", k, svc[k], v)
		}
	}
	if _, ok := svc["unknown_key"]; ok {
		t.Errorf("unknown key was not ignored")
	}
	if _, err := Load(p, "missing", uid); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing section: %v", err)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "nope"), "prod", uid); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing file: %v", err)
	}
}

func TestPermissions(t *testing.T) {
	uid := os.Geteuid()
	const content = "[prod]\nhost=h\n"
	for _, mode := range []os.FileMode{0o666, 0o664} {
		p := writeMode(t, content, mode)
		if _, err := Load(p, "prod", uid); !errors.Is(err, ErrPerms) {
			t.Errorf("mode %#o: got %v, want ErrPerms", mode, err)
		}
	}
	p := writeMode(t, content, 0o644)
	if _, err := Load(p, "prod", uid); err != nil {
		t.Errorf("mode 0644: unexpected error: %v", err)
	}
}

func TestMissingFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "missing")
	if _, err := Load(p, "prod", os.Geteuid()); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing file: got %v, want ErrNotFound", err)
	}
}

func TestSecretsRejected(t *testing.T) {
	for _, content := range []string{
		"[prod]\nhost=h\npassword=secret\n",
		"[prod]\npassfile=/tmp/other\n",
		"[prod]\nPASSWORD = 'secret'\n",
	} {
		p := write(t, content)
		if _, err := Load(p, "prod", os.Geteuid()); !errors.Is(err, ErrSecretKey) {
			t.Errorf("content %q: got %v, want ErrSecretKey", content, err)
		}
	}
}

func TestMalformed(t *testing.T) {
	for _, content := range []string{
		"host=h\n",
		"[prod\nhost=h\n",
		"[]\n",
		"[prod]\nnoequals\n",
		"[prod]\nhost='unterminated\n",
		"[prod]\nhost='a' trailing\n",
	} {
		p := write(t, content)
		if _, err := Load(p, "prod", os.Geteuid()); !errors.Is(err, ErrMalformed) {
			t.Errorf("content %q: got %v, want ErrMalformed", content, err)
		}
	}
}
