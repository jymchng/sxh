package anim

import (
	"fmt"
	"strings"
	"time"
)

// TimeFormat is how times are shown, from Claude Code's timeFormat and
// timeZone settings: a 12- or 24-hour clock, 24-hour UTC with a "Z"
// ("18:05Z"), or a strftime pattern, in a time zone.
type TimeFormat struct {
	// H24 is the 24-hour clock; UTC shows UTC times with a "Z".
	H24, UTC bool
	// Pattern is a strftime pattern that replaces the clock ("" = none).
	Pattern string
	// Loc is the time zone (nil = the system's).
	Loc *time.Location
}

// Clock24 is the 24-hour clock in the system time zone.
func Clock24() TimeFormat { return TimeFormat{H24: true} }

// maxPattern bounds a timeFormat pattern (Claude Code's 100 code units).
const maxPattern = 100

// ParseClock reads timeFormat and timeZone: "12-hour", "24-hour",
// "24-hour-utc" (always UTC), a value containing "%" (a strftime
// pattern), anything else "auto", where auto24 decides the clock. An
// unknown zone is the system's.
func ParseClock(format, zone string, auto24 bool) TimeFormat {
	c := TimeFormat{H24: auto24}
	if zone != "" {
		if l, err := time.LoadLocation(zone); err == nil {
			c.Loc = l
		}
	}
	switch format {
	case "12-hour":
		c.H24 = false
	case "24-hour":
		c.H24 = true
	case "24-hour-utc":
		c.H24, c.UTC, c.Loc = true, true, time.UTC
	default:
		if p := strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, format); strings.Contains(p, "%") {
			if r := []rune(p); len(r) > maxPattern {
				p = string(r[:maxPattern])
			}
			c.Pattern = p
		}
	}
	return c
}

func (c TimeFormat) in(t time.Time) time.Time {
	if c.Loc != nil {
		return t.In(c.Loc)
	}
	return t.Local()
}

// Format is the time of day: "3:04 PM", "15:04", "15:04Z" or the pattern.
func (c TimeFormat) Format(t time.Time) string {
	t = c.in(t)
	switch {
	case c.Pattern != "":
		return Strftime(c.Pattern, t)
	case c.UTC:
		return t.Format("15:04") + "Z"
	case c.H24:
		return t.Format("15:04")
	}
	return t.Format("3:04 PM")
}

// FormatPadded is Format with a two-digit hour ("09:54 AM"), as the
// detailed transcript stamps a message (Claude Code 2.1.358, live).
func (c TimeFormat) FormatPadded(t time.Time) string {
	if c.Pattern != "" || c.UTC || c.H24 {
		return c.Format(t)
	}
	return c.in(t).Format("03:04 PM")
}

// FormatSeconds is the time with seconds ("03:04:05 PM", "15:04:05",
// "15:04:05Z") or the pattern.
func (c TimeFormat) FormatSeconds(t time.Time) string {
	t = c.in(t)
	switch {
	case c.Pattern != "":
		return Strftime(c.Pattern, t)
	case c.UTC:
		return t.Format("15:04:05") + "Z"
	case c.H24:
		return t.Format("15:04:05")
	}
	return t.Format("03:04:05 PM")
}

// Strftime formats t with a C strftime pattern (the POSIX conversions;
// an unknown one is kept as written).
func Strftime(pattern string, t time.Time) string {
	var b strings.Builder
	rs := []rune(pattern)
	for i := 0; i < len(rs); i++ {
		if rs[i] != '%' || i+1 == len(rs) {
			b.WriteRune(rs[i])
			continue
		}
		i++
		switch rs[i] {
		case '%':
			b.WriteByte('%')
		case 'Y':
			fmt.Fprintf(&b, "%d", t.Year())
		case 'C':
			fmt.Fprintf(&b, "%02d", t.Year()/100)
		case 'y':
			fmt.Fprintf(&b, "%02d", t.Year()%100)
		case 'm':
			fmt.Fprintf(&b, "%02d", int(t.Month()))
		case 'd':
			fmt.Fprintf(&b, "%02d", t.Day())
		case 'e':
			fmt.Fprintf(&b, "%2d", t.Day())
		case 'j':
			fmt.Fprintf(&b, "%03d", t.YearDay())
		case 'H':
			fmt.Fprintf(&b, "%02d", t.Hour())
		case 'k':
			fmt.Fprintf(&b, "%2d", t.Hour())
		case 'I':
			fmt.Fprintf(&b, "%02d", hour12(t))
		case 'l':
			fmt.Fprintf(&b, "%2d", hour12(t))
		case 'M':
			fmt.Fprintf(&b, "%02d", t.Minute())
		case 'S':
			fmt.Fprintf(&b, "%02d", t.Second())
		case 'p':
			b.WriteString(t.Format("PM"))
		case 'P':
			b.WriteString(strings.ToLower(t.Format("PM")))
		case 'a':
			b.WriteString(t.Format("Mon"))
		case 'A':
			b.WriteString(t.Format("Monday"))
		case 'b', 'h':
			b.WriteString(t.Format("Jan"))
		case 'B':
			b.WriteString(t.Format("January"))
		case 'u':
			wd := int(t.Weekday())
			if wd == 0 {
				wd = 7
			}
			fmt.Fprintf(&b, "%d", wd)
		case 'w':
			fmt.Fprintf(&b, "%d", int(t.Weekday()))
		case 'Z':
			b.WriteString(t.Format("MST"))
		case 'z':
			b.WriteString(t.Format("-0700"))
		case 's':
			fmt.Fprintf(&b, "%d", t.Unix())
		case 'T':
			b.WriteString(t.Format("15:04:05"))
		case 'R':
			b.WriteString(t.Format("15:04"))
		case 'D':
			b.WriteString(t.Format("01/02/06"))
		case 'F':
			b.WriteString(t.Format("2006-01-02"))
		case 'r':
			b.WriteString(t.Format("03:04:05 PM"))
		case 'c':
			b.WriteString(t.Format("Mon Jan  2 15:04:05 2006"))
		case 'x':
			b.WriteString(t.Format("01/02/06"))
		case 'X':
			b.WriteString(t.Format("15:04:05"))
		case 'n':
			b.WriteByte(' ')
		case 't':
			b.WriteByte(' ')
		default:
			b.WriteRune('%')
			b.WriteRune(rs[i])
		}
	}
	return b.String()
}

func hour12(t time.Time) int {
	h := t.Hour() % 12
	if h == 0 {
		h = 12
	}
	return h
}

// Stamp is a message time relative to now, as Claude Code's chat view
// labels messages: the time today ("3:04 PM"), the weekday within the
// week ("Monday 3:04 PM"), the weekday and date before that ("Monday,
// Dec 3, 3:04 PM"). Days are counted in the format's time zone.
func (c TimeFormat) Stamp(t, now time.Time) string {
	lt, ln := c.in(t), c.in(now)
	y1, m1, d1 := lt.Date()
	y2, m2, d2 := ln.Date()
	days := int(time.Date(y2, m2, d2, 0, 0, 0, 0, time.UTC).Sub(time.Date(y1, m1, d1, 0, 0, 0, 0, time.UTC)).Hours() / 24)
	switch {
	case days == 0:
		return c.Format(t)
	case days > 0 && days < 7:
		return lt.Format("Monday") + " " + c.Format(t)
	}
	return lt.Format("Monday, Jan 2") + ", " + c.Format(t)
}
