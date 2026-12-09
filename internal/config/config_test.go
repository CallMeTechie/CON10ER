package config

import (
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	c, err := loadServer(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.ListenAddr != ":8080" || c.DBDriver != DriverSQLite || c.LogFormat != "json" || c.LogLevel != slog.LevelInfo {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if want := filepath.Join("data", "con10er.db"); c.DBDSN != want {
		t.Fatalf("DBDSN = %q, want %q", c.DBDSN, want)
	}
}

func TestOverrides(t *testing.T) {
	c, err := loadServer(env(map[string]string{
		"CON10ER_LISTEN":     "127.0.0.1:9000",
		"CON10ER_DATA_DIR":   "/srv/c10",
		"CON10ER_DB_DRIVER":  "Postgres",
		"CON10ER_DB_DSN":     "postgres://u:p@db/c10",
		"CON10ER_LOG_LEVEL":  "debug",
		"CON10ER_LOG_FORMAT": "text",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.ListenAddr != "127.0.0.1:9000" || c.DBDriver != DriverPostgres || c.DBDSN != "postgres://u:p@db/c10" ||
		c.LogLevel != slog.LevelDebug || c.LogFormat != "text" || c.DataDir != "/srv/c10" {
		t.Fatalf("unexpected config: %+v", c)
	}
}

func TestInvalid(t *testing.T) {
	_, err := loadServer(env(map[string]string{
		"CON10ER_DB_DRIVER":  "mysql",
		"CON10ER_LOG_LEVEL":  "loud",
		"CON10ER_LOG_FORMAT": "xml",
	}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"CON10ER_DB_DRIVER", "CON10ER_LOG_LEVEL", "CON10ER_LOG_FORMAT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}

func TestPostgresRequiresDSN(t *testing.T) {
	_, err := loadServer(env(map[string]string{"CON10ER_DB_DRIVER": "postgres"}))
	if err == nil || !strings.Contains(err.Error(), "CON10ER_DB_DSN") {
		t.Fatalf("expected DSN error, got %v", err)
	}
}

func TestM1Options(t *testing.T) {
	c, err := loadServer(env(map[string]string{
		"CON10ER_LOCAL_DOCKER":    "false",
		"CON10ER_DOCKER_HOST":     "tcp://127.0.0.1:2375",
		"CON10ER_COOKIE_SECURE":   "TRUE",
		"CON10ER_TRUSTED_PROXIES": "10.0.0.0/8, 192.168.1.5 ,::1",
		"CON10ER_SESSION_IDLE":    "30m",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.LocalDocker || c.DockerHost != "tcp://127.0.0.1:2375" || c.CookieSecure != "true" || len(c.TrustedProxies) != 3 ||
		c.TrustedProxies[1].Bits() != 32 || c.SessionIdle.Minutes() != 30 || c.SessionMaxAge.Hours() != 168 {
		t.Fatalf("unexpected config: %+v", c)
	}
	d, _ := loadServer(env(nil))
	if !d.LocalDocker || d.CookieSecure != "auto" || d.DockerHost != "unix:///var/run/docker.sock" {
		t.Fatalf("unexpected defaults: %+v", d)
	}
	if _, err := loadServer(env(map[string]string{"CON10ER_TRUSTED_PROXIES": "nope", "CON10ER_COOKIE_SECURE": "maybe"})); err == nil ||
		!strings.Contains(err.Error(), "TRUSTED_PROXIES") || !strings.Contains(err.Error(), "COOKIE_SECURE") {
		t.Fatalf("expected errors, got %v", err)
	}
}

func TestHostShellOptions(t *testing.T) {
	c, err := loadServer(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.HostShellMaxSessions != 2 || c.HostShellMaxDuration.Minutes() != 60 || c.HostShellIdleTimeout.Minutes() != 15 {
		t.Fatalf("defaults: %d %v %v", c.HostShellMaxSessions, c.HostShellMaxDuration, c.HostShellIdleTimeout)
	}
	c, err = loadServer(env(map[string]string{"CON10ER_HOST_SHELL_MAX_SESSIONS": "1",
		"CON10ER_HOST_SHELL_MAX_DURATION": "2h", "CON10ER_HOST_SHELL_IDLE_TIMEOUT": "5m"}))
	if err != nil || c.HostShellMaxSessions != 1 || c.HostShellMaxDuration.Hours() != 2 || c.HostShellIdleTimeout.Minutes() != 5 {
		t.Fatalf("overrides: %+v %v", c, err)
	}
	if _, err := loadServer(env(map[string]string{"CON10ER_HOST_SHELL_MAX_SESSIONS": "0", "CON10ER_HOST_SHELL_IDLE_TIMEOUT": "x"})); err == nil ||
		!strings.Contains(err.Error(), "CON10ER_HOST_SHELL_MAX_SESSIONS") || !strings.Contains(err.Error(), "CON10ER_HOST_SHELL_IDLE_TIMEOUT") {
		t.Fatalf("invalid: %v", err)
	}
}

func TestGitOptions(t *testing.T) {
	c, err := loadServer(env(nil))
	if err != nil || c.GitAllowPrivate || !c.GitPolling {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	c, err = loadServer(env(map[string]string{"CON10ER_GIT_ALLOW_PRIVATE": "true", "CON10ER_GIT_POLLING": "false"}))
	if err != nil || !c.GitAllowPrivate || c.GitPolling {
		t.Fatalf("overrides: %+v %v", c, err)
	}
	if _, err := loadServer(env(map[string]string{"CON10ER_GIT_ALLOW_PRIVATE": "maybe"})); err == nil || !strings.Contains(err.Error(), "CON10ER_GIT_ALLOW_PRIVATE") {
		t.Fatalf("invalid: %v", err)
	}
}

func TestJobOptions(t *testing.T) {
	c, err := loadServer(env(nil))
	if err != nil || !c.Jobs || c.JobWorkers != 4 || c.JobRetentionDays != 30 || c.ScanRetentionDays != 90 || c.Scanner != "grype" ||
		c.NotifyAllowPrivate || c.RegistryAllowPrivate || c.NotifyAllowHosts != nil {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	c, err = loadServer(env(map[string]string{"CON10ER_JOBS": "false", "CON10ER_JOB_WORKERS": "8", "CON10ER_SCANNER": "Trivy",
		"CON10ER_SCAN_RETENTION_DAYS": "0", "CON10ER_NOTIFY_ALLOW_PRIVATE": "true", "CON10ER_NOTIFY_ALLOW_HOSTS": " Gotify.lan , 10.0.0.0/8",
		"CON10ER_REGISTRY_PLAIN_HTTP": "registry.lan:5000"}))
	if err != nil || c.Jobs || c.JobWorkers != 8 || c.Scanner != "trivy" || c.ScanRetentionDays != 0 || !c.NotifyAllowPrivate ||
		strings.Join(c.NotifyAllowHosts, "|") != "gotify.lan|10.0.0.0/8" || strings.Join(c.RegistryPlainHTTP, "|") != "registry.lan:5000" {
		t.Fatalf("overrides: %+v %v", c, err)
	}
	if _, err := loadServer(env(map[string]string{"CON10ER_JOB_WORKERS": "0", "CON10ER_SCANNER": "clair"})); err == nil ||
		!strings.Contains(err.Error(), "CON10ER_JOB_WORKERS") || !strings.Contains(err.Error(), "CON10ER_SCANNER") {
		t.Fatalf("invalid: %v", err)
	}
}
