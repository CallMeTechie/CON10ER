package schedule

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

var descriptors = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

var monthNames = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
var dayNames = map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}

type lang struct {
	everyMinute   string
	everyNMinutes string // %d
	hourlyAt      string // %02d minute
	everyNHoursAt string // %d hours, %02d minute
	daily         string // %s times
	weekdays      string
	weekends      string
	weeklyOne     string // %s day, %s times
	weeklyMany    string // %s days, %s times
	monthly       string // %d day, %s times
	yearly        string // %d day, %s month, %s times
	and           string
	days          [7]string
	daysAdverb    [7]string
	months        [12]string
}

var langs = map[string]lang{
	"en": {
		everyMinute:   "every minute",
		everyNMinutes: "every %d minutes",
		hourlyAt:      "hourly at :%02d",
		everyNHoursAt: "every %d hours at :%02d",
		daily:         "daily at %s",
		weekdays:      "Monday to Friday at %s",
		weekends:      "Saturday and Sunday at %s",
		weeklyOne:     "weekly on %s at %s",
		weeklyMany:    "on %s at %s",
		monthly:       "monthly on day %d at %s",
		yearly:        "yearly on %d %s at %s",
		and:           "and",
		days:          [7]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"},
		daysAdverb:    [7]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"},
		months:        [12]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
	},
	"de": {
		everyMinute:   "jede Minute",
		everyNMinutes: "alle %d Minuten",
		hourlyAt:      "stündlich zur Minute %02d",
		everyNHoursAt: "alle %d Stunden zur Minute %02d",
		daily:         "täglich um %s",
		weekdays:      "montags bis freitags um %s",
		weekends:      "samstags und sonntags um %s",
		weeklyOne:     "%s um %s",
		weeklyMany:    "%s um %s",
		monthly:       "monatlich am %d. um %s",
		yearly:        "jährlich am %d. %s um %s",
		and:           "und",
		days:          [7]string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"},
		daysAdverb:    [7]string{"sonntags", "montags", "dienstags", "mittwochs", "donnerstags", "freitags", "samstags"},
		months:        [12]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"},
	},
}

// Describe renders a plain-language preview of expr in German ("de") or
// English (anything else). Forms it does not recognise, and invalid
// expressions, are returned as "Cron: <expr>".
func Describe(expr, language string) string {
	expr = normalize(expr)
	fallback := "Cron: " + expr
	l, ok := langs[language]
	if !ok {
		l = langs["en"]
	}
	if d, ok := descriptors[expr]; ok {
		expr = d
	}
	if _, err := parser.Parse(expr); err != nil {
		return fallback
	}
	f := strings.Fields(expr)
	if len(f) != 5 {
		return fallback
	}
	minF, hourF, domF, monF, dowF := f[0], f[1], f[2], f[3], f[4]
	restStar := isStar(domF) && isStar(monF) && isStar(dowF)

	// Minute and hour patterns that repeat within a day.
	if restStar && isStar(hourF) {
		if isStar(minF) {
			return l.everyMinute
		}
		if n, ok := step(minF, 59); ok {
			if n == 1 {
				return l.everyMinute
			}
			return fmt.Sprintf(l.everyNMinutes, n)
		}
		if m, ok := number(minF, 0, 59); ok {
			return fmt.Sprintf(l.hourlyAt, m)
		}
		return fallback
	}
	m, ok := number(minF, 0, 59)
	if !ok {
		return fallback
	}
	if restStar {
		if n, ok := step(hourF, 23); ok {
			if n == 1 {
				return fmt.Sprintf(l.hourlyAt, m)
			}
			return fmt.Sprintf(l.everyNHoursAt, n, m)
		}
	}
	hours, ok := list(hourF, 0, 23, nil)
	if !ok {
		return fallback
	}
	times := make([]string, len(hours))
	for i, h := range hours {
		times[i] = fmt.Sprintf("%02d:%02d", h, m)
	}
	at := join(times, l.and)

	switch {
	case restStar:
		return fmt.Sprintf(l.daily, at)
	case isStar(domF) && isStar(monF):
		days, ok := list(dowF, 0, 7, dayNames)
		if !ok {
			return fallback
		}
		days = normalizeDays(days)
		switch {
		case slices.Equal(days, []int{1, 2, 3, 4, 5}):
			return fmt.Sprintf(l.weekdays, at)
		case slices.Equal(days, []int{0, 6}):
			return fmt.Sprintf(l.weekends, at)
		case len(days) == 7:
			return fmt.Sprintf(l.daily, at)
		case len(days) == 1:
			name := l.days[days[0]]
			if language == "de" {
				name = l.daysAdverb[days[0]]
			}
			return fmt.Sprintf(l.weeklyOne, name, at)
		default:
			// Display Monday first.
			slices.SortFunc(days, func(a, b int) int { return (a+6)%7 - (b+6)%7 })
			names := make([]string, len(days))
			for i, d := range days {
				names[i] = l.daysAdverb[d]
			}
			return fmt.Sprintf(l.weeklyMany, join(names, l.and), at)
		}
	case isStar(dowF):
		d, ok := number(domF, 1, 31)
		if !ok {
			return fallback
		}
		if isStar(monF) {
			return fmt.Sprintf(l.monthly, d, at)
		}
		mo, ok := single(monF, 1, 12, monthNames)
		if !ok {
			return fallback
		}
		return fmt.Sprintf(l.yearly, d, l.months[mo-1], at)
	}
	return fallback
}

func isStar(f string) bool { return f == "*" || f == "?" }

// number parses a plain decimal in [lo, hi].
func number(f string, lo, hi int) (int, bool) {
	n, err := strconv.Atoi(f)
	if err != nil || n < lo || n > hi || strings.HasPrefix(f, "+") {
		return 0, false
	}
	return n, true
}

// single parses a number or a name.
func single(f string, lo, hi int, names map[string]int) (int, bool) {
	if n, ok := names[strings.ToLower(f)]; ok {
		return n, true
	}
	return number(f, lo, hi)
}

// step parses "*/N" or "0/N" (N <= hi).
func step(f string, hi int) (int, bool) {
	base, n, ok := strings.Cut(f, "/")
	if !ok || (base != "*" && base != "0") {
		return 0, false
	}
	return number(n, 1, hi)
}

// list parses comma-separated numbers, names and ranges into a sorted,
// de-duplicated slice. Steps are not supported.
func list(f string, lo, hi int, names map[string]int) ([]int, bool) {
	var out []int
	for part := range strings.SplitSeq(f, ",") {
		a, b, isRange := strings.Cut(part, "-")
		x, ok := single(a, lo, hi, names)
		if !ok {
			return nil, false
		}
		y := x
		if isRange {
			if y, ok = single(b, lo, hi, names); !ok || y < x {
				return nil, false
			}
		}
		for i := x; i <= y; i++ {
			out = append(out, i)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), len(out) > 0
}

// normalizeDays maps 7 to 0 (both mean Sunday), sorts and de-duplicates.
func normalizeDays(days []int) []int {
	out := make([]int, 0, len(days))
	for _, d := range days {
		out = append(out, d%7)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// join renders "a", "a and b", "a, b and c".
func join(items []string, and string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " " + and + " " + items[len(items)-1]
}
