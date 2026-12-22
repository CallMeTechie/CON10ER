package cloudview

import (
	"bytes"
	"io"
	"regexp"
)

// addressRE finds what messages of Docker tell about the host: addresses (of
// its name server, its registry mirror, itself) and its data directory.
var addressRE = regexp.MustCompile(`(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?|\[[0-9a-fA-F:.%]*:[0-9a-fA-F:.%]*\](?::\d+)?|/(?:var/lib|run|var/run)/(?:docker|containerd)[^\s"':]*`)

// Scrub removes them from a message.
func Scrub(b []byte) []byte { return addressRE.ReplaceAll(b, []byte("…")) }

const scrubLine = 64 << 10

// Scrubber is a writer that scrubs line by line. Call Flush at the end.
type Scrubber struct {
	w    io.Writer
	held []byte
}

// NewScrubber returns a writer that scrubs what is written to w.
func NewScrubber(w io.Writer) *Scrubber { return &Scrubber{w: w} }

func (s *Scrubber) Write(b []byte) (int, error) {
	s.held = append(s.held, b...)
	n := bytes.LastIndexByte(s.held, '\n') + 1
	if n == 0 && len(s.held) >= scrubLine {
		n = len(s.held)
	}
	if n > 0 {
		if _, err := s.w.Write(Scrub(s.held[:n])); err != nil {
			return 0, err
		}
		s.held = append([]byte(nil), s.held[n:]...)
	}
	return len(b), nil
}

// Flush writes what is held back.
func (s *Scrubber) Flush() error {
	if len(s.held) == 0 {
		return nil
	}
	_, err := s.w.Write(Scrub(s.held))
	s.held = nil
	return err
}
