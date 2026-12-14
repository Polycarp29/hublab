package runner

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// A schedule is "" (only when asked), "every:MINUTES", "daily:HH:MM" or
// "weekly:DAY:HH:MM" (0 = Sunday), in the hub's own time.

// CheckSchedule reports what is wrong with one.
func CheckSchedule(s string) error {
	if s == "" {
		return nil
	}
	if _, ok := slot(s, time.Now(), time.Now()); !ok {
		return fmt.Errorf("that isn't a schedule labhub knows")
	}
	return nil
}

// slot is the latest time, up to now, at which it should have run.
func slot(s string, last, now time.Time) (time.Time, bool) {
	kind, rest, _ := strings.Cut(s, ":")
	switch kind {
	case "every":
		n, err := strconv.Atoi(rest)
		if err != nil || n < 5 || n > 60*24*31 {
			return time.Time{}, false
		}
		return last.Add(time.Duration(n) * time.Minute), true
	case "daily":
		h, m, ok := clock(rest)
		if !ok {
			return time.Time{}, false
		}
		t := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
		if t.After(now) {
			t = time.Date(now.Year(), now.Month(), now.Day()-1, h, m, 0, 0, now.Location())
		}
		return t, true
	case "weekly":
		ds, rest, _ := strings.Cut(rest, ":")
		d, err := strconv.Atoi(ds)
		h, m, ok := clock(rest)
		if err != nil || !ok || d < 0 || d > 6 {
			return time.Time{}, false
		}
		back := (int(now.Weekday()) - d + 7) % 7
		t := time.Date(now.Year(), now.Month(), now.Day()-back, h, m, 0, 0, now.Location())
		if t.After(now) {
			t = time.Date(now.Year(), now.Month(), now.Day()-back-7, h, m, 0, 0, now.Location())
		}
		return t, true
	}
	return time.Time{}, false
}

func clock(s string) (h, m int, ok bool) {
	t, err := time.Parse("15:04", s)
	return t.Hour(), t.Minute(), err == nil
}

// due: it should have run since it last did.
func due(s string, last, now time.Time) bool {
	t, ok := slot(s, last, now)
	if !ok || s == "" || t.After(now) {
		return false
	}
	return last.Before(t) || strings.HasPrefix(s, "every:")
}
