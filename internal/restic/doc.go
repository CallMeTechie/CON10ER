// Package restic drives the restic backup program.
//
// It builds repository strings and environments for the supported backends,
// runs restic as a child process with JSON output and parses what it prints.
// Secrets never appear in the argument list: they are handed over through
// the environment, and every error text is redacted before it leaves the
// package.
//
// The package targets restic 0.17 or newer (JSON output for check and
// restore, the exit codes 10, 11 and 12 and RESTIC_REST_USERNAME /
// RESTIC_REST_PASSWORD were added there). Older versions mostly work; their
// errors are recognised by message text where possible.
package restic
