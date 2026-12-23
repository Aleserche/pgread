package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func schemaContractArgs(user string) []string {
	args := []string{"schema", "--format", "json"}
	return append(args, connFlagsFor(user)...)
}

func TestCredentialsAndPolicy(t *testing.T) {
	args := schemaContractArgs("tester")

	t.Run("pgpass_wrong_permissions", func(t *testing.T) {
		res := runCLI(t, args, "", withHomeSetup(func(t *testing.T, home string) {
			path := filepath.Join(home, ".pgpass")
			if err := os.Chmod(path, 0o644); err != nil {
				t.Fatalf("chmod .pgpass: %v", err)
			}
		}))
		errObj, _ := requireJSONError(t, res, 1)
		if errObj.Name != "passfile_permissions" {
			t.Errorf("error name = %q, want passfile_permissions", errObj.Name)
		}
	})

	t.Run("pgpassword_ignored_when_pgpass_valid", func(t *testing.T) {
		res := runCLI(t, args, "", withEnv("PGPASSWORD", "wrong-pw"))
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		env := decodeJSON[schemaListEnvelope](t, res.stdout)
		if env.Version != 1 || env.Kind != "schema_list" {
			t.Errorf("version/kind = %d/%q, want 1/schema_list", env.Version, env.Kind)
		}
	})

	t.Run("empty_pgpass_pgpassword_correct_fails_without_leak", func(t *testing.T) {
		res := runCLI(t, args, "",
			withHomeSetup(func(t *testing.T, home string) {
				writePgpass(t, home, "")
			}),
			withEnv("PGPASSWORD", superPassword),
		)
		requireJSONError(t, res, 1)
		if strings.Contains(res.stdout, superPassword) || strings.Contains(res.stderr, superPassword) {
			t.Errorf("password value leaked into command output")
		}
	})

	t.Run("pgpassfile_missing", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing.pgpass")
		res := runCLI(t, args, "", withEnv("PGPASSFILE", missing))
		errObj, _ := requireJSONError(t, res, 1)
		if errObj.Name != "passfile_not_found" {
			t.Errorf("error name = %q, want passfile_not_found", errObj.Name)
		}
	})

	t.Run("service_file_success", func(t *testing.T) {
		res := runCLI(t, []string{"schema", "--service", "testsvc", "--format", "json"}, "",
			withHomeSetup(func(t *testing.T, home string) {
				content := fmt.Sprintf("[testsvc]\nhost=127.0.0.1\nport=%d\ndbname=%s\nuser=reader\nsslmode=disable\n", pgPort, dbName)
				if err := os.WriteFile(filepath.Join(home, ".pg_service.conf"), []byte(content), 0o644); err != nil {
					t.Fatalf("writing .pg_service.conf: %v", err)
				}
			}),
		)
		requireExit(t, res, 0)
		if res.stderr != "" {
			t.Errorf("expected empty stderr, got: %s", redactForLog(res.stderr))
		}
		env := decodeJSON[schemaListEnvelope](t, res.stdout)
		if env.Version != 1 || env.Kind != "schema_list" {
			t.Errorf("version/kind = %d/%q, want 1/schema_list", env.Version, env.Kind)
		}
		byName := map[string]schemaSummary{}
		for _, s := range env.Schemas {
			byName[s.Name] = s
		}
		if app, ok := byName["app"]; !ok || app.Relations != 4 {
			t.Errorf("service query schemas missing app with 4 relations: %+v", env.Schemas)
		}
	})

	t.Run("service_file_group_or_world_writable", func(t *testing.T) {
		res := runCLI(t, []string{"schema", "--service", "testsvc", "--format", "json"}, "",
			withHomeSetup(func(t *testing.T, home string) {
				path := filepath.Join(home, ".pg_service.conf")
				content := fmt.Sprintf("[testsvc]\nhost=127.0.0.1\nport=%d\ndbname=%s\nuser=reader\nsslmode=disable\n", pgPort, dbName)
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("writing .pg_service.conf: %v", err)
				}
				if err := os.Chmod(path, 0o666); err != nil {
					t.Fatalf("chmod .pg_service.conf: %v", err)
				}
			}),
		)
		errObj, _ := requireJSONError(t, res, 1)
		if errObj.Code != "config" {
			t.Errorf("error code = %q, want config", errObj.Code)
		}
		if errObj.Name != "service_file_permissions" {
			t.Errorf("error name = %q, want service_file_permissions", errObj.Name)
		}
		if strings.Contains(res.stdout, superPassword) || strings.Contains(res.stderr, superPassword) ||
			strings.Contains(res.stdout, readerPass) || strings.Contains(res.stderr, readerPass) {
			t.Errorf("credential value leaked into command output")
		}
	})

	t.Run("service_file_password_forbidden", func(t *testing.T) {
		const forbidden = "FORBIDDEN_SERVICE_PASSWORD"
		res := runCLI(t, []string{"schema", "--service", "testsvc", "--format", "json"}, "",
			withHomeSetup(func(t *testing.T, home string) {
				content := fmt.Sprintf("[testsvc]\nhost=127.0.0.1\nport=%d\ndbname=%s\nuser=reader\nsslmode=disable\npassword=%s\n", pgPort, dbName, forbidden)
				if err := os.WriteFile(filepath.Join(home, ".pg_service.conf"), []byte(content), 0o644); err != nil {
					t.Fatalf("writing .pg_service.conf: %v", err)
				}
			}),
		)
		errObj, _ := requireJSONError(t, res, 1)
		if errObj.Code != "config" {
			t.Errorf("error code = %q, want config", errObj.Code)
		}
		if errObj.Name != "service_secret_forbidden" {
			t.Errorf("error name = %q, want service_secret_forbidden", errObj.Name)
		}
		if strings.Contains(res.stdout, forbidden) || strings.Contains(res.stderr, forbidden) {
			t.Errorf("service file password value leaked into command output")
		}
	})
}
