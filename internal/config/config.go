// Package config loads the server configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/supportlink"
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

	// Agents enables remote hosts via con10er-agent (CON10ER_AGENTS, default true).
	Agents bool
	// PublicURL is the address agents and browsers use to reach the server
	// (CON10ER_PUBLIC_URL); empty means "derive from the request".
	PublicURL string
	// AgentImage is shown in enrollment commands (CON10ER_AGENT_IMAGE); empty
	// means the agent image of the server's own version.
	AgentImage string
	// TerminalRecording stores asciicast recordings of container terminals
	// (CON10ER_TERMINAL_RECORDING, default true).
	TerminalRecording bool
	// HostShellMaxSessions limits concurrent host terminals per host
	// (CON10ER_HOST_SHELL_MAX_SESSIONS, default 2).
	HostShellMaxSessions int
	// HostShellMaxDuration ends host terminals after this time
	// (CON10ER_HOST_SHELL_MAX_DURATION, default 60m).
	HostShellMaxDuration time.Duration
	// HostShellIdleTimeout ends host terminals without input
	// (CON10ER_HOST_SHELL_IDLE_TIMEOUT, default 15m).
	HostShellIdleTimeout time.Duration

	// ComposeBinary is the docker-compose executable (CON10ER_COMPOSE_BINARY);
	// empty means search the usual places.
	ComposeBinary string
	// DockerCLI is the docker command line client for Swarm stacks
	// (CON10ER_DOCKER_CLI); empty means search the usual places.
	DockerCLI string
	// StacksHostDir is where relative paths in Compose files point to on the
	// target host: <dir>/<stack> (CON10ER_STACKS_HOST_DIR).
	StacksHostDir string
	// SecretKey (base64, 32 bytes) encrypts stack secrets (CON10ER_SECRET_KEY);
	// empty means <DataDir>/secret.key, created on first start.
	SecretKey string `json:"-"`
	// GitAllowPrivate permits Git repositories on hosts in private, loopback
	// or link-local networks (CON10ER_GIT_ALLOW_PRIVATE, default false).
	GitAllowPrivate bool
	// GitHubAPIURL is the GitHub API of the assistant's GitHub tools
	// (CON10ER_GITHUB_API_URL, default https://api.github.com).
	GitHubAPIURL string
	// GitPolling enables the Git poller (CON10ER_GIT_POLLING, default true).
	GitPolling bool

	// FilesReadOnly forbids every change through the file browser
	// (CON10ER_FILES_READ_ONLY, default false).
	FilesReadOnly bool
	// FilesMaxUpload caps one upload request in bytes (CON10ER_FILES_MAX_UPLOAD,
	// default 512MiB; plain bytes or with KiB/MiB/GiB).
	FilesMaxUpload int64
	// FilesHelperImage is the image of the short-lived helper containers that
	// open volumes (CON10ER_FILES_HELPER_IMAGE, default busybox:1.37).
	FilesHelperImage string
	// PortProbeDisabled switches the probe container of the port check off
	// (CON10ER_PORT_PROBE=off, default on): ports no container holds are
	// then reported as unknown.
	PortProbeDisabled bool
	// Cloud switches on CON10ER Cloud: the cloud API for the shop, cloud
	// tenants and their lifecycle (CON10ER_CLOUD=on, default off).
	Cloud bool
	// Jobs enables the job runner and scheduler (CON10ER_JOBS, default true).
	Jobs bool
	// JobWorkers is the number of jobs run at the same time
	// (CON10ER_JOB_WORKERS, default 4).
	JobWorkers int
	// JobRetentionDays deletes finished jobs after this many days
	// (CON10ER_JOB_RETENTION_DAYS, default 30, 0 keeps them).
	JobRetentionDays int
	// ScanRetentionDays deletes scan results after this many days; the
	// newest result per image is kept (CON10ER_SCAN_RETENTION_DAYS, default 90).
	ScanRetentionDays int
	// Scanner is the default vulnerability scanner, grype or trivy
	// (CON10ER_SCANNER, default grype).
	Scanner string
	// ScannerGrypeImage and ScannerTrivyImage override the scanner images
	// (CON10ER_SCANNER_GRYPE_IMAGE, CON10ER_SCANNER_TRIVY_IMAGE).
	ScannerGrypeImage string
	ScannerTrivyImage string
	// NotifyAllowPrivate permits notification targets in private networks
	// (CON10ER_NOTIFY_ALLOW_PRIVATE, default false).
	NotifyAllowPrivate bool
	// NotifyAllowHosts are always-allowed notification targets
	// (CON10ER_NOTIFY_ALLOW_HOSTS, comma separated hosts, IPs or CIDRs).
	NotifyAllowHosts []string
	// RegistryAllowPrivate permits update checks against registries in
	// private networks (CON10ER_REGISTRY_ALLOW_PRIVATE, default false).
	RegistryAllowPrivate bool
	// RegistryAllowHosts are always-allowed registries
	// (CON10ER_REGISTRY_ALLOW_HOSTS).
	RegistryAllowHosts []string
	// RegistryPlainHTTP are registries (host[:port]) reached over http
	// (CON10ER_REGISTRY_PLAIN_HTTP).
	RegistryPlainHTTP []string
	// IDPAllowPrivate permits identity providers (OIDC, LDAP) in private
	// networks (CON10ER_IDP_ALLOW_PRIVATE, default false).
	IDPAllowPrivate bool
	// IDPAllowHosts are always-allowed identity provider hosts
	// (CON10ER_IDP_ALLOW_HOSTS, comma separated hosts, IPs or CIDRs).
	IDPAllowHosts []string
	// OAuthAllowHosts are hosts whose Client ID Metadata Documents may be
	// fetched even on internal addresses (CON10ER_OAUTH_ALLOW_HOSTS, comma
	// separated hosts, IPs or CIDRs). Without it only public addresses.
	OAuthAllowHosts []string
	// ResticImage is the restic image started on the hosts for backups
	// (CON10ER_RESTIC_IMAGE, default restic/restic:0.18.1).
	ResticImage string
	// PGDumpImage is the image whose pg_dump backs up a PostgreSQL database
	// (CON10ER_PG_DUMP_IMAGE, default postgres:<server major>-alpine).
	PGDumpImage string
	// BackupAllowPrivate permits S3 and REST backup targets in private
	// networks (CON10ER_BACKUP_ALLOW_PRIVATE, default false).
	BackupAllowPrivate bool
	// BackupAllowHosts are always-allowed backup target hosts
	// (CON10ER_BACKUP_ALLOW_HOSTS, comma separated hosts, IPs or CIDRs).
	BackupAllowHosts []string
	// AssistantAllowPrivate permits a chat model provider in a private
	// network, e.g. a local gateway (CON10ER_ASSISTANT_ALLOW_PRIVATE,
	// default false).
	AssistantAllowPrivate bool
	// AssistantAllowHosts are always-allowed provider hosts
	// (CON10ER_ASSISTANT_ALLOW_HOSTS, comma separated hosts, IPs or CIDRs).
	AssistantAllowHosts []string
	// MCPRateLimit is the number of MCP requests per minute and API token
	// (CON10ER_MCP_RATE_LIMIT, default 120).
	MCPRateLimit int
	// AssistantRetentionDays deletes chat conversations not used for this
	// many days (CON10ER_ASSISTANT_RETENTION_DAYS, default 90, 0 keeps them).
	AssistantRetentionDays int

	// TLSMode switches HTTPS in the server on and fixes the TLS settings
	// (CON10ER_TLS_MODE: off, custom or acme). Empty: the settings come
	// from the web interface (database).
	TLSMode string
	// TLSPort is the HTTPS port (CON10ER_TLS_PORT, default 8443).
	TLSPort int
	// TLSHTTPPort serves the redirect and the ACME challenge
	// (CON10ER_TLS_HTTP_PORT, default 80, 0 = none).
	TLSHTTPPort int
	// TLSPortsSet reports that CON10ER_TLS_PORT or CON10ER_TLS_HTTP_PORT is
	// set. Without CON10ER_TLS_MODE they are then the defaults of the
	// settings in the web interface (e.g. 443 when the server shares the
	// ports 80/443 with CON10ER Edge, see install.sh --edge).
	TLSPortsSet bool
	// TLSRedirect answers plain HTTP with 308 to HTTPS (CON10ER_TLS_REDIRECT, default true).
	TLSRedirect bool
	// TLSHSTS sends Strict-Transport-Security (CON10ER_TLS_HSTS, default false).
	TLSHSTS bool
	// TLSCertFile and TLSKeyFile are the PEM files of mode custom
	// (CON10ER_TLS_CERT_FILE, CON10ER_TLS_KEY_FILE); re-read when they change.
	TLSCertFile string
	TLSKeyFile  string
	// TLSACMEDomains, TLSACMEEmail and TLSACMEDirectory configure mode acme
	// (CON10ER_TLS_ACME_DOMAINS comma separated, CON10ER_TLS_ACME_EMAIL,
	// CON10ER_TLS_ACME_DIRECTORY: production, staging or an https URL).
	TLSACMEDomains   []string
	TLSACMEEmail     string
	TLSACMEDirectory string
	// TLSACMECAFile adds trusted roots for the ACME server, e.g. a private
	// CA (CON10ER_TLS_ACME_CA_FILE).
	TLSACMECAFile string

	// UpdateCheck allows the update check against GitHub releases
	// (CON10ER_UPDATE_CHECK, default true).
	UpdateCheck bool

	// LicenseURL is the base URL of ACTIV.8 for the licence check
	// (CON10ER_LICENSE_URL, default https://activ8.dev).
	LicenseURL string

	// ShopURL is the shop where licences are bought and managed: "Upgrade"
	// and "Abo verwalten" of the licence page lead there
	// (CON10ER_SHOP_URL, default https://con10er.com).
	ShopURL string

	// AppCatalogURL serves newer versions of the official app catalog as
	// signed JSON bundle (CON10ER_APP_CATALOG_URL, default none: the
	// catalog shipped with CON10ER).
	AppCatalogURL string

	// VendorSupportURL is the shop whose support API takes support requests
	// the operator hands to the vendor (CON10ER_VENDOR_SUPPORT_URL, default
	// https://con10er.com).
	VendorSupportURL string

	// ExternalScanURL is the vendor's scanning service of the external scan
	// (CON10ER_EXTERNAL_SCAN_URL, default
	// https://con10er.com/api/scan/external/v1).
	ExternalScanURL string

	// SupportRelayURL is the vendor's relay for remote support, which the
	// server dials out to when an administrator grants it
	// (CON10ER_SUPPORT_RELAY_URL, default https://support.con10er.com).
	SupportRelayURL string
	// SupportVendorKeys are the shop's public keys for vendor tokens
	// (CON10ER_SUPPORT_VENDOR_KEYS, comma-separated ed25519:<base64>;
	// default: the keys built into the release).
	SupportVendorKeys string

	// GatewayImage overrides the image of the GateControl gateway on the
	// hosts (CON10ER_GATEWAY_IMAGE, default pinned by CON10ER).
	GatewayImage string
	// ProxyUIUpstream is host:port where the gateways reach this server's
	// web interface (CON10ER_PROXY_UI_UPSTREAM; empty: detect).
	ProxyUIUpstream string
	// DNSDisabled switches the built-in DNS server off (CON10ER_DNS=off,
	// default auto: it listens while an authoritative zone exists).
	DNSDisabled bool
	// DNSListen is the address of the DNS server (CON10ER_DNS_LISTEN,
	// default :53, UDP and TCP).
	DNSListen string
	// EdgeHTTPAddr and EdgeHTTPSAddr are the ports of CON10ER Edge (M30;
	// CON10ER_EDGE_HTTP_ADDR, default :80, CON10ER_EDGE_HTTPS_ADDR, default
	// :443). Without a host Edge binds the server and tenant addresses; with
	// one it binds only that address for the server.
	EdgeHTTPAddr  string
	EdgeHTTPSAddr string
	// EdgeACMEDirectory fixes the ACME server of Edge
	// (CON10ER_EDGE_ACME_DIRECTORY: production, staging or an https URL,
	// e.g. Pebble; empty: the setting in the interface).
	EdgeACMEDirectory string
	// EdgeKubeAgentImage is the image of the Edge agent CON10ER deploys into
	// Kubernetes clusters (CON10ER_EDGE_KUBE_AGENT_IMAGE; empty: the agent
	// image of this version, M31).
	EdgeKubeAgentImage string
	// EdgeServerIPs are the server addresses Edge binds when tenants have
	// own addresses (CON10ER_EDGE_SERVER_IPS, comma separated; empty: all
	// addresses of the server's interfaces that belong to no tenant).
	EdgeServerIPs []string
	// UpdateInsecureSkipVerify and UpdateAPIURL exist for the end-to-end
	// test of the self-update; they only take effect in test builds
	// (build tag con10er_insecure_update).
	UpdateInsecureSkipVerify bool
	UpdateAPIURL             string
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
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
		ListenAddr:    get("CON10ER_LISTEN", ":8080"),
		DataDir:       get("CON10ER_DATA_DIR", "./data"),
		DBDriver:      strings.ToLower(get("CON10ER_DB_DRIVER", DriverSQLite)),
		DBDSN:         get("CON10ER_DB_DSN", ""),
		LogFormat:     strings.ToLower(get("CON10ER_LOG_FORMAT", "json")),
		DockerHost:    get("CON10ER_DOCKER_HOST", "unix:///var/run/docker.sock"),
		CookieSecure:  strings.ToLower(get("CON10ER_COOKIE_SECURE", "auto")),
		PublicURL:     strings.TrimRight(get("CON10ER_PUBLIC_URL", ""), "/"),
		AgentImage:    get("CON10ER_AGENT_IMAGE", ""),
		ComposeBinary: get("CON10ER_COMPOSE_BINARY", ""),
		DockerCLI:     get("CON10ER_DOCKER_CLI", ""),
		StacksHostDir: get("CON10ER_STACKS_HOST_DIR", "/opt/con10er/stacks"),
		SecretKey:     getenv("CON10ER_SECRET_KEY"),

		FilesHelperImage: get("CON10ER_FILES_HELPER_IMAGE", "busybox:1.37"),
	}

	var errs []error

	var err error
	if c.LocalDocker, err = strconv.ParseBool(get("CON10ER_LOCAL_DOCKER", "true")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_LOCAL_DOCKER: %w", err))
	}
	if c.Agents, err = strconv.ParseBool(get("CON10ER_AGENTS", "true")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_AGENTS: %w", err))
	}
	if c.TerminalRecording, err = strconv.ParseBool(get("CON10ER_TERMINAL_RECORDING", "true")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_TERMINAL_RECORDING: %w", err))
	}
	c.GitHubAPIURL = strings.TrimRight(get("CON10ER_GITHUB_API_URL", "https://api.github.com"), "/")
	if u, perr := url.Parse(c.GitHubAPIURL); perr != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		errs = append(errs, fmt.Errorf("CON10ER_GITHUB_API_URL: expected an http(s) URL, got %q", c.GitHubAPIURL))
	}
	if c.GitAllowPrivate, err = strconv.ParseBool(get("CON10ER_GIT_ALLOW_PRIVATE", "false")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_GIT_ALLOW_PRIVATE: %w", err))
	}
	if c.GitPolling, err = strconv.ParseBool(get("CON10ER_GIT_POLLING", "true")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_GIT_POLLING: %w", err))
	}
	if c.FilesReadOnly, err = strconv.ParseBool(get("CON10ER_FILES_READ_ONLY", "false")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_FILES_READ_ONLY: %w", err))
	}
	switch v := strings.ToLower(get("CON10ER_PORT_PROBE", "on")); v {
	case "on", "true":
	case "off", "false":
		c.PortProbeDisabled = true
	default:
		errs = append(errs, fmt.Errorf("CON10ER_PORT_PROBE: must be on or off, got %q", v))
	}
	if c.FilesMaxUpload, err = ParseBytes(get("CON10ER_FILES_MAX_UPLOAD", "512MiB")); err != nil || c.FilesMaxUpload <= 0 {
		errs = append(errs, fmt.Errorf("CON10ER_FILES_MAX_UPLOAD: must be a positive size such as 512MiB"))
	}
	switch v := strings.ToLower(strings.TrimSpace(get("CON10ER_CLOUD", "off"))); v {
	case "on", "true":
		c.Cloud = true
	case "off", "false", "":
	default:
		errs = append(errs, fmt.Errorf("CON10ER_CLOUD: must be on or off, got %q", v))
	}
	if c.Jobs, err = strconv.ParseBool(get("CON10ER_JOBS", "true")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_JOBS: %w", err))
	}
	if c.JobWorkers, err = strconv.Atoi(get("CON10ER_JOB_WORKERS", "4")); err != nil || c.JobWorkers < 1 || c.JobWorkers > 64 {
		errs = append(errs, fmt.Errorf("CON10ER_JOB_WORKERS: must be a number from 1 to 64"))
	}
	if c.JobRetentionDays, err = strconv.Atoi(get("CON10ER_JOB_RETENTION_DAYS", "30")); err != nil || c.JobRetentionDays < 0 {
		errs = append(errs, fmt.Errorf("CON10ER_JOB_RETENTION_DAYS: must be a number >= 0"))
	}
	if c.ScanRetentionDays, err = strconv.Atoi(get("CON10ER_SCAN_RETENTION_DAYS", "90")); err != nil || c.ScanRetentionDays < 0 {
		errs = append(errs, fmt.Errorf("CON10ER_SCAN_RETENTION_DAYS: must be a number >= 0"))
	}
	c.Scanner = strings.ToLower(get("CON10ER_SCANNER", "grype"))
	if c.Scanner != "grype" && c.Scanner != "trivy" {
		errs = append(errs, fmt.Errorf("CON10ER_SCANNER: must be grype or trivy, got %q", c.Scanner))
	}
	c.ScannerGrypeImage = get("CON10ER_SCANNER_GRYPE_IMAGE", "")
	c.ScannerTrivyImage = get("CON10ER_SCANNER_TRIVY_IMAGE", "")
	if c.NotifyAllowPrivate, err = strconv.ParseBool(get("CON10ER_NOTIFY_ALLOW_PRIVATE", "false")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_NOTIFY_ALLOW_PRIVATE: %w", err))
	}
	c.NotifyAllowHosts = splitList(get("CON10ER_NOTIFY_ALLOW_HOSTS", ""))
	if c.RegistryAllowPrivate, err = strconv.ParseBool(get("CON10ER_REGISTRY_ALLOW_PRIVATE", "false")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_REGISTRY_ALLOW_PRIVATE: %w", err))
	}
	c.RegistryAllowHosts = splitList(get("CON10ER_REGISTRY_ALLOW_HOSTS", ""))
	c.RegistryPlainHTTP = splitList(get("CON10ER_REGISTRY_PLAIN_HTTP", ""))
	if c.IDPAllowPrivate, err = strconv.ParseBool(get("CON10ER_IDP_ALLOW_PRIVATE", "false")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_IDP_ALLOW_PRIVATE: %w", err))
	}
	c.IDPAllowHosts = splitList(get("CON10ER_IDP_ALLOW_HOSTS", ""))
	c.OAuthAllowHosts = splitList(get("CON10ER_OAUTH_ALLOW_HOSTS", ""))
	c.ResticImage = get("CON10ER_RESTIC_IMAGE", "restic/restic:0.18.1")
	c.PGDumpImage = get("CON10ER_PG_DUMP_IMAGE", "")
	if c.BackupAllowPrivate, err = strconv.ParseBool(get("CON10ER_BACKUP_ALLOW_PRIVATE", "false")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_BACKUP_ALLOW_PRIVATE: %w", err))
	}
	c.BackupAllowHosts = splitList(get("CON10ER_BACKUP_ALLOW_HOSTS", ""))
	if c.AssistantAllowPrivate, err = strconv.ParseBool(get("CON10ER_ASSISTANT_ALLOW_PRIVATE", "false")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_ASSISTANT_ALLOW_PRIVATE: %w", err))
	}
	c.AssistantAllowHosts = splitList(get("CON10ER_ASSISTANT_ALLOW_HOSTS", ""))
	if c.MCPRateLimit, err = strconv.Atoi(get("CON10ER_MCP_RATE_LIMIT", "120")); err != nil || c.MCPRateLimit < 1 {
		errs = append(errs, fmt.Errorf("CON10ER_MCP_RATE_LIMIT: must be a number >= 1"))
	}
	if c.AssistantRetentionDays, err = strconv.Atoi(get("CON10ER_ASSISTANT_RETENTION_DAYS", "90")); err != nil || c.AssistantRetentionDays < 0 {
		errs = append(errs, fmt.Errorf("CON10ER_ASSISTANT_RETENTION_DAYS: must be a number >= 0"))
	}
	c.TLSMode = strings.ToLower(get("CON10ER_TLS_MODE", ""))
	switch c.TLSMode {
	case "", "off", "custom", "acme":
	default:
		errs = append(errs, fmt.Errorf("CON10ER_TLS_MODE: must be off, custom or acme, got %q", c.TLSMode))
	}
	if c.TLSPort, err = strconv.Atoi(get("CON10ER_TLS_PORT", "8443")); err != nil || c.TLSPort < 1 || c.TLSPort > 65535 {
		errs = append(errs, fmt.Errorf("CON10ER_TLS_PORT: must be a port number"))
	}
	c.TLSPortsSet = strings.TrimSpace(getenv("CON10ER_TLS_PORT")) != "" || strings.TrimSpace(getenv("CON10ER_TLS_HTTP_PORT")) != ""
	if c.TLSHTTPPort, err = strconv.Atoi(get("CON10ER_TLS_HTTP_PORT", "80")); err != nil || c.TLSHTTPPort < 0 || c.TLSHTTPPort > 65535 {
		errs = append(errs, fmt.Errorf("CON10ER_TLS_HTTP_PORT: must be a port number or 0"))
	}
	if c.TLSRedirect, err = strconv.ParseBool(get("CON10ER_TLS_REDIRECT", "true")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_TLS_REDIRECT: %w", err))
	}
	if c.TLSHSTS, err = strconv.ParseBool(get("CON10ER_TLS_HSTS", "false")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_TLS_HSTS: %w", err))
	}
	c.TLSCertFile = get("CON10ER_TLS_CERT_FILE", "")
	c.TLSKeyFile = get("CON10ER_TLS_KEY_FILE", "")
	c.TLSACMEDomains = splitList(get("CON10ER_TLS_ACME_DOMAINS", ""))
	c.TLSACMEEmail = get("CON10ER_TLS_ACME_EMAIL", "")
	c.TLSACMEDirectory = get("CON10ER_TLS_ACME_DIRECTORY", "production")
	c.TLSACMECAFile = get("CON10ER_TLS_ACME_CA_FILE", "")
	c.GatewayImage = get("CON10ER_GATEWAY_IMAGE", "")
	c.ProxyUIUpstream = get("CON10ER_PROXY_UI_UPSTREAM", "")
	switch dnsMode := strings.ToLower(get("CON10ER_DNS", "auto")); dnsMode {
	case "auto", "on", "true":
	case "off", "false":
		c.DNSDisabled = true
	default:
		errs = append(errs, fmt.Errorf("CON10ER_DNS: must be auto or off, got %q", dnsMode))
	}
	c.EdgeHTTPAddr = get("CON10ER_EDGE_HTTP_ADDR", ":80")
	c.EdgeHTTPSAddr = get("CON10ER_EDGE_HTTPS_ADDR", ":443")
	for name, v := range map[string]string{"CON10ER_EDGE_HTTP_ADDR": c.EdgeHTTPAddr, "CON10ER_EDGE_HTTPS_ADDR": c.EdgeHTTPSAddr} {
		if _, p, err := net.SplitHostPort(v); err != nil || p == "" || p == "0" {
			errs = append(errs, fmt.Errorf("%s: must be host:port such as :443, got %q", name, v))
		}
	}
	c.EdgeACMEDirectory = get("CON10ER_EDGE_ACME_DIRECTORY", "")
	c.EdgeKubeAgentImage = get("CON10ER_EDGE_KUBE_AGENT_IMAGE", "")
	switch d := c.EdgeACMEDirectory; {
	case d == "", d == "production", d == "staging", strings.HasPrefix(d, "https://"):
	default:
		errs = append(errs, fmt.Errorf("CON10ER_EDGE_ACME_DIRECTORY: must be production, staging or an https URL, got %q", d))
	}
	c.EdgeServerIPs = splitList(get("CON10ER_EDGE_SERVER_IPS", ""))
	c.DNSListen = get("CON10ER_DNS_LISTEN", ":53")
	if _, _, err := net.SplitHostPort(c.DNSListen); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_DNS_LISTEN: must be host:port such as :53, got %q", c.DNSListen))
	}
	if c.UpdateCheck, err = strconv.ParseBool(get("CON10ER_UPDATE_CHECK", "true")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_UPDATE_CHECK: %w", err))
	}
	if c.UpdateInsecureSkipVerify, err = strconv.ParseBool(get("CON10ER_UPDATE_INSECURE_SKIP_VERIFY", "false")); err != nil {
		errs = append(errs, fmt.Errorf("CON10ER_UPDATE_INSECURE_SKIP_VERIFY: %w", err))
	}
	c.UpdateAPIURL = get("CON10ER_UPDATE_API_URL", "")
	c.LicenseURL = strings.TrimRight(get("CON10ER_LICENSE_URL", "https://activ8.dev"), "/")
	if u, perr := url.Parse(c.LicenseURL); perr != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		errs = append(errs, fmt.Errorf("CON10ER_LICENSE_URL: must be an http(s) URL, got %q", c.LicenseURL))
	}
	c.ShopURL = strings.TrimRight(get("CON10ER_SHOP_URL", "https://con10er.com"), "/")
	if u, perr := url.Parse(c.ShopURL); perr != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		errs = append(errs, fmt.Errorf("CON10ER_SHOP_URL: must be an http(s) URL, got %q", c.ShopURL))
	}
	c.VendorSupportURL = strings.TrimRight(get("CON10ER_VENDOR_SUPPORT_URL", "https://con10er.com"), "/")
	if u, perr := url.Parse(c.VendorSupportURL); perr != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") {
		errs = append(errs, fmt.Errorf("CON10ER_VENDOR_SUPPORT_URL: must be an http(s) URL without path, got %q", c.VendorSupportURL))
	}
	c.ExternalScanURL = strings.TrimRight(get("CON10ER_EXTERNAL_SCAN_URL", "https://con10er.com/api/scan/external/v1"), "/")
	if u, perr := url.Parse(c.ExternalScanURL); perr != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		errs = append(errs, fmt.Errorf("CON10ER_EXTERNAL_SCAN_URL: must be an http(s) URL, got %q", c.ExternalScanURL))
	}
	c.SupportRelayURL = strings.TrimRight(get("CON10ER_SUPPORT_RELAY_URL", "https://support.con10er.com"), "/")
	if u, perr := url.Parse(c.SupportRelayURL); perr != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") {
		errs = append(errs, fmt.Errorf("CON10ER_SUPPORT_RELAY_URL: must be an http(s) URL without path, got %q", c.SupportRelayURL))
	}
	c.SupportVendorKeys = get("CON10ER_SUPPORT_VENDOR_KEYS", supportlink.DefaultVendorKeys)
	if _, perr := supportlink.ParseKeys(c.SupportVendorKeys); perr != nil {
		errs = append(errs, fmt.Errorf("CON10ER_SUPPORT_VENDOR_KEYS: %w", perr))
	}
	c.AppCatalogURL = get("CON10ER_APP_CATALOG_URL", "")
	if c.AppCatalogURL != "" {
		if u, perr := url.Parse(c.AppCatalogURL); perr != nil || u.Scheme != "https" || u.Host == "" {
			errs = append(errs, fmt.Errorf("CON10ER_APP_CATALOG_URL: must be an https URL, got %q", c.AppCatalogURL))
		}
	}
	if c.PublicURL != "" && !strings.HasPrefix(c.PublicURL, "https://") && !strings.HasPrefix(c.PublicURL, "http://") {
		errs = append(errs, fmt.Errorf("CON10ER_PUBLIC_URL: must start with http:// or https://"))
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
	if c.HostShellMaxSessions, err = strconv.Atoi(get("CON10ER_HOST_SHELL_MAX_SESSIONS", "2")); err != nil || c.HostShellMaxSessions < 1 {
		errs = append(errs, fmt.Errorf("CON10ER_HOST_SHELL_MAX_SESSIONS: must be a positive number"))
	}
	if c.HostShellMaxDuration, err = time.ParseDuration(get("CON10ER_HOST_SHELL_MAX_DURATION", "60m")); err != nil || c.HostShellMaxDuration <= 0 {
		errs = append(errs, fmt.Errorf("CON10ER_HOST_SHELL_MAX_DURATION: invalid duration"))
	}
	if c.HostShellIdleTimeout, err = time.ParseDuration(get("CON10ER_HOST_SHELL_IDLE_TIMEOUT", "15m")); err != nil || c.HostShellIdleTimeout <= 0 {
		errs = append(errs, fmt.Errorf("CON10ER_HOST_SHELL_IDLE_TIMEOUT: invalid duration"))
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

// ParseBytes reads a size such as "1048576", "512MiB", "2 GiB" or "64k".
// Units are binary (K/KB/KiB = 1024).
func ParseBytes(v string) (int64, error) {
	v = strings.TrimSpace(v)
	i := len(v)
	for i > 0 && (v[i-1] < '0' || v[i-1] > '9') {
		i--
	}
	num, unit := strings.TrimSpace(v[:i]), strings.ToLower(strings.TrimSpace(v[i:]))
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid size %q", v)
	}
	shift := 0
	switch unit {
	case "", "b":
	case "k", "kb", "kib":
		shift = 10
	case "m", "mb", "mib":
		shift = 20
	case "g", "gb", "gib":
		shift = 30
	default:
		return 0, fmt.Errorf("invalid size unit %q", unit)
	}
	if n > (1<<62)>>shift {
		return 0, fmt.Errorf("size %q too large", v)
	}
	return n << shift, nil
}
