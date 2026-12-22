package compose

import (
	"math"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

var errGone = unix.ESRCH // the command has already ended

// serverMemory is what this server has, or its container may use.
func serverMemory() uint64 {
	size := uint64(math.MaxUint64)
	var si unix.Sysinfo_t
	if unix.Sysinfo(&si) == nil {
		size = si.Totalram * uint64(si.Unit)
	}
	if b, err := os.ReadFile("/sys/fs/cgroup/memory.max"); err == nil {
		if n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64); err == nil {
			size = min(size, n)
		}
	}
	return size
}

// limitMemory limits the memory a running process may write to.
func limitMemory(pid int, size uint64) error {
	return unix.Prlimit(pid, unix.RLIMIT_DATA, &unix.Rlimit{Cur: size, Max: size}, nil)
}
