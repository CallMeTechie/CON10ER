// Package config loads the server configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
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

	// LocalDocker enables the built-in local environment (CON10ER_LOCAL_DOCKER, default true).
	LocalDocker bool
	// DockerHost is the address of the local Docker Engine (CON10ER_DOCKER_HOST).
	DockerHost string

	// CookieSecure is "auto", "true" or "false" (CON10ER_COOKIE_SECURE). With
	// "auto" the Secure flag is set when the request arrived over HTTPS.
	CookieSecure string
	// TrustedProxies are networks whose X-Forwarded-For/-Proto headers are
	// trusted (CON10ER_TRUSTED_PROXIES, comma-separated CIDRs).
	TrustedProxies []netip.Prefix
	// SessionIdle ends sessions without activity (CON10ER_SESSION_IDLE, default 12h).
	SessionIdle time.Duration
	// SessionMaxAge ends sessions regardless of activity (CON10ER_SESSION_MAX_AGE, default 168h).
	SessionMaxAge time.Duration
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
		ListenAddr:   get("CON10ER_LISTEN", ":8080"),
		DataDir:      get("CON10ER_DATA_DIR", "./data"),
		DBDriver:     strings.ToLower(get("CON10ER_DB_DRIVER", DriverSQLite)),
		DBDSN:        get("CON10ER_DB_DSN", ""),
		LogFormat:    strings.ToLower(get("CON10ER_LOG_FORMAT", "json")),
		DockerHost:   get("CON10ER_DOCKER_HOST", "unix:///var/run/docker.sock"),
		CookieSecure: strings.ToLower(get("CON10ER_COOKIE_SECURE", "auto")),
	}

	var errs []error

	var err error
	if c.LocalDocker, err = strconv.ParseBool(get("CON10ER_LOCAL_DOCKER", "true")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_LOCAL_DOCKER: %w", err))
	}
	switch c.CookieSecure {
	case "auto", "true", "false":
	default:
		errs = append(errs, fmt.Errorf("CON10ER_COOKIE_SECURE: must be auto, true or false, got %q", c.CookieSecure))
	}
	for _, part := range strings.Split(get("CON10ER_TRUSTED_PROXIES", ""), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			if a, err := netip.ParseAddr(part); err == nil {
				c.TrustedProxies = append(c.TrustedProxies, netip.PrefixFrom(a, a.BitLen()))
				continue
			}
		}
		pfx, err := netip.ParsePrefix(part)
		if err != nil {
			errs = append(errs, fmt.Errorf("CON10ER_TRUSTED_PROXIES: %w", err))
			continue
		}
		c.TrustedProxies = append(c.TrustedProxies, pfx.Masked())
	}
	if c.SessionIdle, err = time.ParseDuration(get("CON10ER_SESSION_IDLE", "12h")); err != nil || c.SessionIdle <= 0 {
		errs = append(errs, fmt.Errorf("CON10ER_SESSION_IDLE: invalid duration"))
	}
	if c.SessionMaxAge, err = time.ParseDuration(get("CON10ER_SESSION_MAX_AGE", "168h")); err != nil || c.SessionMaxAge <= 0 {
		errs = append(errs, fmt.Errorf("CON10ER_SESSION_MAX_AGE: invalid duration"))
	}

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
