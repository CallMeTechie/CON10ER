// Package scanmods holds the sellable scanner modules of CON10ER (0.9.0):
// the secret scan, the configuration check of compose stacks, the host
// check after the CIS Docker Benchmark, the SBOM with a licence
// overview and the Kubernetes check of a cluster (the external scan of
// domains lives in package extscan). The image vulnerability scan (package scan) stays the base
// module and is always included.
//
// The engines in this package are pure: they get the content (compose
// files, scanner output, facts of a host) and return findings. Running the
// short-lived scanner containers, storing results and counting scans
// against the quota of the licence and the bookings of tenants is the
// server's job; Gate decides whether a scan may run and how it counts.
package scanmods

import (
	"slices"
	"strings"

	"github.com/callmetechie/con10er/internal/license"
)

// Module keys.
const (
	Images     = "images"
	Secrets    = "secrets"
	Config     = "config"
	Host       = "host"
	SBOM       = "sbom"
	Kubernetes = "kubernetes"
	External   = "external"
)

// Paid are the modules that need the licence and a booking, in display order.
var Paid = []string{Secrets, Config, Host, SBOM, Kubernetes, External}

// Soon are announced modules that are not built yet.
var Soon = []string{}

// All lists every module in display order.
var All = []string{Images, Secrets, Config, Host, SBOM, Kubernetes, External}

// IsPaid reports whether m is a sellable module.
func IsPaid(m string) bool { return slices.Contains(Paid, m) }

// Valid reports whether m is a known module (paid or base).
func Valid(m string) bool { return m == Images || IsPaid(m) }

// LicenceFlag is the feature that enables a module in the licence.
func LicenceFlag(m string) string {
	switch m {
	case Secrets:
		return license.ScanSecrets
	case Config:
		return license.ScanConfig
	case Host:
		return license.ScanHostCIS
	case SBOM:
		return license.ScanSBOM
	case Kubernetes:
		return license.ScanK8s
	case External:
		return license.ScanExternal
	}
	return ""
}

// QuotaKey is the feature with the scan quota of a module.
func QuotaKey(m string) string {
	switch m {
	case Secrets:
		return license.ScanSecretsQuota
	case Config:
		return license.ScanConfigQuota
	case Host:
		return license.ScanHostCISQuota
	case SBOM:
		return license.ScanSBOMQuota
	case Kubernetes:
		return license.ScanK8sQuota
	case External:
		return license.ScanExternalQuota
	}
	return ""
}

// Name returns the German name of a module.
func Name(m string) string {
	switch m {
	case Images:
		return "Image-Schwachstellen"
	case Secrets:
		return "Secret-Scan"
	case Config:
		return "Konfigurations-Prüfung"
	case Host:
		return "Host-Check"
	case SBOM:
		return "SBOM & Lizenzen"
	case Kubernetes:
		return "Kubernetes-Prüfung"
	case External:
		return "Externer Scan"
	}
	return m
}

// Target kinds of a module run.
const (
	TargetStack = "stack"
	TargetImage = "image"
	TargetHost  = "host"
	// TargetCluster is a Kubernetes environment (module kubernetes).
	TargetCluster = "cluster"
)

// Sources of a scan.
const (
	SourceManual    = "manual"
	SourceDeploy    = "deploy"
	SourceSchedule  = "schedule"
	SourceAssistant = "assistant"
)

// Severities of module findings, highest first.
const (
	SevCritical = "critical"
	SevHigh     = "high"
	SevMedium   = "medium"
	SevLow      = "low"
	SevInfo     = "info"
)

// Rank orders severities: info 1 … critical 5 (unknown 0).
func Rank(sev string) int {
	switch strings.ToLower(sev) {
	case SevCritical:
		return 5
	case SevHigh:
		return 4
	case SevMedium:
		return 3
	case SevLow:
		return 2
	case SevInfo, "negligible":
		return 1
	}
	return 0
}

// Counts are findings per severity.
type Counts struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	Info     int `json:"info"`
}

// Add counts one finding.
func (c *Counts) Add(sev string) {
	switch Rank(sev) {
	case 5:
		c.Critical++
	case 4:
		c.High++
	case 3:
		c.Medium++
	case 2:
		c.Low++
	default:
		c.Info++
	}
}

// Total is the number of findings.
func (c Counts) Total() int { return c.Critical + c.High + c.Medium + c.Low + c.Info }

// Finding is a finding of the secret scan, the configuration check or the
// host check.
type Finding struct {
	RuleID   string `json:"ruleId"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	// Result of a host check: pass, warn, fail, info, na.
	Result  string `json:"result,omitempty"`
	Section string `json:"section,omitempty"`
	// Service of a stack, or the image of a secret.
	Service string `json:"service,omitempty"`
	// Location is the file (compose.yaml, .env, a path in the image) or
	// the setting.
	Location string `json:"location,omitempty"`
	Line     int    `json:"line,omitempty"`
	// Fingerprint identifies the same finding across runs.
	Fingerprint string `json:"fingerprint,omitempty"`
	Detail      Detail `json:"detail"`
}

// Detail carries what a finding page shows.
type Detail struct {
	// Why explains the risk.
	Why string `json:"why,omitempty"`
	// Fix explains the correction in words.
	Fix string `json:"fix,omitempty"`
	// Variable is the environment variable of a secret.
	Variable string `json:"variable,omitempty"`
	// Masked shows a secret: start, dots, end (never the value).
	Masked string `json:"masked,omitempty"`
	// Length of the secret value.
	Length int `json:"length,omitempty"`
	// Kind of secret (password, private key, token …).
	Kind string `json:"kind,omitempty"`
	// Layer of an image secret (created by).
	Layer string `json:"layer,omitempty"`
	// Before and After are a suggested change of lines (config, secrets,
	// host: daemon.json).
	Before []string `json:"before,omitempty"`
	After  []string `json:"after,omitempty"`
	// Value is the found value of a setting (never a secret).
	Value string `json:"value,omitempty"`
	// Automated is false for host checks that need a manual review.
	Automated *bool `json:"automated,omitempty"`
	// Object is the Kubernetes object of a finding of the Kubernetes check.
	Object *ObjectRef `json:"object,omitempty"`
	// Affected is the number of pods or objects a Kubernetes finding covers.
	Affected int `json:"affected,omitempty"`
	// Manifest is a suggested fix as a Kubernetes manifest (applied only
	// through the manifest apply with approval); Patch is a fix that is a
	// change of the object (shown as YAML, applied by hand).
	Manifest     string `json:"manifest,omitempty"`
	ManifestName string `json:"manifestName,omitempty"`
	Patch        string `json:"patch,omitempty"`
}

// ObjectRef names a Kubernetes object.
type ObjectRef struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
}
