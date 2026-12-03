package usage

import (
	"context"
	"sort"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// Stats builds the activity aggregate of runtime.usage {stats: true}
// (SESS-24): per-day buckets with per-model tokens, the request count per
// hour of day, streaks, active days, the favourite model, the longest
// session and the busiest day and hour. Days and hours are in loc (the
// client's time zone). A zero since covers the whole history; the range
// then starts at the first active day. Tokens count input, output, cache
// reads and cache writes.
func (s *Service) Stats(ctx context.Context, since time.Time, loc *time.Location) (*dto.UsageStats, error) {
	if loc == nil {
		loc = time.UTC
	}
	buckets, err := s.repo.RuntimeBucketsTx(ctx, s.db, since)
	if err != nil {
		return nil, err
	}
	out := &dto.UsageStats{Timezone: loc.String(), Days: []dto.UsageDay{}, Hours: make([]int64, 24)}
	type dayAcc struct {
		day      dto.UsageDay
		sessions map[string]bool
		models   map[[2]string]int64
	}
	days := map[string]*dayAcc{}
	modelTokens := map[[2]string]int64{}
	type span struct{ first, last int64 }
	sessions := map[string]*span{}
	for _, b := range buckets {
		at := time.Unix(0, b.Slot).In(loc)
		key := at.Format("2006-01-02")
		d := days[key]
		if d == nil {
			d = &dayAcc{day: dto.UsageDay{Date: key}, sessions: map[string]bool{}, models: map[[2]string]int64{}}
			days[key] = d
		}
		tok := b.InputTokens + b.OutputTokens + b.CacheReadTokens + b.CacheWriteTokens
		d.day.Input += b.InputTokens
		d.day.Output += b.OutputTokens
		d.day.CacheRead += b.CacheReadTokens
		d.day.CacheWrite += b.CacheWriteTokens
		d.day.Tokens += tok
		d.day.Requests += b.Requests
		d.sessions[b.SessionID] = true
		m := [2]string{b.Provider, b.Model}
		d.models[m] += tok
		modelTokens[m] += tok
		out.Hours[at.Hour()] += b.Requests
		out.TotalTokens += tok
		if sp := sessions[b.SessionID]; sp == nil {
			sessions[b.SessionID] = &span{b.First, b.Last}
		} else {
			sp.first, sp.last = min(sp.first, b.First), max(sp.last, b.Last)
		}
	}
	out.Sessions = int64(len(sessions))
	if len(days) == 0 {
		out.RangeDays = rangeDays(since, "", s.now(), loc)
		return out, nil
	}

	keys := make([]string, 0, len(days))
	for k := range days {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		d := days[k]
		d.day.Sessions = int64(len(d.sessions))
		for m, t := range d.models {
			d.day.ByModel = append(d.day.ByModel, dto.ModelTokens{Provider: m[0], Model: m[1], Tokens: t})
		}
		sortModelTokens(d.day.ByModel)
		out.Days = append(out.Days, d.day)
		if out.MostActiveDay == nil || d.day.Tokens > out.MostActiveDay.Tokens {
			out.MostActiveDay = &dto.DayTokens{Date: k, Tokens: d.day.Tokens}
		}
	}
	out.ActiveDays = int64(len(keys))
	out.RangeDays = rangeDays(since, keys[0], s.now(), loc)

	var fav []dto.ModelTokens
	for m, t := range modelTokens {
		fav = append(fav, dto.ModelTokens{Provider: m[0], Model: m[1], Tokens: t})
	}
	sortModelTokens(fav)
	if len(fav) > 0 && fav[0].Tokens > 0 {
		out.FavoriteModel = &fav[0]
	}

	peak, peakN := 0, int64(0)
	for h, n := range out.Hours {
		if n > peakN {
			peak, peakN = h, n
		}
	}
	if peakN > 0 {
		out.PeakHour = &peak
	}

	var longest *dto.SessionSpan
	for id, sp := range sessions {
		d := time.Duration(sp.last - sp.first).Milliseconds()
		if longest == nil || d > longest.DurationMS || (d == longest.DurationMS && id < longest.SessionID) {
			longest = &dto.SessionSpan{SessionID: id, DurationMS: d}
		}
	}
	out.LongestSession = longest

	out.CurrentStreak, out.LongestStreak = streaks(keys, s.now().In(loc))
	return out, nil
}

func sortModelTokens(m []dto.ModelTokens) {
	sort.Slice(m, func(i, j int) bool {
		if m[i].Tokens != m[j].Tokens {
			return m[i].Tokens > m[j].Tokens
		}
		if m[i].Provider != m[j].Provider {
			return m[i].Provider < m[j].Provider
		}
		return m[i].Model < m[j].Model
	})
}

// rangeDays is the number of calendar days the report covers, today
// included: from since's day, else from the first active day (0 when
// there is none).
func rangeDays(since time.Time, first string, now time.Time, loc *time.Location) int64 {
	today := civil(now.In(loc))
	var start time.Time
	switch {
	case !since.IsZero():
		start = civil(since.In(loc))
	case first != "":
		start, _ = time.Parse("2006-01-02", first)
	default:
		return 0
	}
	if start.After(today) {
		return 0
	}
	return int64(today.Sub(start).Hours()/24) + 1
}

// civil is the calendar day of t as a UTC midnight (day arithmetic
// without DST surprises).
func civil(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// streaks returns the current streak (consecutive active days ending
// today, or yesterday while today has no activity yet) and the longest
// one. days are sorted "2006-01-02" keys.
func streaks(days []string, now time.Time) (current, longest int64) {
	var prev time.Time
	run := int64(0)
	for i, k := range days {
		d, _ := time.Parse("2006-01-02", k)
		if i > 0 && d.Sub(prev) == 24*time.Hour {
			run++
		} else {
			run = 1
		}
		longest = max(longest, run)
		prev = d
	}
	today := civil(now)
	if len(days) > 0 {
		if last := prev; last.Equal(today) || last.Equal(today.Add(-24*time.Hour)) {
			current = run
		}
	}
	return current, longest
}
