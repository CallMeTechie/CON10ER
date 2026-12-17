package hoststats

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSampler(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "meminfo", "MemTotal:       16000000 kB\nMemFree:  1000 kB\nMemAvailable:    4000000 kB\n")
	write(t, dir, "loadavg", "0.50 0.40 0.30 1/200 1234\n")
	write(t, dir, "uptime", "3600.12 7000.00\n")
	write(t, dir, "stat", "cpu  100 0 100 800 0 0 0 0 0 0\ncpu0 1 1 1 1\n")
	if err := os.MkdirAll(filepath.Join(dir, "net"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "net/dev", "Inter-|   Receive |  Transmit\n face |bytes packets errs drop fifo frame compressed multicast|bytes\n"+
		"    lo: 999 1 0 0 0 0 0 0 999 1 0 0 0 0 0 0\n  eth0: 1000 10 0 0 0 0 0 0 400 5 0 0 0 0 0 0\n  eth1: 24 1 0 0 0 0 0 0 100 1 0 0 0 0 0 0\n")
	s := NewSampler(dir, dir)
	if err := s.Sample(); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "stat", "cpu  150 0 150 900 0 0 0 0 0 0\n")
	if err := s.Sample(); err != nil {
		t.Fatal(err)
	}
	st, ok := s.Latest()
	if !ok || st.CPUPercent != 50 || st.MemoryTotalBytes != 16000000*1024 || st.MemoryUsedBytes != 12000000*1024 ||
		st.Load1 != 0.5 || st.UptimeSeconds != 3600 || st.DiskTotalBytes == 0 || st.NetRxBytes != 1024 || st.NetTxBytes != 500 {
		t.Fatalf("unexpected sample: %+v", st)
	}
}

func TestRealProc(t *testing.T) {
	if _, err := os.Stat("/proc/stat"); err != nil {
		t.Skip("no /proc")
	}
	s := NewSampler("/proc", "/")
	if err := s.Sample(); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.Latest(); st.MemoryTotalBytes == 0 {
		t.Fatal("no memory reading")
	}
}
