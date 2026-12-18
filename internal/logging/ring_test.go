package logging

import (
	"log/slog"
	"strings"
	"testing"
)

func TestRingKeepsNewestLines(t *testing.T) {
	r := NewRing(3)
	for _, s := range []string{"a\n", "b\nc", "\nd\n", "e\n"} {
		if _, err := r.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	got := strings.Join(r.Lines(), ",")
	if got != "c,d,e" {
		t.Fatalf("lines = %q, want c,d,e", got)
	}
}

func TestRingWithLogger(t *testing.T) {
	r := NewRing(10)
	log := New(r, "json", slog.LevelInfo)
	log.Info("hello", "n", 1)
	lines := r.Lines()
	if len(lines) != 1 || !strings.Contains(lines[0], `"msg":"hello"`) {
		t.Fatalf("lines = %q", lines)
	}
}

func TestRingCutsLongLines(t *testing.T) {
	r := NewRing(2)
	_, _ = r.Write([]byte(strings.Repeat("x", maxLine+100) + "\n"))
	if l := r.Lines(); len(l) != 1 || len(l[0]) != maxLine {
		t.Fatalf("line length = %d", len(l[0]))
	}
}
