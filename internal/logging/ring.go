package logging

import (
	"bytes"
	"sync"
)

// Ring keeps the most recent log lines in memory, so a support bundle can
// include them without access to the container's log driver (0.6.0). It is an
// io.Writer: give it to New next to the real output with io.MultiWriter.
type Ring struct {
	mu    sync.Mutex
	lines [][]byte
	next  int
	full  bool
	part  []byte
}

// maxLine bounds one stored line; longer lines are cut.
const maxLine = 8 << 10

// NewRing returns a ring that keeps up to n lines.
func NewRing(n int) *Ring {
	if n < 1 {
		n = 1
	}
	return &Ring{lines: make([][]byte, n)}
}

// Write stores the complete lines of p; a trailing partial line waits for the
// next write.
func (r *Ring) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data := p
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			r.part = append(r.part, data...)
			if len(r.part) > maxLine {
				r.part = r.part[:maxLine]
			}
			break
		}
		line := append(r.part, data[:i]...)
		r.part = nil
		if len(line) > maxLine {
			line = line[:maxLine]
		}
		r.lines[r.next] = bytes.Clone(line)
		r.next = (r.next + 1) % len(r.lines)
		if r.next == 0 {
			r.full = true
		}
		data = data[i+1:]
	}
	return len(p), nil
}

// Lines returns the stored lines, oldest first.
func (r *Ring) Lines() []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	if r.full {
		for _, l := range r.lines[r.next:] {
			out = append(out, string(l))
		}
	}
	for _, l := range r.lines[:r.next] {
		out = append(out, string(l))
	}
	return out
}
