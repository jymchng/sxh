package transcript

import (
	"bytes"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Other tool lines (REND-16, Claude Code's wording):
//
//	● Skill(review)
//	  ⎿  Loaded skill
//	● ScheduleWakeup(in 5m: check the build)
//	  ⎿  Scheduled sch_1 (next run 12:58)
//	● Monitor(build log)
//	  ⎿  Monitor started · task mon_1 · timeout 5m
//	● github - create_issue (MCP)(title: "Crash", body: "…")
//
// The monitor renderer is registered by the hub stream; the app wraps it
// with MonitorBody.
func init() {
	RegisterTool("Skill", ToolRenderer{
		Title: "Skill",
		Arg: func(a json.RawMessage) string {
			name := argString(a, "skill")
			if name == "" {
				name = argString(a, "name")
			}
			return strings.TrimPrefix(name, "/")
		},
		Body: func(_, res *state.Item, c RenderCtx) []string {
			row := "Loaded skill"
			if res != nil {
				switch n := res.ResultInfo().SkillTools; {
				case n == 1:
					row += " · 1 tool allowed"
				case n > 1:
					row += " · " + strconv.Itoa(n) + " tools allowed"
				}
			}
			return oneResultRow(row, theme.Spec{}, c)
		},
		// Claude Code 2.1.358 (live, case sk12) names a custom command
		// with its slash: `● Skill(/latecmd)`. The result says so
		// (`skill_command`).
		Whole: func(call, res *state.Item, c RenderCtx) []string {
			if c.O.Detailed || res == nil {
				return nil
			}
			var in struct {
				Command bool `json:"skill_command"`
			}
			if json.Unmarshal(res.Content, &in) != nil || !in.Command {
				return nil
			}
			r, _ := toolRenderer("Skill")
			v := inspectTool(c.S, call)
			return append(fitLines(toolHeaderOf(v, "Skill", "/"+r.Arg(v.args), c), c.W), r.Body(call, res, c)...)
		},
	})
	// Claude Code draws EnterPlanMode as "Entered plan mode" (its
	// result text is for the model only).
	RegisterTool("EnterPlanMode", ToolRenderer{
		Title: "EnterPlanMode",
		Body: func(_, _ *state.Item, c RenderCtx) []string {
			return oneResultRow("Entered plan mode", theme.Spec{}, c)
		},
	})
	// Claude Code 2.1.337 draws nothing for ScheduleWakeup
	// (userFacingName "", renderToolUseMessage null): the model's text
	// says what it scheduled. Title, Arg and Body serve the approval
	// dialog and views that list calls.
	RegisterTool("ScheduleWakeup", ToolRenderer{
		Title:  "ScheduleWakeup",
		Arg:    wakeupArg,
		Body:   wakeupBody,
		Hidden: true,
	})
	// Claude Code 2.1.358 draws nothing for EndConversation's calls, in
	// the detailed view either (live, captures/cc-2.1.358/flags/
	// end-conversation.txt): the boxed notice says the conversation
	// ended.
	RegisterTool("EndConversation", ToolRenderer{Title: "EndConversation", Hidden: true})
	// Nor for MarkChapter's (2.1.358 with CLAUDE_CODE_ENABLE_CHAPTERS,
	// live, parity run oddcli2/chapters-tui).
	RegisterTool("MarkChapter", ToolRenderer{Title: "MarkChapter", Hidden: true})
	// Nor for ToolSearch's (2.1.358, live: a `select:` query and a
	// keyword query, brief and detailed views).
	RegisterTool("ToolSearch", ToolRenderer{Title: "ToolSearch", Hidden: true})
}

// oneResultRow is a single "  ⎿  <text>" row.
func oneResultRow(txt string, sp theme.Spec, c RenderCtx) []string {
	return fitLines(resultBlock(wrapSpans([]span{{text: txt, sp: sp}}, c.W-ResultIndent, c.W-ResultIndent), c), c.W)
}

func wakeupArg(a json.RawMessage) string {
	var v struct {
		Delay  float64 `json:"delaySeconds"`
		Legacy float64 `json:"delay_seconds"` // sxh 0.1.34
		Prompt string  `json:"prompt"`
	}
	_ = json.Unmarshal(a, &v)
	if v.Delay <= 0 {
		v.Delay = v.Legacy
	}
	if v.Delay <= 0 {
		return v.Prompt
	}
	return "in " + formatTimeout(time.Duration(v.Delay)*time.Second) + ": " + v.Prompt
}

var wakeupRe = regexp.MustCompile(`^Wake-up (\S+) scheduled for (\S+)`)

// wakeupBody: "Scheduled <id> (next run <time>)" from the tool's output.
func wakeupBody(_, result *state.Item, c RenderCtx) []string {
	_, out, _ := toolResult(result)
	m := wakeupRe.FindStringSubmatch(out)
	if m == nil {
		return nil
	}
	txt := "Scheduled " + m[1]
	if at, err := time.Parse(time.RFC3339, strings.TrimSuffix(m[2], ".")); err == nil {
		txt += " (next run " + anim.FormatClock(at, c.O.Clock) + ")"
	}
	return oneResultRow(txt, theme.Spec{}, c)
}

var (
	monitorRe = regexp.MustCompile(`^Monitor (\S+) started on process \S+?(?:, deadline (\S+?))?[,.]`)
	// monitorCCRe is the Claude Code form of the result (TOOL-33).
	monitorCCRe = regexp.MustCompile(`^Monitor started \(task (\S+?), (?:timeout (\d+)ms|no timeout)\)`)
	// monitorCC337Re is Claude Code 2.1.337's form (BG-36): "expires in
	// 5m unless the source ends first; …" or "persistent — …".
	monitorCC337Re = regexp.MustCompile(`^Monitor started \(task (\S+?), (?:expires in ((?:\d+[dhms] ?)+) unless|persistent\b)`)
)

// MonitorBody renders a started monitor as Claude Code does:
// "Monitor started · task <id> · timeout <t>" (nil: the default body).
func MonitorBody(_, result *state.Item, c RenderCtx) []string {
	_, out, _ := toolResult(result)
	m := monitorRe.FindStringSubmatch(out)
	if m == nil {
		if m = monitorCCRe.FindStringSubmatch(out); m != nil && m[2] != "" {
			m[2] += "ms"
		}
	}
	if m == nil {
		if m = monitorCC337Re.FindStringSubmatch(out); m != nil {
			m[2] = strings.ReplaceAll(m[2], " ", "")
		}
	}
	if m == nil || strings.Contains(out, "It already ended") {
		return nil
	}
	g := c.O.Glyphs
	txt := "Monitor started " + g.Sep + " task " + m[1]
	if d, err := time.ParseDuration(m[2]); err == nil && d > 0 {
		txt += " " + g.Sep + " timeout " + formatTimeout(d)
	}
	return oneResultRow(txt, theme.Spec{}, c)
}

// mcpTitle is the header of an MCP tool call, `mcp__<server>__<tool>`:
// "<server> - <tool> (MCP)" with the arguments as `key: value` pairs.
func mcpTitle(name string, args json.RawMessage) (title, arg string, ok bool) {
	rest, found := strings.CutPrefix(name, "mcp__")
	if !found {
		return "", "", false
	}
	server, tool, found := strings.Cut(rest, "__")
	if !found || server == "" || tool == "" {
		return "", "", false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(args, &m) == nil {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			var b bytes.Buffer
			var s string
			if json.Unmarshal(m[k], &s) == nil && s != "" {
				// The daemon's JSON writes & as \u0026: show the character.
				enc := json.NewEncoder(&b)
				enc.SetEscapeHTML(false)
				_ = enc.Encode(s)
				b.Truncate(b.Len() - 1) // the encoder's line break
			} else if json.Compact(&b, m[k]) != nil {
				b.Reset()
				b.Write(m[k])
			}
			parts = append(parts, k+": "+b.String())
		}
		arg = strings.Join(parts, ", ")
	}
	return server + " - " + tool + " (MCP)", arg, true
}
