package compose

import (
	"golang.org/x/sys/unix"
)

var errGone = unix.ESRCH // the command has already ended

// limitMemory limits the memory a running process may write to.
func limitMemory(pid int, size uint64) error {
	return unix.Prlimit(pid, unix.RLIMIT_DATA, &unix.Rlimit{Cur: size, Max: size}, nil)
}
