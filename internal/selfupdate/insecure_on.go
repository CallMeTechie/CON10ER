//go:build con10er_insecure_update

package selfupdate

// InsecureAllowed lets CON10ER_UPDATE_INSECURE_SKIP_VERIFY switch off the
// signature check. This file is only compiled with the build tag
// con10er_insecure_update, which no release build (Makefile, Dockerfile,
// release workflow) sets.
const InsecureAllowed = true
