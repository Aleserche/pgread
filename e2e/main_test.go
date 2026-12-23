package e2e

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

const (
	defaultPostgresImage = "postgres:18-alpine@sha256:8b91ad9fee480dd9c050dd82285299bd6922db2a7cf19afb00fdb936ec561ce5"
	buildVersion         = "0.1.0"
	dbName               = "triage"
	superPassword        = "s3cr3t-pass"
	readerPass           = "reader-pass"
)

var (
	binPath     string
	binDir      string
	pgPort      int
	pgContainer *postgres.PostgresContainer
)

func TestMain(m *testing.M) {
	os.Exit(runMain(m))
}

func runMain(m *testing.M) int {
	if err := setup(); err != nil {
		fmt.Fprintf(os.Stderr, "e2e: setup failed: %v\n", err)
		cleanup()
		return 1
	}
	defer cleanup()
	return m.Run()
}

func setup() error {
	if err := buildBinary(); err != nil {
		return fmt.Errorf("building pgread binary: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	image := os.Getenv("PGREAD_E2E_POSTGRES_IMAGE")
	if image == "" {
		image = defaultPostgresImage
	}
	ctr, err := postgres.Run(ctx, image,
		postgres.WithDatabase(dbName),
		postgres.WithUsername("tester"),
		postgres.WithPassword(superPassword),
		postgres.BasicWaitStrategies(),
	)
	if ctr != nil {
		pgContainer = ctr
	}
	if err != nil {
		return fmt.Errorf("starting postgres container: %w", err)
	}

	mapped, err := ctr.MappedPort(ctx, "5432/tcp")
	if err != nil {
		return fmt.Errorf("resolving mapped postgres port: %w", err)
	}
	port, err := strconv.Atoi(mapped.Port())
	if err != nil || port <= 0 {
		return fmt.Errorf("invalid mapped postgres port %q: %w", mapped.Port(), err)
	}
	pgPort = port

	seedCtx, seedCancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer seedCancel()
	if err := seedDatabase(seedCtx, pgPort); err != nil {
		return fmt.Errorf("seeding test database: %w", err)
	}
	return nil
}

func cleanup() {
	if pgContainer != nil {
		if err := testcontainers.TerminateContainer(pgContainer); err != nil {
			fmt.Fprintf(os.Stderr, "e2e: failed to terminate postgres container: %v\n", err)
		}
		pgContainer = nil
	}
	if binDir != "" {
		_ = os.RemoveAll(binDir)
		binDir = ""
	}
}

func buildBinary() error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("getting working directory: %w", err)
	}
	// The e2e package is its own Go module; build the main module from its root.
	mainDir := filepath.Dir(wd)

	binDir, err = os.MkdirTemp("", "pgread-e2e-bin-*")
	if err != nil {
		return fmt.Errorf("creating temp dir for binary: %w", err)
	}
	binPath = filepath.Join(binDir, "pgread")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath",
		"-ldflags", "-X github.com/Aleserche/pgread/internal/app.BuildVersion="+buildVersion,
		"-o", binPath, "./cmd/pgread")
	cmd.Dir = mainDir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go build failed: %w: %s", err, out.String())
	}
	return nil
}

func seedDatabase(ctx context.Context, port int) error {
	connStr := fmt.Sprintf("postgres://tester:%s@127.0.0.1:%d/%s?sslmode=disable", superPassword, port, dbName)
	cfg, err := pgx.ParseConfig(connStr)
	if err != nil {
		return fmt.Errorf("parsing seed connection config: %w", err)
	}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol

	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("connecting for seed: %w", err)
	}
	defer conn.Close(context.Background())

	stmts := []string{
		`CREATE SCHEMA app`,
		`CREATE TYPE app.mood AS ENUM ('CANARY_ENUM_LABEL_A','CANARY_ENUM_LABEL_B')`,
		`CREATE SEQUENCE app.seq1`,
		`CREATE TABLE app.customers (
			id int PRIMARY KEY,
			email text NOT NULL DEFAULT 'CANARY_DEFAULT_VALUE@example.com',
			ssn text CONSTRAINT ssn_not_canary CHECK (ssn <> 'CANARY_CHECK_VALUE'),
			mood app.mood,
			CONSTRAINT uq_email UNIQUE (email)
		)`,
		`CREATE INDEX idx_customers_email ON app.customers (lower(email))`,
		`CREATE INDEX idx_customers_ssn ON app.customers (ssn) INCLUDE (email)`,
		`COMMENT ON COLUMN app.customers.ssn IS 'CANARY_COMMENT_VALUE'`,
		`CREATE TABLE app.orders (
			id int PRIMARY KEY,
			customer_id int REFERENCES app.customers(id)
		)`,
		`INSERT INTO app.customers (id, email, ssn) VALUES (1, 'real@example.com', 'CANARY_ROW_SSN_123')`,
		`CREATE VIEW app.v_customers AS
			SELECT id, email FROM app.customers WHERE email <> 'CANARY_VIEWDEF_VALUE'`,
		"CREATE FUNCTION app.leaky(x int) RETURNS int LANGUAGE plpgsql AS $$\nBEGIN\n\tRETURN x + 1; -- CANARY_FUNCTION_BODY\nEND\n$$",
		`CREATE FUNCTION app.echo_int(x int) RETURNS int LANGUAGE sql COST 5 AS $$ SELECT x $$`,
		`CREATE FUNCTION app.trg_fn() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NEW; END $$`,
		`CREATE TRIGGER trg_customers BEFORE INSERT ON app.customers FOR EACH ROW EXECUTE FUNCTION app.trg_fn()`,
		`CREATE ROLE reader LOGIN PASSWORD '` + readerPass + `'`,
		`GRANT USAGE ON SCHEMA app TO reader`,
		`GRANT SELECT ON ALL TABLES IN SCHEMA app TO reader`,
		`CREATE FUNCTION app.add_int(a integer, b integer) RETURNS integer LANGUAGE sql IMMUTABLE AS $$ SELECT a + b $$`,
		`CREATE AGGREGATE app.total_sum(integer) (SFUNC = app.add_int, STYPE = integer)`,
		`CREATE TABLE app.metrics (id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, label text NOT NULL, doubled bigint GENERATED ALWAYS AS (id * 2) STORED, CONSTRAINT metrics_label_uq UNIQUE (label) DEFERRABLE)`,
		`ALTER TABLE app.metrics ENABLE ROW LEVEL SECURITY`,
		`ALTER TABLE app.metrics FORCE ROW LEVEL SECURITY`,
		`ALTER TABLE app.metrics ADD CONSTRAINT metrics_label_nn CHECK (label <> 'CANARY_METRICS_CHECK') NOT VALID`,
		`CREATE SCHEMA "dot.schema"`,
		`CREATE TABLE "dot.schema".t1 (id integer)`,
		`CREATE SCHEMA ext`,
		`CREATE EXTENSION btree_gist SCHEMA ext`,
	}
	for i, stmt := range stmts {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("statement %d failed: %w", i, err)
		}
	}
	return nil
}
