package assistant

import (
	"errors"
	"time"
)

// Window is a recurring maintenance window: on the selected weekdays (of
// the selected week of the month) from StartMinute to EndMinute in a time
// zone. An end at or before the start means the window ends on the next
// day (e.g. 23:00–01:00); equal start and end mean 24 hours.
type Window struct {
	// StartMinute and EndMinute are minutes after midnight (0–1439).
	StartMinute int
	EndMinute   int
	// Weekdays is a bit set of the days the window starts on: bit 0 is
	// Monday, bit 6 Sunday.
	Weekdays int
	// WeekOfMonth limits the window to the nth such weekday of a month
	// (1–4) or the last one (5); 0 means every week.
	WeekOfMonth int
}

// AllWeekdays selects every day of the week.
const AllWeekdays = 0x7f

// Validate checks the fields of a window.
func (w Window) Validate() error {
	switch {
	case w.StartMinute < 0 || w.StartMinute >= 1440 || w.EndMinute < 0 || w.EndMinute >= 1440:
		return errors.New("start and end must be times between 00:00 and 23:59")
	case w.Weekdays <= 0 || w.Weekdays > AllWeekdays:
		return errors.New("select at least one weekday")
	case w.WeekOfMonth < 0 || w.WeekOfMonth > 5:
		return errors.New("week of month must be 0 (every week), 1–4 or 5 (last)")
	}
	return nil
}

// Duration is the length of one occurrence.
func (w Window) Duration() time.Duration {
	d := (w.EndMinute - w.StartMinute + 1440) % 1440
	if d == 0 {
		d = 1440
	}
	return time.Duration(d) * time.Minute
}

// weekdayBit maps time.Weekday (Sunday = 0) to the bit of Weekdays.
func weekdayBit(d time.Weekday) int {
	return 1 << ((int(d) + 6) % 7)
}

// startsOn reports whether an occurrence starts on the given calendar day.
func (w Window) startsOn(y int, m time.Month, d int, loc *time.Location) bool {
	day := time.Date(y, m, d, 12, 0, 0, 0, loc)
	if w.Weekdays&weekdayBit(day.Weekday()) == 0 {
		return false
	}
	switch w.WeekOfMonth {
	case 0:
		return true
	case 5:
		return day.AddDate(0, 0, 7).Month() != m
	default:
		return (d-1)/7+1 == w.WeekOfMonth
	}
}

// Occurrence is one concrete period of a window.
type Occurrence struct {
	Start, End time.Time
}

// occurrenceOn returns the occurrence starting on a calendar day.
func (w Window) occurrenceOn(y int, m time.Month, d int, loc *time.Location) Occurrence {
	start := time.Date(y, m, d, w.StartMinute/60, w.StartMinute%60, 0, 0, loc)
	return Occurrence{Start: start, End: start.Add(w.Duration())}
}

// maxSearchDays bounds the search for the next occurrence (a "last
// Sunday of the month" window repeats at least once in that time).
const maxSearchDays = 400

// Current returns the occurrence that contains t, if any.
func (w Window) Current(t time.Time, loc *time.Location) (Occurrence, bool) {
	lt := t.In(loc)
	for back := 1; back >= 0; back-- {
		day := time.Date(lt.Year(), lt.Month(), lt.Day()-back, 12, 0, 0, 0, loc)
		if !w.startsOn(day.Year(), day.Month(), day.Day(), loc) {
			continue
		}
		o := w.occurrenceOn(day.Year(), day.Month(), day.Day(), loc)
		if !t.Before(o.Start) && t.Before(o.End) {
			return o, true
		}
	}
	return Occurrence{}, false
}

// Next returns the first occurrence that starts at or after t. ok is false
// when none starts within about a year (cannot happen for valid windows).
func (w Window) Next(t time.Time, loc *time.Location) (Occurrence, bool) {
	lt := t.In(loc)
	for i := 0; i <= maxSearchDays; i++ {
		day := time.Date(lt.Year(), lt.Month(), lt.Day()+i, 12, 0, 0, 0, loc)
		if !w.startsOn(day.Year(), day.Month(), day.Day(), loc) {
			continue
		}
		o := w.occurrenceOn(day.Year(), day.Month(), day.Day(), loc)
		if !o.Start.Before(t) {
			return o, true
		}
	}
	return Occurrence{}, false
}

// NextMidnight returns the start of the day after t in loc.
func NextMidnight(t time.Time, loc *time.Location) time.Time {
	lt := t.In(loc)
	return time.Date(lt.Year(), lt.Month(), lt.Day()+1, 0, 0, 0, 0, loc)
}

// DayKey names the calendar day of t in loc (YYYY-MM-DD).
func DayKey(t time.Time, loc *time.Location) string {
	return t.In(loc).Format("2006-01-02")
}
