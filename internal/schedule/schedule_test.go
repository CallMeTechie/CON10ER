package schedule

import (
	"strings"
	"testing"
	"time"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		expr, tz, want string
	}{
		{"", "", "empty"},
		{"* * * *", "", "5 fields"},
		{"0 * * * * *", "", "5 fields"},
		{"@every 1s", "", "@every"},
		{"@every 5m", "", "@every"},
		{"TZ=Europe/Berlin 0 3 * * *", "", "time zone prefix"},
		{"CRON_TZ=UTC 0 3 * * *", "", "time zone prefix"},
		{"60 * * * *", "", "invalid"},
		{"0 24 * * *", "", "invalid"},
		{"0 0 32 * *", "", "invalid"},
		{"0 0 * 13 *", "", "invalid"},
		{"0 0 * * 8", "", "invalid"},
		{"foo bar * * *", "", "invalid"},
		{"@fortnightly", "", "invalid"},
		{"0 0 30 2 *", "", "never fires"},
		{"0 3 * * *", "Mars/Olympus", "unknown time zone"},
		{"0 3 * * *", "Local", "Local"},
	}
	for _, tt := range tests {
		t.Run(tt.expr+"|"+tt.tz, func(t *testing.T) {
			_, err := Parse(tt.expr, tt.tz)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Parse(%q, %q) err = %v, want containing %q", tt.expr, tt.tz, err, tt.want)
			}
		})
	}
}

func TestNext(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	ny := mustLoc(t, "America/New_York")
	tests := []struct {
		expr  string
		tz    string
		after time.Time
		want  time.Time
	}{
		{"* * * * *", "", time.Date(2026, 1, 1, 10, 0, 30, 0, time.UTC), time.Date(2026, 1, 1, 10, 1, 0, 0, time.UTC)},
		{"*/15 * * * *", "UTC", time.Date(2026, 1, 1, 10, 14, 0, 0, time.UTC), time.Date(2026, 1, 1, 10, 15, 0, 0, time.UTC)},
		{"*/15 * * * *", "UTC", time.Date(2026, 1, 1, 10, 15, 0, 0, time.UTC), time.Date(2026, 1, 1, 10, 30, 0, 0, time.UTC)},
		{"0 3 * * *", "Europe/Berlin", time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 6, 1, 3, 0, 0, 0, berlin)},
		{"0 3 * * *", "Europe/Berlin", time.Date(2026, 6, 1, 1, 0, 0, 0, time.UTC), time.Date(2026, 6, 2, 3, 0, 0, 0, berlin)},
		{"@daily", "America/New_York", time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), time.Date(2026, 3, 2, 0, 0, 0, 0, ny)},
		{"30 8 * * 1-5", "Europe/Berlin", time.Date(2026, 12, 5, 12, 0, 0, 0, berlin), time.Date(2026, 12, 7, 8, 30, 0, 0, berlin)}, // Sat -> Mon
		{"0 0 1 * *", "", time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)},
		{"@HOURLY", "", time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC), time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC)},
		{"0 0 29 2 *", "", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.expr+"|"+tt.tz, func(t *testing.T) {
			s, err := Parse(tt.expr, tt.tz)
			if err != nil {
				t.Fatal(err)
			}
			got := s.Next(tt.after)
			if !got.Equal(tt.want) {
				t.Fatalf("Next(%v) = %v, want %v", tt.after, got, tt.want)
			}
			if tt.tz != "" && got.Location().String() != tt.tz {
				t.Fatalf("location = %v, want %s", got.Location(), tt.tz)
			}
		})
	}
}

func TestNextDST(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	s, err := Parse("30 2 * * *", "Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-03-29 02:30 does not exist in Berlin: that day is skipped and the
	// following days run at 02:30 local time again.
	runs := s.NextN(time.Date(2026, 3, 28, 12, 0, 0, 0, berlin), 2)
	if len(runs) != 2 {
		t.Fatalf("runs = %v", runs)
	}
	for i, r := range runs {
		if r.Hour() != 2 || r.Minute() != 30 || r.Day() != 30+i {
			t.Fatalf("run %d = %v", i, r)
		}
	}
}

func TestNextN(t *testing.T) {
	s, err := Parse("0 */6 * * *", "")
	if err != nil {
		t.Fatal(err)
	}
	got := s.NextN(time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC), 4)
	want := []int{6, 12, 18, 0}
	if len(got) != 4 {
		t.Fatalf("got %v", got)
	}
	for i, h := range want {
		if got[i].Hour() != h {
			t.Fatalf("run %d = %v, want hour %d", i, got[i], h)
		}
	}
	if got := s.NextN(time.Now(), 0); len(got) != 0 {
		t.Fatalf("NextN(0) = %v", got)
	}
	if got := s.NextN(time.Now(), -1); len(got) != 0 {
		t.Fatalf("NextN(-1) = %v", got)
	}
}

func TestZeroSchedule(t *testing.T) {
	var s Schedule
	if !s.Next(time.Now()).IsZero() {
		t.Fatal("zero schedule must not fire")
	}
}

func TestJitter(t *testing.T) {
	base, err := Parse("0 3 * * *", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	a := base.WithJitter(30*time.Minute, "job-42")
	b := base.WithJitter(30*time.Minute, "job-42")
	if a.Jitter() != b.Jitter() {
		t.Fatal("jitter must be deterministic per key")
	}
	if a.Jitter() < 0 || a.Jitter() >= 30*time.Minute || a.Jitter()%time.Second != 0 {
		t.Fatalf("jitter out of range: %v", a.Jitter())
	}
	if base.Jitter() != 0 {
		t.Fatal("WithJitter must not modify the receiver")
	}

	// Different keys spread out.
	seen := map[time.Duration]bool{}
	for _, k := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		seen[JitterFor(k, time.Hour)] = true
	}
	if len(seen) < 4 {
		t.Fatalf("jitter not spread: %v", seen)
	}

	// No drift: consecutive runs keep the same offset from 03:00.
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	runs := a.NextN(start, 5)
	for i, r := range runs {
		want := time.Date(2026, 1, 1+i, 3, 0, 0, 0, time.UTC).Add(a.Jitter())
		if !r.Equal(want) {
			t.Fatalf("run %d = %v, want %v", i, r, want)
		}
	}

	// A time inside the jitter window still yields today's run.
	j := a.Jitter()
	if j > time.Second {
		mid := time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC).Add(j - time.Second)
		if got, want := a.Next(mid), time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC).Add(j); !got.Equal(want) {
			t.Fatalf("Next inside window = %v, want %v", got, want)
		}
	}

	if JitterFor("x", 0) != 0 || JitterFor("x", -time.Minute) != 0 || JitterFor("x", 500*time.Millisecond) != 0 {
		t.Fatal("non-positive jitter must be zero")
	}
	if base.WithJitter(0, "x").Jitter() != 0 {
		t.Fatal("zero max must remove jitter")
	}
}

func TestParseLocation(t *testing.T) {
	for _, tz := range []string{"", "UTC", " Europe/Berlin "} {
		if _, err := ParseLocation(tz); err != nil {
			t.Errorf("ParseLocation(%q): %v", tz, err)
		}
	}
	for _, tz := range []string{"Local", "Nowhere/City", "../etc/passwd"} {
		if _, err := ParseLocation(tz); err == nil {
			t.Errorf("ParseLocation(%q) should fail", tz)
		}
	}
}

func TestSundaySeven(t *testing.T) {
	tests := map[string]string{
		"0 4 * * 7":   "0 4 * * 0",
		"0 4 * * 5-7": "0 4 * * 5-6,0",
		"0 4 * * 1,7": "0 4 * * 1,0",
		"0 4 * * 7-7": "0 4 * * 0",
		"0 4 * * 1-5": "0 4 * * 1-5",
		"0 4 * * */2": "0 4 * * */2",
		"7 7 7 7 *":   "7 7 7 7 *",
	}
	for in, want := range tests {
		s, err := Parse(in, "")
		if err != nil {
			t.Fatalf("Parse(%q): %v", in, err)
		}
		if s.Expr() != want {
			t.Errorf("Expr(%q) = %q, want %q", in, s.Expr(), want)
		}
	}
	s, _ := Parse("0 4 * * 7", "")
	if got := s.Next(time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)); got.Weekday() != time.Sunday {
		t.Fatalf("7 should mean Sunday, got %v", got.Weekday())
	}
}

func TestExprNormalized(t *testing.T) {
	s, err := Parse("  0   3 *  * * ", "")
	if err != nil {
		t.Fatal(err)
	}
	if s.Expr() != "0 3 * * *" || s.Location() != time.UTC {
		t.Fatalf("expr = %q, loc = %v", s.Expr(), s.Location())
	}
}

func TestDescribe(t *testing.T) {
	tests := []struct {
		expr, de, en string
	}{
		{"* * * * *", "jede Minute", "every minute"},
		{"*/1 * * * *", "jede Minute", "every minute"},
		{"*/15 * * * *", "alle 15 Minuten", "every 15 minutes"},
		{"5 * * * *", "stündlich zur Minute 05", "hourly at :05"},
		{"@hourly", "stündlich zur Minute 00", "hourly at :00"},
		{"0 */6 * * *", "alle 6 Stunden zur Minute 00", "every 6 hours at :00"},
		{"0 3 * * *", "täglich um 03:00", "daily at 03:00"},
		{"@daily", "täglich um 00:00", "daily at 00:00"},
		{"@midnight", "täglich um 00:00", "daily at 00:00"},
		{"0 6,18 * * *", "täglich um 06:00 und 18:00", "daily at 06:00 and 18:00"},
		{"15 6,12,18 * * *", "täglich um 06:15, 12:15 und 18:15", "daily at 06:15, 12:15 and 18:15"},
		{"30 8 * * 1-5", "montags bis freitags um 08:30", "Monday to Friday at 08:30"},
		{"30 8 * * MON-FRI", "montags bis freitags um 08:30", "Monday to Friday at 08:30"},
		{"0 10 * * 0,6", "samstags und sonntags um 10:00", "Saturday and Sunday at 10:00"},
		{"0 10 * * 6,7", "samstags und sonntags um 10:00", "Saturday and Sunday at 10:00"},
		{"0 4 * * 1", "montags um 04:00", "weekly on Monday at 04:00"},
		{"0 4 * * 7", "sonntags um 04:00", "weekly on Sunday at 04:00"},
		{"@weekly", "sonntags um 00:00", "weekly on Sunday at 00:00"},
		{"0 4 * * 0,1,3,5", "montags, mittwochs, freitags und sonntags um 04:00", "on Monday, Wednesday, Friday and Sunday at 04:00"},
		{"0 4 * * 0-6", "täglich um 04:00", "daily at 04:00"},
		{"0 2 1 * *", "monatlich am 1. um 02:00", "monthly on day 1 at 02:00"},
		{"@monthly", "monatlich am 1. um 00:00", "monthly on day 1 at 00:00"},
		{"30 1 15 3 *", "jährlich am 15. März um 01:30", "yearly on 15 March at 01:30"},
		{"@yearly", "jährlich am 1. Januar um 00:00", "yearly on 1 January at 00:00"},
		{"0 0 24 DEC *", "jährlich am 24. Dezember um 00:00", "yearly on 24 December at 00:00"},
		// Fallbacks.
		{"0 3 1 * 1", "Cron: 0 3 1 * 1", "Cron: 0 3 1 * 1"},
		{"0 3 */2 * *", "Cron: 0 3 */2 * *", "Cron: 0 3 */2 * *"},
		{"*/5 9-17 * * 1-5", "Cron: */5 9-17 * * 1-5", "Cron: */5 9-17 * * 1-5"},
		{"0-30 * * * *", "Cron: 0-30 * * * *", "Cron: 0-30 * * * *"},
		{"not valid", "Cron: not valid", "Cron: not valid"},
		{"0 3 * * 1/2", "Cron: 0 3 * * 1/2", "Cron: 0 3 * * 1/2"},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			if got := Describe(tt.expr, "de"); got != tt.de {
				t.Errorf("de: got %q, want %q", got, tt.de)
			}
			if got := Describe(tt.expr, "en"); got != tt.en {
				t.Errorf("en: got %q, want %q", got, tt.en)
			}
		})
	}
	if got := Describe("0 3 * * *", "fr"); got != "daily at 03:00" {
		t.Errorf("unknown language should fall back to English, got %q", got)
	}
}
