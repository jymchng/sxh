package scheduler

import (
	"regexp"
	"strconv"
	"time"
)

// Claude Code 2.1.337 shifts each job of the cron tools by a fixed
// per-job offset (the bundle's ybe, wJo, LNa): a recurring job runs up
// to half of its period late, at most 30 minutes; a one-shot job that
// lands on minute :00 or :30 runs up to 90 seconds early. The offset is
// a fraction taken from the job's id (I: its first 8 hexadecimal
// characters over 2^32), so a job keeps its offset. A job that runs
// every 5 minutes instead runs 15 seconds before the period ends,
// counted from its last run, which keeps the 5-minute prompt cache warm.
const (
	jitterRecurringFrac = 0.5
	jitterRecurringCap  = 30 * time.Minute
	jitterOneShotMax    = 90 * time.Second
	jitterOneShotMod    = 30
	jitterCacheLead     = 15 * time.Second
	jitterCachePeriod   = 5 * time.Minute
)

var everyNMinutes = regexp.MustCompile(`^\*/\d+ \* \* \* \*$`)

// Jittered reports a job of the cron tools (CronCreate): its run times
// carry Claude Code's per-job offset. Schedules made through the
// protocol and /loop run at their exact times.
func (s *Schedule) Jittered() bool {
	return s.Cron != "" && (s.CreatedBy == CreatedByAgent || s.CreatedBy == CreatedByAgentDurable)
}

// JitterFrac is the job's fraction in [0, 1): the leading hexadecimal
// characters of the first 8 characters of its id over 2^32 (0 when it
// has none), as JavaScript's parseInt(id.slice(0, 8), 16) / 2^32.
func JitterFrac(id string) float64 {
	if len(id) > 8 {
		id = id[:8]
	}
	n := 0
	for n < len(id) {
		c := id[n]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			break
		}
		n++
	}
	if n == 0 {
		return 0
	}
	v, err := strconv.ParseUint(id[:n], 16, 64)
	if err != nil {
		return 0
	}
	return float64(v) / 4294967296
}

// jitter returns the shifted run time of a job whose cron expression
// next matches at next (strictly after from).
func jitter(sch *Schedule, c *Cron, from, next time.Time) time.Time {
	frac := JitterFrac(sch.ID)
	if sch.MaxRuns == 1 {
		if next.In(time.Local).Minute()%jitterOneShotMod != 0 {
			return next
		}
		t := next.Add(-time.Duration(frac * float64(jitterOneShotMax)))
		if t.Before(from) {
			return from
		}
		return t
	}
	after := c.Next(next.In(time.Local)).UTC()
	if after.IsZero() {
		return next
	}
	period := after.Sub(next)
	if everyNMinutes.MatchString(sch.Cron) && period >= jitterCachePeriod && period-jitterCacheLead < jitterCachePeriod {
		return from.Add(period - jitterCacheLead)
	}
	shift := time.Duration(frac * jitterRecurringFrac * float64(period))
	if shift > jitterRecurringCap {
		shift = jitterRecurringCap
	}
	return next.Add(shift)
}
