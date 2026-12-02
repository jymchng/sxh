package scheduler

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Cron is a parsed five-field cron expression (minute hour day-of-month
// month day-of-week) with the usual syntax: "*", lists "a,b", ranges
// "a-b", steps "*/n" and "a-b/n", month and weekday names, and the
// macros @hourly, @daily, @midnight, @weekly, @monthly, @yearly and
// @annually. As in Vixie cron, when both day fields are restricted a day
// matches when either does. Times are evaluated in the location of the
// time passed to Next (the daemon uses its local time zone).
type Cron struct {
	minute, hour, dom, month, dow uint64
	domStar, dowStar              bool
}

var cronMacros = map[string]string{
	"@hourly":   "0 * * * *",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@weekly":   "0 0 * * 0",
	"@monthly":  "0 0 1 * *",
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
}

var (
	monthNames = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
	dowNames   = map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}
)

// ParseCron parses a cron expression.
func ParseCron(expr string) (*Cron, error) {
	expr = strings.TrimSpace(expr)
	if m, ok := cronMacros[strings.ToLower(expr)]; ok {
		expr = m
	}
	f := strings.Fields(expr)
	if len(f) != 5 {
		return nil, fmt.Errorf("cron: want 5 fields (minute hour day-of-month month day-of-week), got %d in %q", len(f), expr)
	}
	c := &Cron{}
	var err error
	if c.minute, _, err = parseCronField(f[0], 0, 59, nil); err != nil {
		return nil, fmt.Errorf("cron: minute: %w", err)
	}
	if c.hour, _, err = parseCronField(f[1], 0, 23, nil); err != nil {
		return nil, fmt.Errorf("cron: hour: %w", err)
	}
	if c.dom, c.domStar, err = parseCronField(f[2], 1, 31, nil); err != nil {
		return nil, fmt.Errorf("cron: day-of-month: %w", err)
	}
	if c.month, _, err = parseCronField(f[3], 1, 12, monthNames); err != nil {
		return nil, fmt.Errorf("cron: month: %w", err)
	}
	// Day-of-week accepts 0-7 with both 0 and 7 meaning Sunday.
	var dow uint64
	if dow, c.dowStar, err = parseCronField(f[4], 0, 7, dowNames); err != nil {
		return nil, fmt.Errorf("cron: day-of-week: %w", err)
	}
	if dow&(1<<7) != 0 {
		dow = dow&^(1<<7) | 1
	}
	c.dow = dow
	if c.Next(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)).IsZero() {
		return nil, fmt.Errorf("cron: %q never matches a date", expr)
	}
	return c, nil
}

func parseCronField(field string, min, max int, names map[string]int) (bits uint64, star bool, err error) {
	for _, part := range strings.Split(field, ",") {
		if part == "" {
			return 0, false, fmt.Errorf("empty list element in %q", field)
		}
		rng, stepStr, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			if step, err = strconv.Atoi(stepStr); err != nil || step <= 0 {
				return 0, false, fmt.Errorf("invalid step in %q", part)
			}
		}
		lo, hi := min, max
		switch {
		case rng == "*":
			if !hasStep {
				star = true
			}
		default:
			loStr, hiStr, isRange := strings.Cut(rng, "-")
			if lo, err = cronValue(loStr, names); err != nil {
				return 0, false, err
			}
			hi = lo
			if isRange {
				if hi, err = cronValue(hiStr, names); err != nil {
					return 0, false, err
				}
			} else if hasStep {
				hi = max // "a/n" means from a to the end
			}
		}
		if lo < min || hi > max || lo > hi {
			return 0, false, fmt.Errorf("%q is outside %d-%d", part, min, max)
		}
		for v := lo; v <= hi; v += step {
			bits |= 1 << uint(v)
		}
	}
	return bits, star, nil
}

func cronValue(s string, names map[string]int) (int, error) {
	if v, ok := names[strings.ToLower(s)]; ok {
		return v, nil
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("invalid value %q", s)
	}
	return v, nil
}

func (c *Cron) dayMatches(t time.Time) bool {
	domOK := c.dom&(1<<uint(t.Day())) != 0
	dowOK := c.dow&(1<<uint(t.Weekday())) != 0
	switch {
	case c.domStar && c.dowStar:
		return true
	case c.domStar:
		return dowOK
	case c.dowStar:
		return domOK
	}
	return domOK || dowOK
}

// Next returns the first matching minute strictly after t, or the zero
// time when none exists within five years.
func (c *Cron) Next(t time.Time) time.Time {
	t = t.Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(5, 0, 0)
	for t.Before(limit) {
		switch {
		case c.month&(1<<uint(t.Month())) == 0:
			// First minute of the next month.
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
		case !c.dayMatches(t):
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
		case c.hour&(1<<uint(t.Hour())) == 0:
			// Add (not rebuild) so DST transitions cannot loop; minutes
			// are counted in local time so half-hour zones stay aligned.
			t = t.Add(time.Duration(60-t.Minute()) * time.Minute)
		case c.minute&(1<<uint(t.Minute())) == 0:
			t = t.Add(time.Minute)
		default:
			return t
		}
	}
	return time.Time{}
}
