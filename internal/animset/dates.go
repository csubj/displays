package animset

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// A dateRule matches calendar days. A holiday condition lists one or more of
// them in its manifest "dates":
//
//	"MM-DD"          that day every year            ("07-04")
//	"YYYY-MM-DD"     that day in one year only      ("2026-02-17")
//	"MM-N-DOW"       the Nth weekday of the month   ("11-4-thu")
//	"MM-last-DOW"    the last weekday of the month  ("06-last-sun")
//
// DOW is a three-letter English weekday (sun, mon, ... sat). Holidays with no
// fixed rule (Lunar New Year, say) list one "YYYY-MM-DD" per year.
type dateRule struct {
	year    int // 0 = every year
	month   time.Month
	day     int          // fixed day of month, or 0 for a weekday rule
	nth     int          // 1..5 for "Nth weekday", -1 for "last"
	weekday time.Weekday // with nth
}

var weekdays = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

func parseDateRule(s string) (dateRule, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(s)), "-")
	num := func(p string, lo, hi int) (int, bool) {
		n, err := strconv.Atoi(p)
		return n, err == nil && n >= lo && n <= hi
	}
	bad := fmt.Errorf("date %q: want MM-DD, YYYY-MM-DD, MM-N-DOW or MM-last-DOW", s)
	switch len(parts) {
	case 2:
		m, ok1 := num(parts[0], 1, 12)
		d, ok2 := num(parts[1], 1, 31)
		if !ok1 || !ok2 || d > daysIn(2024, time.Month(m)) { // 2024: Feb 29 is allowed
			return dateRule{}, bad
		}
		return dateRule{month: time.Month(m), day: d}, nil
	case 3:
		if y, ok := num(parts[0], 1000, 9999); ok && len(parts[0]) == 4 {
			m, ok1 := num(parts[1], 1, 12)
			d, ok2 := num(parts[2], 1, 31)
			if !ok1 || !ok2 || d > daysIn(y, time.Month(m)) {
				return dateRule{}, bad
			}
			return dateRule{year: y, month: time.Month(m), day: d}, nil
		}
		m, ok := num(parts[0], 1, 12)
		wd, okw := weekdays[parts[2]]
		if !ok || !okw {
			return dateRule{}, bad
		}
		r := dateRule{month: time.Month(m), weekday: wd}
		if parts[1] == "last" {
			r.nth = -1
		} else if n, ok := num(parts[1], 1, 5); ok {
			r.nth = n
		} else {
			return dateRule{}, bad
		}
		return r, nil
	}
	return dateRule{}, bad
}

func daysIn(year int, m time.Month) int {
	return time.Date(year, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// matches reports whether the calendar day year-m-d satisfies the rule.
func (r dateRule) matches(year int, m time.Month, d int) bool {
	if m != r.month || (r.year != 0 && r.year != year) {
		return false
	}
	if r.day != 0 {
		return d == r.day
	}
	if time.Date(year, m, d, 0, 0, 0, 0, time.UTC).Weekday() != r.weekday {
		return false
	}
	if r.nth == -1 {
		return d+7 > daysIn(year, m)
	}
	return (d-1)/7+1 == r.nth
}
