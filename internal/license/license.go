// Package license checks the edition of this installation with ACTIV.8 (M34).
//
// The licence key is validated online at https://activ8.dev; the answer
// carries a token (compact JWS, EdDSA) that is verified here with the
// vendor's public keys (JWKS, fetched and cached, never built in). Features
// come only from the verified token. Without a licence, or once a lapsed
// licence is past its grace period, the Community values apply. Nothing in
// this package stops containers or deletes data: callers only refuse new
// things above a limit and lock Pro functions.
package license

import (
	"slices"
	"strings"
	"time"
)

// LicenseLimits answers what the current edition allows. Other packages
// (tenants, four-eyes approvals) depend on exactly this interface.
//
//nolint:revive // the name is part of the agreed interface
type LicenseLimits interface {
	// Limit is the value of a numeric feature (-1 unlimited, 0 unknown).
	Limit(key string) int
	// Has reports whether a boolean feature is on (numbers: not 0).
	Has(key string) bool
}

// Feature keys of the product con10er in ACTIV.8.
const (
	MaxHosts         = "max_hosts"
	MaxTenants       = "max_tenants"
	TenantIPs        = "tenant_ips"
	SSO              = "sso"
	FourEyes         = "four_eyes"
	MonitoringAlerts = "monitoring_alerts"
	AppCatalogGit    = "app_catalog_git"
	WildcardCerts    = "wildcard_certs"
	CustomBranding   = "custom_branding"
	PrioritySupport  = "priority_support"

	// Scanner modules (0.9.0): a flag per module and its scan quota
	// (-1 unlimited/flat, N the total of the packs bought).
	ScanSecrets      = "scan_secrets"
	ScanConfig       = "scan_config"
	ScanHostCIS      = "scan_host_cis"
	ScanSBOM         = "scan_sbom"
	ScanSecretsQuota = "scan_secrets_quota"
	ScanConfigQuota  = "scan_config_quota"
	ScanHostCISQuota = "scan_host_cis_quota"
	ScanSBOMQuota    = "scan_sbom_quota"

	// Kubernetes check and external scan: one cluster check or one
	// domain check is one scan of the quota.
	ScanK8s           = "scan_k8s"
	ScanK8sQuota      = "scan_k8s_quota"
	ScanExternal      = "scan_external"
	ScanExternalQuota = "scan_external_quota"
)

// Unlimited is the value of a numeric feature without limit.
const Unlimited = -1

// Keys lists the features in display order.
var Keys = []string{MaxHosts, MaxTenants, TenantIPs, SSO, FourEyes, MonitoringAlerts, AppCatalogGit, WildcardCerts,
	CustomBranding, PrioritySupport, ScanSecrets, ScanSecretsQuota, ScanConfig, ScanConfigQuota, ScanHostCIS, ScanHostCISQuota,
	ScanSBOM, ScanSBOMQuota, ScanK8s, ScanK8sQuota, ScanExternal, ScanExternalQuota}

// NumericKeys are the features with a number.
var NumericKeys = []string{MaxHosts, MaxTenants, ScanSecretsQuota, ScanConfigQuota, ScanHostCISQuota, ScanSBOMQuota, ScanK8sQuota,
	ScanExternalQuota}

// IsNumeric reports whether key is a numeric feature.
func IsNumeric(key string) bool { return slices.Contains(NumericKeys, key) }

// Editions.
const (
	EditionCommunity = "community"
	EditionPro       = "pro"
	EditionProvider  = "provider"
	EditionOperator  = "operator"
)

// Values of the vendor in ACTIV.8 (public, not secret).
const (
	DefaultBaseURL = "https://activ8.dev"
	VendorSlug     = "callmetechie"
	Issuer         = "callmetechie.de"
	ProductSlug    = "con10er"
	KeyPrefix      = "CNTR"
)

// Timing.
const (
	// GracePeriod is how long a lapsed licence keeps its features, counted
	// from when it was last confirmed (online check or licence end).
	GracePeriod = 14 * 24 * time.Hour
	// CheckInterval is the time between two online checks.
	CheckInterval = 24 * time.Hour
	// CheckJitter spreads the checks of many installations.
	CheckJitter = 30 * time.Minute
	// RetryInterval is the wait after a failed check (network, 429, 5xx).
	RetryInterval = time.Hour
	// JWKSRefetch is the shortest time between two JWKS fetches for an
	// unknown key ID.
	JWKSRefetch = time.Hour
)

// community holds the values without a licence (plan con10er-community).
var community = map[string]int{MaxHosts: 3, MaxTenants: 1}

// CommunityValue returns the Community value of a feature (numbers as int,
// booleans as 0 or 1).
func CommunityValue(key string) int { return community[key] }

// EditionOfPlan maps a plan slug of ACTIV.8 to an edition.
func EditionOfPlan(plan string) string {
	p := strings.ToLower(plan)
	switch {
	case strings.Contains(p, "operator"):
		return EditionOperator
	case strings.Contains(p, "provider"):
		return EditionProvider
	case strings.Contains(p, "pro"):
		return EditionPro
	default:
		return EditionCommunity
	}
}

// fixed is a LicenseLimits with fixed values (Community, tests).
type fixed map[string]int

func (f fixed) Limit(key string) int { return f[key] }
func (f fixed) Has(key string) bool  { return f[key] != 0 }

// Community returns the limits without a licence.
func Community() LicenseLimits {
	m := fixed{}
	for k, v := range community {
		m[k] = v
	}
	return m
}

// Unrestricted returns limits with everything allowed (tests, development).
func Unrestricted() LicenseLimits {
	m := fixed{}
	for _, k := range Keys {
		m[k] = 1
	}
	for _, k := range NumericKeys {
		m[k] = Unlimited
	}
	return m
}

// With returns limits that take values from m and everything else from base
// (tests, development).
func With(base LicenseLimits, m map[string]int) LicenseLimits {
	out := fixed{}
	for _, k := range Keys {
		out[k] = base.Limit(k)
		if !IsNumeric(k) {
			out[k] = 0
			if base.Has(k) {
				out[k] = 1
			}
		}
	}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// ScanModuleFlags are the flags of the sellable scanner modules.
var ScanModuleFlags = []string{ScanSecrets, ScanConfig, ScanHostCIS, ScanSBOM, ScanK8s, ScanExternal}

// Within reports whether count more items fit into the limit of key
// (used < limit, or unlimited).
func Within(l LicenseLimits, key string, used int) bool {
	n := l.Limit(key)
	return n == Unlimited || used < n
}

// MaskKey shows the first and last group of a key only.
func MaskKey(key string) string {
	parts := strings.Split(key, "-")
	if len(parts) < 3 {
		if len(key) <= 4 {
			return "••••"
		}
		return key[:2] + strings.Repeat("•", len(key)-4) + key[len(key)-2:]
	}
	for i := 2; i < len(parts)-1; i++ {
		parts[i] = strings.Repeat("•", len(parts[i]))
	}
	return strings.Join(parts, "-")
}

// NormalizeKey trims and upper-cases a key and checks its form
// (CNTR-XXXX-…, letters, digits and dashes).
func NormalizeKey(key string) (string, bool) {
	k := strings.ToUpper(strings.TrimSpace(key))
	if len(k) < 9 || len(k) > 64 || !strings.HasPrefix(k, KeyPrefix+"-") {
		return k, false
	}
	for _, r := range k {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' {
			return k, false
		}
	}
	return k, true
}
