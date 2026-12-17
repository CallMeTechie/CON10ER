// Package hoststats samples CPU, memory and disk usage of the host.
//
// It reads /proc, which in a container still describes the whole host for
// CPU and memory. Disk usage is measured for one configurable path.
package hoststats

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Stats is one sample.
type Stats struct {
	CPUPercent       float64 `json:"cpuPercent"`
	MemoryTotalBytes uint64  `json:"memoryTotalBytes"`
	MemoryUsedBytes  uint64  `json:"memoryUsedBytes"`
	DiskTotalBytes   uint64  `json:"diskTotalBytes"`
	DiskUsedBytes    uint64  `json:"diskUsedBytes"`
	Load1            float64 `json:"load1"`
	UptimeSeconds    uint64  `json:"uptimeSeconds"`
	// NetRxBytes and NetTxBytes are the bytes received and sent by all
	// interfaces except loopback since boot (counters; 0 when unknown).
	NetRxBytes uint64    `json:"netRxBytes,omitempty"`
	NetTxBytes uint64    `json:"netTxBytes,omitempty"`
	SampledAt  time.Time `json:"sampledAt"`
}

// Sampler keeps the latest sample up to date.
type Sampler struct {
	ProcDir  string
	DiskPath string

	mu      sync.RWMutex
	last    Stats
	ok      bool
	prevCPU cpuTimes
}

// NewSampler creates a sampler reading procDir (usually /proc) and measuring diskPath.
func NewSampler(procDir, diskPath string) *Sampler {
	return &Sampler{ProcDir: procDir, DiskPath: diskPath}
}

// Run samples every interval until ctx ends.
func (s *Sampler) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		_ = s.Sample()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Latest returns the most recent sample.
func (s *Sampler) Latest() (Stats, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.last, s.ok
}

// Sample takes one sample now. CPU usage is relative to the previous sample.
func (s *Sampler) Sample() error {
	var st Stats
	st.SampledAt = time.Now().UTC()
	cpu, cpuErr := readCPU(s.ProcDir + "/stat")
	s.mu.Lock()
	if cpuErr == nil && s.prevCPU.total > 0 {
		dt := float64(cpu.total - s.prevCPU.total)
		di := float64(cpu.idle - s.prevCPU.idle)
		if dt > 0 {
			st.CPUPercent = clamp(100 * (dt - di) / dt)
		}
	}
	if cpuErr == nil {
		s.prevCPU = cpu
	}
	s.mu.Unlock()

	memErr := readMem(s.ProcDir+"/meminfo", &st)
	if l, err := readFirstFloat(s.ProcDir + "/loadavg"); err == nil {
		st.Load1 = l
	}
	if u, err := readFirstFloat(s.ProcDir + "/uptime"); err == nil {
		st.UptimeSeconds = uint64(u)
	}
	// The network of the host: PID 1 of a mounted host /proc lives in the
	// host's network namespace; /proc/net describes the own namespace.
	for _, p := range []string{s.ProcDir + "/1/net/dev", s.ProcDir + "/net/dev"} {
		if rx, tx, err := readNet(p); err == nil {
			st.NetRxBytes, st.NetTxBytes = rx, tx
			break
		}
	}
	var fs syscall.Statfs_t
	if s.DiskPath != "" && syscall.Statfs(s.DiskPath, &fs) == nil {
		bs := uint64(fs.Bsize) //nolint:gosec // G115: block size is positive
		st.DiskTotalBytes = fs.Blocks * bs
		st.DiskUsedBytes = (fs.Blocks - fs.Bfree) * bs
	}
	err := errors.Join(cpuErr, memErr)
	s.mu.Lock()
	s.last, s.ok = st, err == nil
	s.mu.Unlock()
	return err
}

type cpuTimes struct{ total, idle uint64 }

func readCPU(path string) (cpuTimes, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: fixed proc path
	if err != nil {
		return cpuTimes{}, err
	}
	line, _, _ := bytes.Cut(b, []byte{'\n'})
	f := strings.Fields(string(line))
	if len(f) < 5 || f[0] != "cpu" {
		return cpuTimes{}, errors.New("unexpected /proc/stat format")
	}
	var c cpuTimes
	for i, v := range f[1:] {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return cpuTimes{}, err
		}
		c.total += n
		if i == 3 || i == 4 { // idle, iowait
			c.idle += n
		}
	}
	return c, nil
}

func readMem(path string, st *Stats) error {
	f, err := os.Open(path) //nolint:gosec // G304: fixed proc path
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	vals := map[string]uint64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		n, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		vals[k] = n * 1024
	}
	total, ok := vals["MemTotal"]
	if !ok {
		return errors.New("MemTotal missing")
	}
	avail, ok := vals["MemAvailable"]
	if !ok {
		avail = vals["MemFree"] + vals["Buffers"] + vals["Cached"]
	}
	st.MemoryTotalBytes = total
	if avail < total {
		st.MemoryUsedBytes = total - avail
	}
	return sc.Err()
}

// readNet sums the received and sent bytes of all interfaces except lo.
func readNet(path string) (rx, tx uint64, err error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: fixed proc path
	if err != nil {
		return 0, 0, err
	}
	found := false
	for line := range strings.Lines(string(b)) {
		name, rest, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		r, err1 := strconv.ParseUint(f[0], 10, 64)
		t, err2 := strconv.ParseUint(f[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		rx, tx, found = rx+r, tx+t, true
	}
	if !found {
		return 0, 0, errors.New("no interfaces")
	}
	return rx, tx, nil
}

func readFirstFloat(path string) (float64, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: fixed proc path
	if err != nil {
		return 0, err
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, errors.New("empty")
	}
	return strconv.ParseFloat(f[0], 64)
}

func clamp(v float64) float64 {
	switch {
	case v < 0:
		return 0
	case v > 100:
		return 100
	}
	return float64(int(v*10+0.5)) / 10
}
