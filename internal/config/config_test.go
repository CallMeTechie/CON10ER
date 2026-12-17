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

func TestFilesSettings(t *testing.T) {
	c, err := loadServer(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.FilesReadOnly || c.FilesMaxUpload != 512<<20 || c.FilesHelperImage != "busybox:1.37" {
		t.Fatalf("file defaults: %v %d %q", c.FilesReadOnly, c.FilesMaxUpload, c.FilesHelperImage)
	}
	c, err = loadServer(env(map[string]string{"CON10ER_FILES_READ_ONLY": "true", "CON10ER_FILES_MAX_UPLOAD": "2 GiB"}))
	if err != nil {
		t.Fatal(err)
	}
	if !c.FilesReadOnly || c.FilesMaxUpload != 2<<30 {
		t.Fatalf("file overrides: %v %d", c.FilesReadOnly, c.FilesMaxUpload)
	}
	if _, err := loadServer(env(map[string]string{"CON10ER_FILES_MAX_UPLOAD": "lots"})); err == nil {
		t.Fatal("invalid upload size accepted")
	}
	for in, want := range map[string]int64{"1048576": 1 << 20, "64k": 64 << 10, "512MiB": 512 << 20, "1 MB": 1 << 20} {
		if got, err := ParseBytes(in); err != nil || got != want {
			t.Errorf("ParseBytes(%q) = %d, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "MiB", "-1", "1TiB", "1.5MiB"} {
		if _, err := ParseBytes(in); err == nil {
			t.Errorf("ParseBytes(%q) accepted", in)
		}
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

func TestIDPOptions(t *testing.T) {
	c, err := loadServer(env(nil))
	if err != nil || c.IDPAllowPrivate || c.IDPAllowHosts != nil {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	c, err = loadServer(env(map[string]string{"CON10ER_IDP_ALLOW_PRIVATE": "true", "CON10ER_IDP_ALLOW_HOSTS": "sso.lan, 10.1.0.0/16"}))
	if err != nil || !c.IDPAllowPrivate || strings.Join(c.IDPAllowHosts, "|") != "sso.lan|10.1.0.0/16" {
		t.Fatalf("overrides: %+v %v", c, err)
	}
	c, err = loadServer(env(map[string]string{"CON10ER_OAUTH_ALLOW_HOSTS": "mcp-client.lan,10.2.0.5"}))
	if err != nil || strings.Join(c.OAuthAllowHosts, "|") != "mcp-client.lan|10.2.0.5" {
		t.Fatalf("oauth hosts: %+v %v", c.OAuthAllowHosts, err)
	}
	if _, err := loadServer(env(map[string]string{"CON10ER_IDP_ALLOW_PRIVATE": "maybe"})); err == nil {
		t.Fatal("bad bool accepted")
	}
}

func TestTLSPortsSet(t *testing.T) {
	c, err := loadServer(env(nil))
	if err != nil || c.TLSPortsSet || c.TLSPort != 8443 {
		t.Fatalf("default: %v %+v", err, c.TLSPortsSet)
	}
	c, err = loadServer(env(map[string]string{"CON10ER_TLS_PORT": "443"}))
	if err != nil || !c.TLSPortsSet || c.TLSPort != 443 || c.TLSHTTPPort != 80 {
		t.Fatalf("set: %v %v %d %d", err, c.TLSPortsSet, c.TLSPort, c.TLSHTTPPort)
	}
}
