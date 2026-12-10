//go:build unix

package backup

import (
	"archive/tar"
	"os"
	"syscall"
)

// diskOwner copies owner, mode and modification time of the local
// directory p into hdr (unchanged if p does not exist).
func diskOwner(p string, hdr *tar.Header) {
	st, err := os.Stat(p)
	if err != nil || !st.IsDir() {
		return
	}
	hdr.Mode, hdr.ModTime = int64(st.Mode().Perm()), st.ModTime()
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		hdr.Uid, hdr.Gid = int(sys.Uid), int(sys.Gid)
	}
}
