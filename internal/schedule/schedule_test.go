package schedule_test

import (
	"testing"
	"time"

	"github.com/trogers1052/break-glass/internal/schedule"
)

// fridayAt returns the first Friday on or after the given date, at hh:mm UTC.
func fridayAt(y int, mo time.Month, d, hh, mm int) time.Time {
	t := time.Date(y, mo, d, hh, mm, 0, 0, time.UTC)
	for t.Weekday() != time.Friday {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

func TestNextWeekly_IsAFutureFridayAtTime(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 7, 1, 10, 0, 0, 0, loc)
	got := schedule.NextWeekly(now, time.Friday, 16, 15, loc)

	if got.Weekday() != time.Friday {
		t.Errorf("not a Friday: %v (%s)", got, got.Weekday())
	}
	if got.Hour() != 16 || got.Minute() != 15 {
		t.Errorf("time: got %02d:%02d, want 16:15", got.Hour(), got.Minute())
	}
	if !got.After(now) {
		t.Errorf("%v not after %v", got, now)
	}
	if got.Sub(now) > 7*24*time.Hour {
		t.Errorf("more than a week out: %v", got.Sub(now))
	}
}

func TestNextWeekly_SameWeekdayAfterTime_RollsToNextWeek(t *testing.T) {
	loc := time.UTC
	fri := fridayAt(2026, 7, 1, 17, 0) // a Friday at 17:00, past 16:15
	got := schedule.NextWeekly(fri, time.Friday, 16, 15, loc)

	if got.Weekday() != time.Friday || !got.After(fri) {
		t.Fatalf("expected a later Friday, got %v", got)
	}
	if got.YearDay() == fri.YearDay() {
		t.Errorf("should roll to next Friday, got same day %v", got)
	}
	if d := got.Sub(fri); d < 6*24*time.Hour || d > 8*24*time.Hour {
		t.Errorf("expected ~7 days, got %v", d)
	}
}

func TestNextWeekly_SameWeekdayBeforeTime_Today(t *testing.T) {
	loc := time.UTC
	fri := fridayAt(2026, 7, 1, 9, 0) // Friday 09:00, before 16:15
	got := schedule.NextWeekly(fri, time.Friday, 16, 15, loc)
	if got.YearDay() != fri.YearDay() || got.Hour() != 16 {
		t.Errorf("expected same Friday at 16:15, got %v", got)
	}
}

func TestNextDaily_RollsToTomorrowAfterTime(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 7, 1, 17, 0, 0, 0, loc) // past 16:30
	got := schedule.NextDaily(now, 16, 30, loc)
	if !got.After(now) || got.Hour() != 16 || got.Minute() != 30 {
		t.Errorf("got %v, want next day 16:30", got)
	}
	if got.Sub(now) > 24*time.Hour {
		t.Errorf("more than a day out: %v", got.Sub(now))
	}
}

func TestParseHHMM(t *testing.T) {
	if h, m, err := schedule.ParseHHMM("16:15"); err != nil || h != 16 || m != 15 {
		t.Errorf("got %d:%d err=%v", h, m, err)
	}
	if _, _, err := schedule.ParseHHMM("nope"); err == nil {
		t.Error("expected error on bad time")
	}
}

func TestParseWeekday(t *testing.T) {
	if d, err := schedule.ParseWeekday("Friday"); err != nil || d != time.Friday {
		t.Errorf("got %v err=%v", d, err)
	}
	if _, err := schedule.ParseWeekday("Funday"); err == nil {
		t.Error("expected error on bad weekday")
	}
}
