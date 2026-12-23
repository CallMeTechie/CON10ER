// Package version holds build metadata. The values are set at build time via
// -ldflags "-X github.com/callmetechie/con10er/internal/version.Version=...".
package version

import "runtime"

var (
	// Version is the release version, e.g. "0.1.0"; release builds set it from the git tag.
	Version = "0.11.0"
	// Commit is the git commit the binary was built from.
	Commit = "unknown"
	// BuildDate is the UTC build time in RFC 3339 format.
	BuildDate = "unknown"
)

// GoVersion returns the Go version the binary was built with.
func GoVersion() string { return runtime.Version() }

// String returns a one-line description, e.g. for --version.
func String() string {
	return Version + " (commit " + Commit + ", built " + BuildDate + ", " + GoVersion() + ")"
}
