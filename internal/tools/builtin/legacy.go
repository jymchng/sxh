package builtin

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/ccdefs"
)

// Claude Code 2.1.339 gives the Claude models that take no
// mid-conversation system message (providers.LegacyClaude) older, longer
// texts of Agent, Bash, Edit, Read, Write and AskUserQuestion, and says
// "<system-reminder>" where the current texts say "a message from the
// system" (parity harness model/id and model/id-tui, 2026-12-10).
// LegacyDefinition gives a definition that text, with sxh's own edits
// of the current text carried over.

// reminderWording are the current texts' words and the older ones.
var reminderWording = []string{
	"a listing from the system", "a system-reminder listing",
	"in a message from the system", "in <system-reminder> messages",
	"in messages from the system", "in <system-reminder> messages",
	"(you'll see a message from the system confirming it)", "(you'll see a system-reminder confirming it)",
	"(a message from the system confirms it)", "(a system-reminder confirms it)",
}

// legacyAskReserve is the paragraph the older AskUserQuestion text does
// not have.
const legacyAskReserve = "Reserve this for decisions where the user's answer changes what you do next — not for choices with a conventional default or facts you can verify in the codebase yourself. In those cases pick the obvious option, mention it in your response, and proceed.\n\n"

// The older Bash text's sentences sxh edits: the attribution (sxh adds
// none, owner decision 2026-12-08), the timeouts and the background
// bullet.
const (
	legacyCommitAttribution = "Create the commit with a message, ending with the attribution lines given in the conversation's system-reminder, when one is present."
	legacyPRAttribution     = " End the body with the attribution lines given in the conversation's system-reminder, when one is present."
	legacyTimeouts          = "(up to 600000ms / 10 minutes for a foreground command). By default, your command will timeout after 120000ms (2 minutes)."
	legacyBackgroundLimit   = "in the background (default 600000ms / 10 minutes, max 7200000ms / 2 hours)"
	legacyBackgroundBullet  = "\n - You can use the `run_in_background` parameter"
)

var (
	bashTimeouts        = regexp.MustCompile(`default (\d+), max (\d+) for a foreground command`)
	bashBackgroundLimit = regexp.MustCompile(`in the background \(default (\d+), max (\d+)\)`)
)

// ReminderWording is d with only the older words: Claude Code 2.1.351
// gives claude-opus-4-8 the current texts worded that way (live,
// 2026-12-20: its prompt speaks of <system-reminder> tags, although
// the model takes mid-conversation system messages;
// docs/cc-parity/captures/cc-2.1.351/close351/models/).
func ReminderWording(d tools.Definition) tools.Definition {
	for i := 0; i < len(reminderWording); i += 2 {
		d.Description = strings.ReplaceAll(d.Description, reminderWording[i], reminderWording[i+1])
	}
	return d
}

// LegacyDefinition is d with Claude Code's older text (see above);
// headless selects the -p session's text. A tool without an older text,
// or whose text sxh changed beyond the edits carried over, only gets the
// older wording.
func LegacyDefinition(d tools.Definition, headless bool) tools.Definition {
	desc := d.Description
	for i := 0; i < len(reminderWording); i += 2 {
		desc = strings.ReplaceAll(desc, reminderWording[i], reminderWording[i+1])
	}
	old, ok := ccdefs.LegacyDescription(d.Name, headless)
	switch {
	case d.Name == ToolAskUserQuestion:
		desc = strings.Replace(desc, legacyAskReserve, "", 1)
	case !ok:
	case d.Name == TaskToolName:
		fork := agentInteractiveFork
		if headless {
			fork = agentHeadlessFork
		}
		if strings.Contains(desc, agentForkSentence) && strings.Contains(desc, fork) {
			desc = old
		}
	case d.Name == "Bash":
		desc = legacyBash(old, desc, string(d.InputSchema))
	case d.Name == "Read":
		desc = strings.ReplaceAll(old, "Claude Code", "sxh")
	case d.Name == "WebSearch" && !strings.Contains(desc, "US-only."):
		// Another search engine than Anthropic's (web.SearchTool).
		desc = strings.Replace(old, "\n  - Web search is only available in the US", "", 1)
	default:
		desc = old
	}
	d.Description = desc
	return d
}

// legacyBash is the older Bash text with the edits of the current one
// (cur): no attribution, the configured timeouts, no background bullet
// without run_in_background, the sandbox section.
func legacyBash(old, cur, schema string) string {
	s := strings.Replace(old, legacyCommitAttribution, "Create the commit with a message.", 1)
	s = strings.Replace(s, legacyPRAttribution, "", 1)
	if m := bashTimeouts.FindStringSubmatch(cur); m != nil && (m[1] != "120000" || m[2] != "600000") {
		def, _ := strconv.ParseInt(m[1], 10, 64)
		max, _ := strconv.ParseInt(m[2], 10, 64)
		s = strings.Replace(s, legacyTimeouts, fmt.Sprintf("(up to %dms / %s for a foreground command). By default, your command will timeout after %dms (%s).",
			max, minutes(max), def, minutes(def)), 1)
	}
	if m := bashBackgroundLimit.FindStringSubmatch(cur); m != nil {
		// An SDK host has 30 minutes where -p has 10 (Claude Code
		// 2.1.358, live, parity run autocompact/refill).
		def, _ := strconv.ParseInt(m[1], 10, 64)
		max, _ := strconv.ParseInt(m[2], 10, 64)
		s = strings.Replace(s, legacyBackgroundLimit, fmt.Sprintf("in the background (default %dms / %s, max %dms / %s)", def, minutes(def), max, hours(max)), 1)
	}
	if !strings.Contains(schema, `"run_in_background"`) {
		if i := strings.Index(s, legacyBackgroundBullet); i >= 0 {
			if j := strings.Index(s[i+1:], "\n"); j >= 0 {
				s = s[:i] + s[i+1+j:]
			} else {
				s = s[:i]
			}
		}
	}
	if i := strings.Index(cur, "\n\n# Sandbox\n"); i >= 0 {
		s += cur[i:]
	}
	return s
}

// hours names a duration of whole hours so ("2 hours"), another one as
// minutes does.
func hours(ms int64) string {
	if h := ms / 3600000; ms%3600000 == 0 && h > 0 {
		if h == 1 {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", h)
	}
	return minutes(ms)
}

// minutes names a duration in milliseconds as the older Bash text does
// ("10 minutes", "2 minutes"); a duration that is not whole minutes is
// named in seconds.
func minutes(ms int64) string {
	unit, n := "minute", ms/60000
	if ms%60000 != 0 {
		unit, n = "second", ms/1000
	}
	if n == 1 {
		return "1 " + unit
	}
	return strconv.FormatInt(n, 10) + " " + unit + "s"
}
