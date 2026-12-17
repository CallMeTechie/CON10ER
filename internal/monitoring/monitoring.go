// Package monitoring holds the logic of M32 that does not need the server:
// the resolutions of the stored history and the ranges of queries, the
// alert state machine with quiet hours and escalation, and the probes of
// uptime checks (HTTP, TCP, TLS expiry) with protection against requests
// into internal networks.
package monitoring

import (
	"time"
)

// Resolutions of the stored history (bucket width in seconds).
const (
	Res1m  = 60
	Res15m = 900
	Res1h  = 3600
)

// Resolutions lists the resolutions from fine to coarse.
var Resolutions = []int{Res1m, Res15m, Res1h}

// Retention is how long points of a resolution are kept.
var Retention = map[int]time.Duration{
	Res1m:  48 * time.Hour,
	Res15m: 30 * 24 * time.Hour,
	Res1h:  365 * 24 * time.Hour,
}

// Coarser returns the next coarser resolution (0 for the coarsest).
func Coarser(res int) int {
	switch res {
	case Res1m:
		return Res15m
	case Res15m:
		return Res1h
	}
	return 0
}

// ResolutionFor returns the finest resolution whose retention still covers
// from (the coarsest one for older times).
func ResolutionFor(from, now time.Time) int {
	for _, r := range Resolutions {
		if !from.Before(now.Add(-Retention[r])) {
			return r
		}
	}
	return Res1h
}

// RangeSpec describes a query range: its length and the width of the
// points of the answer (a multiple of the resolution used).
type RangeSpec struct {
	Span time.Duration
	Step int // seconds
}

// Ranges are the query ranges offered by the API.
var Ranges = map[string]RangeSpec{
	"1h":  {time.Hour, 60},
	"24h": {24 * time.Hour, 600},
	"7d":  {7 * 24 * time.Hour, 3600},
	"30d": {30 * 24 * time.Hour, 4 * 3600},
	"1y":  {365 * 24 * time.Hour, 24 * 3600},
}

// Window returns the start and end of a range ending at now. The start is
// aligned to the step, so the buckets of the answer are stable.
func (r RangeSpec) Window(now time.Time) (from, to time.Time) {
	step := int64(r.Step)
	start := now.Add(-r.Span).Unix()
	start -= start % step
	return time.Unix(start, 0).UTC(), now.UTC()
}

// Bucket returns the start of the bucket of width res that contains t.
func Bucket(t time.Time, res int) int64 {
	s := t.Unix()
	return s - s%int64(res)
}

// Point is one value of a series at a bucket.
type Point struct {
	At       time.Time
	Samples  int64
	CPU      float64 // percent
	CPUMax   float64
	Mem      float64 // bytes
	MemMax   float64
	MemLimit float64
	Disk     float64
	DiskTot  float64
	Rx, Tx   float64 // bytes per second
	NetMax   float64
	IORead   float64
	IOWrite  float64
	Restarts int64
}

// Trend fits a straight line through (t, v) and returns the change per
// second (least squares). ok is false with fewer than two distinct times.
func Trend(ts []time.Time, vs []float64) (perSecond float64, ok bool) {
	n := float64(len(ts))
	if len(ts) < 2 || len(ts) != len(vs) {
		return 0, false
	}
	t0 := ts[0]
	var sx, sy, sxx, sxy float64
	for i := range ts {
		x := ts[i].Sub(t0).Seconds()
		sx += x
		sy += vs[i]
		sxx += x * x
		sxy += x * vs[i]
	}
	den := n*sxx - sx*sx
	if den == 0 {
		return 0, false
	}
	return (n*sxy - sx*sy) / den, true
}

// MinTrendSpan is the shortest history a disk trend is computed from;
// over a few minutes the use jitters too much to extrapolate.
const MinTrendSpan = 6 * time.Hour

// DaysUntilFull estimates when a disk runs full from its use over time.
// It returns -1 when the use does not grow or the history is shorter than
// MinTrendSpan.
func DaysUntilFull(ts []time.Time, used []float64, total float64) float64 {
	if len(ts) < 2 || ts[len(ts)-1].Sub(ts[0]) < MinTrendSpan {
		return -1
	}
	slope, ok := Trend(ts, used)
	if !ok || slope <= 0 || total <= 0 || len(used) == 0 {
		return -1
	}
	free := total - used[len(used)-1]
	if free <= 0 {
		return 0
	}
	return free / slope / 86400
}
