package cloudview

import (
	"bytes"
	"io"
)

// Stripper is a writer that removes a prefix from everything written to it.
// It holds back the end of the stream only while it could be the beginning of
// the prefix. Call Flush at the end.
type Stripper struct {
	w      io.Writer
	prefix []byte
	held   []byte
}

// NewStripper returns a Stripper. An empty prefix passes everything on.
func NewStripper(w io.Writer, prefix string) *Stripper {
	return &Stripper{w: w, prefix: []byte(prefix)}
}

func (s *Stripper) Write(b []byte) (int, error) {
	if len(s.prefix) == 0 {
		return s.w.Write(b)
	}
	data := bytes.ReplaceAll(append(s.held, b...), s.prefix, nil)
	keep := 0
	for n := min(len(s.prefix)-1, len(data)); n > 0; n-- {
		if bytes.HasPrefix(s.prefix, data[len(data)-n:]) {
			keep = n
			break
		}
	}
	out := data[:len(data)-keep]
	s.held = append([]byte(nil), data[len(data)-keep:]...)
	if len(out) > 0 {
		if _, err := s.w.Write(out); err != nil {
			return 0, err
		}
	}
	return len(b), nil
}

// Flush writes what is held back.
func (s *Stripper) Flush() error {
	if len(s.held) == 0 {
		return nil
	}
	_, err := s.w.Write(s.held)
	s.held = nil
	return err
}
