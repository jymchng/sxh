package scheduler

import (
	"time"

	"github.com/sxh-io/sxh/internal/schedtext"
)

// HumanSchedule describes when a schedule fires: its cron in words (a
// cron job of one run as schedtext.HumanOnce words it), its interval, or
// "Once" for a one-shot wake-up.
func HumanSchedule(sch *Schedule) string {
	switch {
	case sch.Cron != "" && sch.MaxRuns == 1:
		return schedtext.HumanOnce(sch.Cron)
	case sch.Cron != "":
		return schedtext.HumanCron(sch.Cron)
	case sch.IntervalMS > 0:
		return schedtext.HumanInterval(time.Duration(sch.IntervalMS) * time.Millisecond)
	}
	return "Once"
}

// MaxPerSession is the configured cap on live schedules per session.
func (s *Service) MaxPerSession() int { return s.cfg.MaxPerSession }

// Expiry is the default lifetime of a recurring schedule.
func (s *Service) Expiry() time.Duration { return s.cfg.DefaultExpiry }
