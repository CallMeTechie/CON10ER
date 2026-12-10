//go:build !con10er_insecure_update

package selfupdate

// InsecureAllowed is false in every regular build: the signature check of
// updates cannot be switched off. Only test builds with the build tag
// con10er_insecure_update (end-to-end test of the container update with
// locally built, unsigned images) set it.
const InsecureAllowed = false
