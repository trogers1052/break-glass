// Package schedule computes the break-glass evaluation timetable: a weekly
// close evaluation and a daily intra-week crisis check, in a configurable
// timezone. The spec runs the full evaluation on the Friday US-market close and
// checks for a BLACK-level crisis daily.
package schedule

import (
	"fmt"
	"time"
)

// NextWeekly returns the next occurrence of weekday at hh:mm (in loc) strictly
// after now.
func NextWeekly(now time.Time, weekday time.Weekday, hh, mm int, loc *time.Location) time.Time {
	now = now.In(loc)
	days := (int(weekday) - int(now.Weekday()) + 7) % 7
	cand := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, loc).AddDate(0, 0, days)
	if !cand.After(now) {
		cand = cand.AddDate(0, 0, 7)
	}
	return cand
}

// NextDaily returns the next occurrence of hh:mm (in loc) strictly after now.
func NextDaily(now time.Time, hh, mm int, loc *time.Location) time.Time {
	now = now.In(loc)
	cand := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, loc)
	if !cand.After(now) {
		cand = cand.AddDate(0, 0, 1)
	}
	return cand
}

// ParseHHMM parses a "15:04" time-of-day string into hour and minute.
func ParseHHMM(s string) (hh, mm int, err error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, 0, fmt.Errorf("parse time %q (want HH:MM): %w", s, err)
	}
	return t.Hour(), t.Minute(), nil
}

// ParseWeekday parses a weekday name (e.g. "Friday").
func ParseWeekday(s string) (time.Weekday, error) {
	for d := time.Sunday; d <= time.Saturday; d++ {
		if d.String() == s {
			return d, nil
		}
	}
	return time.Sunday, fmt.Errorf("unknown weekday %q", s)
}
