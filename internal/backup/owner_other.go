//go:build !unix

package backup

import "archive/tar"

// diskOwner is a no-op where owners are not POSIX.
func diskOwner(string, *tar.Header) {}
