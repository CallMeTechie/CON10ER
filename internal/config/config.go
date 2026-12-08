// Package config loads the server configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// Database drivers.
const (
	DriverSQLite   = "sqlite"
	DriverPostgres = "postgres"
)

// Server is the configuration of con10er-server.
type Server struct {
	// ListenAddr is the address the HTTP server binds to (CON10ER_LISTEN).
	ListenAddr string
	// DataDir holds the SQLite database and, later, keys and stack files (CON10ER_DATA_DIR).
	DataDir string
	// DBDriver is "sqlite" or "postgres" (CON10ER_DB_DRIVER).
	DBDriver string
	// DBDSN is the data source name (CON10ER_DB_DSN). For SQLite it defaults to
	// <DataDir>/con10er.db; for PostgreSQL it is required.
	DBDSN string
	// LogLevel is debug, info, warn or error (CON10ER_LOG_LEVEL).
	LogLevel slog.Level
	// LogFormat is "json" or "text" (CON10ER_LOG_FORMAT).
	LogFormat string
}

// LoadServer reads the server configuration from the environment.
func LoadServer() (Server, error) {
	return loadServer(os.Getenv)
}

func loadServer(getenv func(string) string) (Server, error) {
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}

	c := Server{
		ListenAddr: get("CON10ER_LISTEN", ":8080"),
		DataDir:    get("CON10ER_DATA_DIR", "./data"),
		DBDriver:   strings.ToLower(get("CON10ER_DB_DRIVER", DriverSQLite)),
		DBDSN:      get("CON10ER_DB_DSN", ""),
		LogFormat:  strings.ToLower(get("CON10ER_LOG_FORMAT", "json")),
	}

	var errs []error

	if err := c.LogLevel.UnmarshalText([]byte(get("CON10ER_LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_LOG_LEVEL: %w", err))
	}
	if c.LogFormat != "json" && c.LogFormat != "text" {
		errs = append(errs, fmt.Errorf("CON10ER_LOG_FORMAT: must be json or text, got %q", c.LogFormat))
	}

	switch c.DBDriver {
	case DriverSQLite:
		if c.DBDSN == "" {
			c.DBDSN = filepath.Join(c.DataDir, "con10er.db")
		}
	case DriverPostgres:
		if c.DBDSN == "" {
			errs = append(errs, errors.New("CON10ER_DB_DSN: required when CON10ER_DB_DRIVER=postgres"))
		}
	default:
		errs = append(errs, fmt.Errorf("CON10ER_DB_DRIVER: must be sqlite or postgres, got %q", c.DBDriver))
	}

	if err := errors.Join(errs...); err != nil {
		return Server{}, err
	}
	return c, nil
}
