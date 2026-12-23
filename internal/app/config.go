package app

import (
	"os"
	"strings"

	"github.com/Aleserche/pgread/internal/pgerr"
	"github.com/Aleserche/pgread/internal/pgpass"
	"github.com/Aleserche/pgread/internal/servicefile"

	"github.com/jackc/pgx/v5"
)

// pgEnvKeys is the complete set of PostgreSQL environment variables that the
// pgx driver inspects. They are all read by pgread itself where appropriate
// and then removed from the process environment before pgx parses the
// connection string, so that nothing (PGPASSWORD, PGSERVICE, PGOPTIONS,
// PGSSLROOTCERT, ...) can silently influence the connection behind our back.
var pgEnvKeys = []string{
	"PGHOST", "PGPORT", "PGDATABASE", "PGUSER", "PGPASSWORD", "PGPASSFILE",
	"PGAPPNAME", "PGCONNECT_TIMEOUT", "PGSSLMODE", "PGSSLKEY", "PGSSLCERT",
	"PGSSLCERTMODE", "PGSSLSNI", "PGSSLROOTCERT", "PGSSLPASSWORD",
	"PGSSLNEGOTIATION", "PGTARGETSESSIONATTRS", "PGSERVICE", "PGSERVICEFILE",
	"PGTZ", "PGOPTIONS", "PGMINPROTOCOLVERSION", "PGMAXPROTOCOLVERSION",
	"PGCHANNELBINDING", "PGREQUIREAUTH",
}

type envSettings struct {
	Host        string
	Port        string
	DBName      string
	User        string
	SSLMode     string
	Service     string
	ServiceFile string
	PassFile    string
}

func readAllowedEnv() envSettings {
	return envSettings{
		Host:        os.Getenv("PGHOST"),
		Port:        os.Getenv("PGPORT"),
		DBName:      os.Getenv("PGDATABASE"),
		User:        os.Getenv("PGUSER"),
		SSLMode:     os.Getenv("PGSSLMODE"),
		Service:     os.Getenv("PGSERVICE"),
		ServiceFile: os.Getenv("PGSERVICEFILE"),
		PassFile:    os.Getenv("PGPASSFILE"),
	}
}

func sanitizeEnv() {
	for _, k := range pgEnvKeys {
		os.Unsetenv(k)
	}
}

func homeDir() (string, *pgerr.Error) {
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		return "", pgerr.Config("home_dir_unavailable", "could not determine the home directory")
	}
	return h, nil
}

// resolveConn builds the complete, validated connection configuration.
// Precedence: explicit flags > service file > environment > built-in defaults.
func resolveConn(cf *connFlags) (*pgx.ConnConfig, *pgerr.Error) {
	if cf.set["timeout"] && (cf.timeout < millisecond || cf.timeout > 24*hour) {
		return nil, pgerr.Usage("invalid_timeout", "--timeout must be at least 1ms and at most 24h")
	}
	if cf.set["lock-timeout"] && (cf.lockTimeout < millisecond || cf.lockTimeout > 24*hour) {
		return nil, pgerr.Usage("invalid_lock_timeout", "--lock-timeout must be at least 1ms and at most 24h")
	}
	if cf.set["port"] && (cf.port < 1 || cf.port > 65535) {
		return nil, pgerr.Usage("invalid_port", "--port must be between 1 and 65535")
	}

	env := readAllowedEnv()

	serviceName := ""
	if cf.set["service"] {
		serviceName = cf.service
	} else {
		serviceName = env.Service
	}

	var svc map[string]string
	if serviceName != "" {
		path := env.ServiceFile
		if path == "" {
			home, perr := homeDir()
			if perr != nil {
				return nil, perr
			}
			path = strings.TrimRight(home, "/") + "/.pg_service.conf"
		}
		loaded, err := servicefile.Load(path, serviceName, os.Geteuid())
		switch {
		case err == servicefile.ErrSecretKey:
			return nil, pgerr.Config("service_secret_forbidden", "service files must not contain password or passfile; use ~/.pgpass")
		case err == servicefile.ErrPerms:
			return nil, pgerr.Config("service_file_permissions", "service file must be a regular file owned by you or root and not writable by group or others")
		case err == servicefile.ErrNotFound:
			return nil, pgerr.Config("service_not_found", "requested service was not found in the service file")
		case err == servicefile.ErrTooLarge:
			return nil, pgerr.Config("service_file_too_large", "service file is too large")
		case err != nil:
			return nil, pgerr.Config("service_file_malformed", "service file could not be parsed")
		}
		svc = loaded
	}

	pick := func(flagName, serviceKey, envValue string) string {
		if cf.set[flagName] {
			return cf.flagValue(flagName)
		}
		if serviceKey != "" {
			if v, ok := svc[serviceKey]; ok && v != "" {
				return v
			}
		}
		return envValue
	}

	host := pick("host", "host", env.Host)
	if host == "" {
		host = "localhost"
	}

	portStr := pick("port", "port", env.Port)
	port := 5432
	if cf.set["port"] {
		port = cf.port
	} else if portStr != "" {
		p, ok := parsePort(portStr)
		if !ok {
			return nil, pgerr.Config("invalid_port", "port must be an integer between 1 and 65535")
		}
		port = p
	}

	user := pick("user", "user", env.User)
	if user == "" {
		u, perr := osUserName()
		if perr != nil {
			return nil, perr
		}
		user = u
	}

	dbname := pick("dbname", "dbname", env.DBName)
	if dbname == "" {
		dbname = user
	}

	sslmode := strings.ToLower(pick("sslmode", "sslmode", env.SSLMode))
	if sslmode == "" {
		sslmode = "verify-full"
	}
	switch sslmode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return nil, pgerr.Usage("invalid_sslmode", "--sslmode must be one of disable, allow, prefer, require, verify-ca, verify-full")
	}

	// Password: strictly from the password file, 0600, owned by us.
	passPath := env.PassFile
	explicitPass := passPath != ""
	if passPath == "" {
		home, perr := homeDir()
		if perr == nil {
			passPath = strings.TrimRight(home, "/") + "/.pgpass"
		}
	}
	password := ""
	if passPath != "" {
		file, err := pgpass.Load(passPath, explicitPass, os.Geteuid())
		switch {
		case err == pgpass.ErrPerms:
			return nil, pgerr.Config("passfile_permissions", "password file must be a regular file with mode 0600 owned by the current user")
		case err == pgpass.ErrMalformed:
			return nil, pgerr.Config("passfile_malformed", "password file is malformed")
		case err == pgpass.ErrNotFound:
			return nil, pgerr.Config("passfile_not_found", "password file not found")
		case err == pgpass.ErrTooLarge:
			return nil, pgerr.Config("passfile_too_large", "password file is too large")
		case err != nil:
			return nil, pgerr.Config("passfile_error", "password file could not be loaded")
		}
		matchHost := host
		if strings.HasPrefix(host, "/") {
			matchHost = "localhost"
		}
		password, _ = file.Password(matchHost, port, dbname, user)
	}

	// Everything pgread accepts has been read; strip the rest so pgx cannot
	// pick up PGPASSWORD, PGSERVICE, PGOPTIONS and friends.
	sanitizeEnv()

	connString := "host=" + kvQuote(host) +
		" port=" + kvQuote(itoa(port)) +
		" dbname=" + kvQuote(dbname) +
		" user=" + kvQuote(user) +
		" sslmode=" + kvQuote(sslmode) +
		" passfile=" + kvQuote("")
	cfg, err := pgx.ParseConfigWithOptions(connString, pgx.ParseConfigOptions{
		ConnStringAllowedKeys: []string{"host", "port", "dbname", "user", "sslmode", "passfile"},
	})
	if err != nil {
		return nil, pgerr.Config("invalid_connection_parameters", "connection parameters are invalid")
	}
	// Unconditional overwrite: never pgx's own env/passfile lookup.
	cfg.Password = password
	cfg.ConnectTimeout = 10 * second
	// Extended protocol only (unnamed prepared statements); never simple protocol.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	if cfg.RuntimeParams == nil {
		cfg.RuntimeParams = map[string]string{}
	}
	timeout := cf.timeout
	if !cf.set["timeout"] {
		timeout = 5 * second
	}
	lockTimeout := cf.lockTimeout
	if !cf.set["lock-timeout"] {
		lockTimeout = 500 * millisecond
	}
	cfg.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.RuntimeParams["statement_timeout"] = itoa64(timeout.Milliseconds())
	cfg.RuntimeParams["lock_timeout"] = itoa64(lockTimeout.Milliseconds())
	cfg.RuntimeParams["idle_in_transaction_session_timeout"] = "10000"
	cfg.RuntimeParams["application_name"] = "pgread"
	cf.effectiveTimeout = timeout
	cf.effectiveLock = lockTimeout
	return cfg, nil
}

func (c *connFlags) flagValue(name string) string {
	switch name {
	case "service":
		return c.service
	case "host":
		return c.host
	case "dbname":
		return c.dbname
	case "user":
		return c.user
	case "sslmode":
		return c.sslmode
	}
	return ""
}
