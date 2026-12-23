package bundledskills

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// /loop as Claude Code 2.1.337 (bundle: registerLoopSkill and the
// loop-default module). sxh has the tools the texts name: CronCreate,
// CronDelete, ScheduleWakeup, Monitor and TaskStop. The fire-time
// sentinels (<<autonomous-loop>>, <<loop.md>> and their -dynamic forms)
// are expanded by ExpandLoopPrompt when a scheduled prompt fires.
//
// The texts are those of a session in Claude Code's default shape: not a
// cloud session, no brief mode (SendUserMessage), monitors bounded by
// timeout_ms, and a model that writes its status
// after the tool call.

// Loop sentinels (Claude Code's U_n, DLt, cgc, M6s).
const (
	SentinelAutonomous        = "<<autonomous-loop>>"
	SentinelAutonomousDynamic = "<<autonomous-loop-dynamic>>"
	SentinelLoopFile          = "<<loop.md>>"
	SentinelLoopFileDynamic   = "<<loop.md-dynamic>>"
)

// defaultLoopInterval is the interval of a /loop with no input.
const defaultLoopInterval = "10m"

// DefaultRecurringExpiryDays is Claude Code's recurringMaxAgeMs in days.
const DefaultRecurringExpiryDays = 30

var (
	loopIntervalRE = regexp.MustCompile(`^\d+[smhd]$`)
	loopEveryRE    = regexp.MustCompile(`(?i)^every\s+(\d+)\s*(s|sec|secs|second|seconds|m|min|mins|minute|minutes|h|hr|hrs|hour|hours|d|day|days)\s*$`)
)

func loop() Skill {
	return Skill{
		Name:            "loop",
		Aliases:         []string{"proactive"},
		MenuDescription: "Repeat a prompt or command on an interval (e.g. /loop 5m /foo)",
		Description:     "Run a prompt or slash command on a recurring interval (e.g. /loop 5m /foo). Omit the interval to let the model self-pace.",
		WhenToUse:       "When the user wants to set up a recurring task, poll for status, or run something repeatedly on an interval (e.g. \"check the deploy every 5 minutes\", \"keep running /babysit-prs\"). Do NOT invoke for one-off tasks.",
		ArgumentHint:    "[interval] [prompt]",
		Prompt:          loopPrompt,
	}
}

// RecurringExpiryDays is implemented by Facts that know the daemon's
// recurring-schedule expiry (schedules.recurring_expiry).
type RecurringExpiryDays interface{ RecurringExpiryDays() int }

func expiryDays(f Facts) string {
	if r, ok := f.(RecurringExpiryDays); ok {
		if d := r.RecurringExpiryDays(); d > 0 {
			return strconv.Itoa(d)
		}
	}
	return strconv.Itoa(DefaultRecurringExpiryDays)
}

// loopPrompt gives the Monitor call the session's longest time: the
// texts have a -p run's 10 minutes; a terminal session gets 30 (2.1.354,
// live, zst).
func loopPrompt(e Env) string {
	out := loopText(e)
	if t, ok := e.Facts.(TerminalFacts); ok && t.Terminal() {
		out = strings.NewReplacer("`timeout_ms: 600000`", "`timeout_ms: 1800000`",
			"expires after at most 10 minutes", "expires after at most 30 minutes").Replace(out)
	}
	return out
}

func loopText(e Env) string {
	input := strings.TrimSpace(e.Args)
	every := loopEveryRE.FindStringSubmatch(input)
	empty := input == ""
	if empty || loopIntervalRE.MatchString(input) || every != nil {
		interval := input
		switch {
		case every != nil:
			interval = everyInterval(every)
		case empty:
			interval = defaultLoopInterval
		}
		var file *LoopFile
		if e.Facts != nil {
			if f, ok := e.Facts.LoopFile(); ok {
				file = &f
			}
		}
		return loopDefault(file, empty, interval, expiryDays(e.Facts))
	}
	return strings.NewReplacer("{{INPUT}}", input, "{{DAYS}}", expiryDays(e.Facts)).Replace(text("loop/prompt.md"))
}

// everyInterval is Claude Code's L(): "every 5 minutes" -> "5m".
func everyInterval(m []string) string {
	unit := strings.ToLower(m[2])
	switch {
	case strings.HasPrefix(unit, "s"):
		return m[1] + "s"
	case strings.HasPrefix(unit, "h"):
		return m[1] + "h"
	case strings.HasPrefix(unit, "d"):
		return m[1] + "d"
	}
	return m[1] + "m"
}

// loopDefault is Claude Code's v(): /loop with no prompt runs the
// loop.md tasks, or the autonomous default, now and then on a cron
// (interval) or self-paced (no input at all).
func loopDefault(f *LoopFile, dynamic bool, interval, days string) string {
	name := "auto-"
	r := []string{"{{IV}}", interval, "{{DAYS}}", days, "{{PREAMBLE}}", text("loop/preamble.md")}
	if f != nil {
		name = "file-"
		r = append(r, "{{PATH}}", f.Path, "{{CONTENT}}", f.Content)
	}
	if dynamic {
		name += "dynamic.md"
	} else {
		name += "cron.md"
	}
	return strings.NewReplacer(r...).Replace(text("loop/" + name))
}

// Loop file limits (Claude Code: s = 25000 characters; reads stop at
// (s+1)*3 bytes).
const (
	loopFileMax  = 25000
	loopFileRead = (loopFileMax + 1) * 3
)

// LoopFilePaths are the places of loop.md, in order: the project's
// .sxh/loop.md, then the user's ~/.sxh/loop.md.
func LoopFilePaths(workspace, userDir string) []string {
	var out []string
	if workspace != "" {
		out = append(out, filepath.Join(workspace, ".sxh", "loop.md"))
	}
	if userDir != "" {
		out = append(out, filepath.Join(userDir, "loop.md"))
	}
	return out
}

// ReadLoopFile reads the first loop.md that exists and is not blank
// (Claude Code's readLoopFileAsync: the project's, else the user's),
// cut at 25000 characters with Claude Code's warning.
func ReadLoopFile(paths ...string) (LoopFile, bool) {
	for _, p := range paths {
		fh, err := os.Open(p)
		if err != nil {
			continue
		}
		buf := make([]byte, loopFileRead)
		n, _ := readFull(fh, buf)
		fh.Close()
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			continue
		}
		raw := string(buf[:n])
		content := strings.TrimSpace(raw)
		if content == "" {
			continue // a blank file counts as none
		}
		return LoopFile{Path: p, Content: truncateLoopFile(content, n >= loopFileRead)}, true
	}
	return LoopFile{}, false
}

func readFull(f *os.File, buf []byte) (int, error) {
	n := 0
	for n < len(buf) {
		m, err := f.Read(buf[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// truncateLoopFile is Claude Code's N().
func truncateLoopFile(s string, truncated bool) string {
	if utf8.RuneCountInString(s) <= loopFileMax && !truncated {
		return s
	}
	r := []rune(s)
	cut := min(loopFileMax, len(r))
	if i := strings.LastIndex(string(r[:cut]), "\n"); i > 0 {
		return s[:i] + "\n\n> WARNING: loop.md was truncated to 25000 bytes. Keep the task list concise."
	}
	return string(r[:cut]) + "\n\n> WARNING: loop.md was truncated to 25000 bytes. Keep the task list concise."
}

// LoopState is what a session's fired loop prompts remember (Claude
// Code's autonomousPreambleDelivered and lastLoopFileDelivered).
type LoopState struct {
	mu                  sync.Mutex
	preambleDelivered   bool
	lastFileDelivered   string
	lastFileDeliveredOK bool
}

// preambleMarker is Claude Code's w: the autonomous default was
// delivered in place of a loop.md.
const preambleMarker = "__autonomous_preamble__"

// ExpandLoopPrompt resolves a fired prompt that is one of the loop
// sentinels into the text the model receives (Claude Code's Zxc). ok is
// false for any other prompt, which is delivered as it is. file reads
// loop.md at fire time.
func ExpandLoopPrompt(st *LoopState, prompt string, file func() (LoopFile, bool)) (string, bool) {
	switch prompt {
	case SentinelAutonomous, SentinelAutonomousDynamic:
		tick := text("loop/tick-L.md")
		if prompt == SentinelAutonomousDynamic {
			tick = text("loop/tick-R.md")
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.preambleDelivered || st.lastFileDeliveredOK {
			return tick, true
		}
		st.preambleDelivered = true
		return text("loop/preamble.md") + "\n\n---\n\n" + tick, true
	case SentinelLoopFile, SentinelLoopFileDynamic:
		dynamic := prompt == SentinelLoopFileDynamic
		f, ok := LoopFile{}, false
		if file != nil {
			f, ok = file()
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		if ok {
			tick := text("loop/tick-C.md")
			if dynamic {
				tick = text("loop/tick-x.md")
			}
			if st.lastFileDeliveredOK && st.lastFileDelivered == f.Content {
				return tick, true
			}
			st.lastFileDelivered, st.lastFileDeliveredOK = f.Content, true
			return "# /loop tick — tasks from " + f.Path + "\n\nThe user configured a loop-tasks file. Work through the tasks defined below; these are the instructions for this tick and every subsequent tick (the reminder on later fires refers back to this message).\n\n---\n\n" + f.Content + "\n\n---\n\n" + tick, true
		}
		tick := text("loop/tick-L.md")
		if dynamic {
			tick = text("loop/tick-M.md")
		}
		if (st.lastFileDeliveredOK && st.lastFileDelivered == preambleMarker) || st.preambleDelivered {
			return tick, true
		}
		st.lastFileDelivered, st.lastFileDeliveredOK = preambleMarker, true
		st.preambleDelivered = true
		return text("loop/preamble.md") + "\n\n---\n\n" + tick, true
	}
	return "", false
}
