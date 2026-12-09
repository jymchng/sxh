package hub

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// The model's cron tools (BG-22, REND-16; cc T-LOOP-01): the header is
// `CronCreate(<cron>: <prompt>)`, `CronDelete(<id>)` or `CronList`, and
// the result row `Scheduled <id> (<when>, next run <time>)`,
// `Cancelled <id>` or the job list.

func init() {
	transcript.RegisterTool("CronCreate", transcript.ToolRenderer{
		Title: "CronCreate",
		Arg: func(a json.RawMessage) string {
			c, p := argStr(a, "cron"), argStr(a, "prompt")
			if p == "" {
				return c
			}
			return c + ": " + cutRunes(strings.Join(strings.Fields(p), " "), 60)
		},
		Body: cronCreateRows,
	})
	transcript.RegisterTool("CronDelete", transcript.ToolRenderer{
		Title: "CronDelete",
		Arg:   func(a json.RawMessage) string { return argStr(a, "id") },
		Body: func(call, result *state.Item, c transcript.RenderCtx) []string {
			id, _ := resultData(result)["id"].(string)
			if id == "" {
				return nil
			}
			return []string{term.TruncateWith(connector(c)+"Cancelled "+c.O.Theme.Render(theme.TextStrong, clean(id)), c.W, c.O.Glyphs.Ellipsis)}
		},
	})
	transcript.RegisterTool("CronList", transcript.ToolRenderer{Title: "CronList", Body: cronListRows})
}

// cutRunes cuts s to n runes with an ellipsis.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// nextRunText is `, next run <time>` (empty when unknown).
func nextRunText(v any, c transcript.RenderCtx) string {
	s, _ := v.(string)
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return ""
	}
	return ", next run " + anim.FormatClock(t, c.O.Clock)
}

func cronCreateRows(call, result *state.Item, c transcript.RenderCtx) []string {
	data := resultData(result)
	id, _ := data["id"].(string)
	if id == "" {
		return nil
	}
	human, _ := data["human_schedule"].(string)
	line := connector(c) + "Scheduled " + c.O.Theme.Render(theme.TextStrong, clean(id)) + " " +
		c.O.Theme.Render(theme.Subtle, "("+clean(human)+nextRunText(data["next_run_at"], c)+")")
	return []string{term.TruncateWith(line, c.W, c.O.Glyphs.Ellipsis)}
}

func cronListRows(call, result *state.Item, c transcript.RenderCtx) []string {
	data := resultData(result)
	jobs, ok := data["jobs"].([]any)
	if !ok {
		return nil
	}
	th := c.O.Theme
	if len(jobs) == 0 {
		return []string{connector(c) + th.Render(theme.Subtle, "No scheduled jobs")}
	}
	var out []string
	for i, j := range jobs {
		m, _ := j.(map[string]any)
		id, _ := m["id"].(string)
		human, _ := m["human_schedule"].(string)
		rec, _ := m["recurring"].(bool)
		prompt, _ := m["prompt"].(string)
		kind := " (one-shot)"
		if rec {
			kind = " (recurring)"
		}
		// Claude Code marks a job that is not durable.
		if durable, ok := m["durable"].(bool); ok && !durable {
			kind += " [session-only]"
		}
		detail := clean(human) + kind + nextRunText(m["next_run_at"], c)
		if prompt != "" {
			detail += ": " + cutRunes(clean(prompt), 60)
		}
		lead := indent()
		if i == 0 {
			lead = connector(c)
		}
		out = append(out, term.TruncateWith(lead+th.Render(theme.TextStrong, clean(id))+" "+th.Render(theme.Subtle, detail), c.W, c.O.Glyphs.Ellipsis))
	}
	return out
}
