// Package schedtext puts schedule timings into Claude Code's words. It is
// shared by sxh-daemon (the cron tools) and the terminal UI (the
// Background dialog), so it depends on nothing but the standard library.
package schedtext

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// HumanCron describes a five-field cron expression in words, as Claude
// Code's CronCreate does ("Every minute", "Every 5 minutes", "Every hour
// at :15", "Every day at 9:00 AM", "Weekdays at 9:00 AM", ...). An
// expression it has no words for is returned unchanged.
func HumanCron(expr string) string {
	f := strings.Fields(strings.TrimSpace(expr))
	if len(f) != 5 {
		return strings.TrimSpace(expr)
	}
	min, hour, dom, mon, dow := f[0], f[1], f[2], f[3], f[4]
	everyN := func(s string) (int, bool) {
		rest, ok := strings.CutPrefix(s, "*/")
		if !ok {
			return 0, false
		}
		n, err := strconv.Atoi(rest)
		return n, err == nil
	}
	num := func(s string) (int, bool) {
		if s == "" {
			return 0, false
		}
		for _, r := range s {
			if r < '0' || r > '9' {
				return 0, false
			}
		}
		n, err := strconv.Atoi(s)
		return n, err == nil
	}
	if hour == "*" && dom == "*" && mon == "*" && dow == "*" {
		if min == "*" {
			return "Every minute"
		}
		if n, ok := everyN(min); ok && n <= 60 {
			if n == 1 {
				return "Every minute"
			}
			return fmt.Sprintf("Every %d minutes", n)
		}
	}
	if m, ok := num(min); ok && hour == "*" && dom == "*" && mon == "*" && dow == "*" {
		if m == 0 {
			return "Every hour"
		}
		return fmt.Sprintf("Every hour at :%02d", m)
	}
	if m, ok := num(min); ok && dom == "*" && mon == "*" && dow == "*" {
		if n, ok := everyN(hour); ok && n <= 24 {
			at := ""
			if m != 0 {
				at = fmt.Sprintf(" at :%02d", m)
			}
			if n == 1 {
				return "Every hour" + at
			}
			return fmt.Sprintf("Every %d hours%s", n, at)
		}
	}
	m, ok1 := num(min)
	h, ok2 := num(hour)
	if !ok1 || !ok2 {
		return strings.Join(f, " ")
	}
	clock := clockText(h, m)
	if dom == "*" && mon == "*" {
		switch {
		case dow == "*":
			return "Every day at " + clock
		case dow == "1-5":
			return "Weekdays at " + clock
		}
		if d, ok := num(dow); ok && len(dow) == 1 {
			return "Every " + time.Weekday(d%7).String() + " at " + clock
		}
	}
	return strings.Join(f, " ")
}

// HumanOnce describes the cron expression of a one-shot task as Claude
// Code 2.1.358 does (live, probe auto-cron-more): "Once at 9:00 AM" for
// a minute and an hour on any day ("0 9 * * *"), and the expression
// itself otherwise ("* * * * *", "*/5 * * * *", "0 * * * *",
// "0 11 * * 1-5", "30 14 28 2 *"): the words of a recurring job ("Every
// 5 minutes", "Weekdays at …") would not be true of one run.
func HumanOnce(expr string) string {
	f := strings.Fields(strings.TrimSpace(expr))
	if len(f) != 5 {
		return strings.TrimSpace(expr)
	}
	if day, ok := strings.CutPrefix(HumanCron(expr), "Every day at "); ok {
		return "Once at " + day
	}
	return strings.Join(f, " ")
}

// clockText is "9:00 AM" (en-US, as Claude Code prints it).
func clockText(h, m int) string {
	return time.Date(2000, 1, 1, h, m, 0, 0, time.UTC).Format("3:04 PM")
}

// HumanInterval describes a fixed interval ("Every minute", "Every 10
// minutes", "Every 2 hours", "Every 30 seconds").
func HumanInterval(d time.Duration) string {
	unit := func(n int64, w string) string {
		if n == 1 {
			return "Every " + w
		}
		return fmt.Sprintf("Every %d %ss", n, w)
	}
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		return unit(int64(d/(24*time.Hour)), "day")
	case d >= time.Hour && d%time.Hour == 0:
		return unit(int64(d/time.Hour), "hour")
	case d >= time.Minute && d%time.Minute == 0:
		return unit(int64(d/time.Minute), "minute")
	}
	return unit(int64(d/time.Second), "second")
}
