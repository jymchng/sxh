package hub

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

func tmBlock(from, color, summary, body string) string {
	open := `<teammate-message teammate_id="` + from + `"`
	if color != "" {
		open += ` color="` + color + `"`
	}
	if summary != "" {
		open += ` summary="` + summary + `"`
	}
	return open + ">\n" + body + "\n</teammate-message>"
}

func mailRows(t *testing.T, text string, w int, detailed bool) []string {
	t.Helper()
	f := newFx(t)
	rows, ok := teammateMailRows(text, transcript.RenderCtx{S: f.s, W: w, O: transcript.Options{Theme: theme.Default(), Glyphs: term.Unicode, Now: t0, Detailed: detailed}})
	if !ok {
		t.Fatalf("not team mail: %q", text)
	}
	for i, r := range rows {
		if term.Width(r) > w {
			t.Errorf("row %d is %d cells wide, over %d: %q", i, term.Width(r), w, r)
		}
	}
	return strings.Split(plain(rows), "\n")
}

const (
	tmShutdownID = "shutdown-1797122431290@mate"
	tmInstr      = `This is a shutdown request. To approve it, call SendMessage with exactly this input, where "message" is a JSON object rather than a string: {"to":"team-lead","message":{"type":"shutdown_response","request_id":"shutdown-1797122431290@mate","approve":true}}. Approving ends your process; a plain-text acknowledgment does not shut you down. To decline, for example because you're mid-task, send the same input with "approve": false and a "reason".`
)

// AGENT-16, MSG-22: every kind of team mail, as Claude Code 2.1.341
// draws it at 100 columns (docs/cc-parity/captures/cc-2.1.341/team-mail;
// the code is the 2.1.337 bundle's uu, LT, NT, ki, bi, dn, hT, nx, dx,
// ux). The rows are the captures', the first blank row being the
// block's own margin.
func TestTeamMailAsClaudeCode(t *testing.T) {
	top := "╭" + strings.Repeat("─", 98) + "╮"
	bot := "╰" + strings.Repeat("─", 98) + "╯"
	dash := "│ " + strings.Repeat("╌", 96) + " │"
	row := func(s string) string { return "│ " + s + strings.Repeat(" ", 96-term.Width(s)) + " │" }
	lead := messaging.PeerFrame
	for _, tc := range []struct {
		name, mail          string
		collapsed, detailed []string
	}{
		{
			name:      "a message with a summary",
			mail:      lead(tmBlock("mate", "blue", "Short summary", "Plain body line one.\nSecond line **bold**.")),
			collapsed: []string{"", "› Message from @mate (ctrl+o to expand)"},
			detailed:  []string{"", "@ mate❯ Short summary", "  Plain body line one.", "  Second line bold."},
		},
		{
			name: "messages of one sender in a row are counted",
			mail: lead(strings.Join([]string{tmBlock("mate", "blue", "", "first plain"), tmBlock("mate", "blue", "", "second plain"),
				tmBlock("peer", "green", "", "third from peer"), tmBlock("mate", "blue", "", "fourth")}, "\n\n")),
			collapsed: []string{"", "› 2 messages from @mate (ctrl+o to expand)", "", "› Message from @peer (ctrl+o to expand)", "", "› Message from @mate (ctrl+o to expand)"},
			detailed:  []string{"", "@ mate❯", "  first plain", "", "@ mate❯", "  second plain", "", "@ peer❯", "  third from peer", "", "@ mate❯", "  fourth"},
		},
		{
			name: "shutdown rejected",
			mail: lead(tmBlock("mate", "blue", "", `{"type":"shutdown_rejected","requestId":"`+tmShutdownID+`","from":"mate","reason":"still busy with tests","timestamp":"2026-12-13T10:00:00.000Z"}`)),
			collapsed: []string{"", top, row("Shutdown rejected by mate"), row(""), dash, row(" Reason: still busy with tests"), dash, row(""),
				row("Teammate is still working. You can ask it to shut down again later."), bot, ""},
			detailed: []string{"", top, row("Shutdown rejected by mate"), row(""), dash, row(" Reason: still busy with tests"), dash, row(""),
				row("Teammate is still working. You can ask it to shut down again later."), bot, "", `  Request ID: "` + tmShutdownID + `"`},
		},
		{
			name:      "shutdown approved is not drawn",
			mail:      lead(tmBlock("mate", "blue", "", `{"type":"shutdown_approved","requestId":"`+tmShutdownID+`","from":"mate","timestamp":"2026-12-13T10:00:00.000Z","paneId":"in-process","backendType":"in-process"}`)),
			collapsed: nil,
			detailed: []string{"", "@ mate❯",
				`  {"type":"shutdown_approved","requestId":"shutdown-1797122431290@mate","from":"mate","timestamp":"2`,
				`  026-12-13T10:00:00.000Z","paneId":"in-process","backendType":"in-process"}`},
		},
		{
			name:      "task assignment",
			mail:      lead(tmBlock("mate", "blue", "", `{"type":"task_assignment","taskId":"3","subject":"Fix the parser","description":"Look at parse.go and fix it.","assignedBy":"team-lead","timestamp":"2026-12-13T10:00:00.000Z"}`)),
			collapsed: []string{"", top, row("Task #3 assigned by mate"), row(""), row("Fix the parser"), row(""), row("Look at parse.go and fix it."), bot, ""},
			detailed:  []string{"", top, row("Task #3 assigned by mate"), row(""), row("Fix the parser"), row(""), row("Look at parse.go and fix it."), bot, ""},
		},
		{
			name:      "task completed",
			mail:      lead(tmBlock("mate", "blue", "", `{"type":"task_completed","from":"mate","taskId":"3","taskSubject":"Fix the parser","timestamp":"2026-12-13T10:00:00.000Z"}`)),
			collapsed: []string{"", "@ mate❯", "  ⎿  ✔ Completed task #3 (Fix the parser)"},
			detailed:  []string{"", "@ mate❯", "  ⎿  ✔ Completed task #3 (Fix the parser)"},
		},
		{
			name:      "teammate stopped",
			mail:      lead(tmBlock("mate", "blue", "", `{"type":"teammate_terminated","message":"mate has shut down."}`)),
			collapsed: []string{"", top, row("Teammate stopped (from mate)"), row(""), row("mate has shut down."), bot, ""},
			detailed:  []string{"", top, row("Teammate stopped (from mate)"), row(""), row("mate has shut down."), bot, ""},
		},
		{
			name:      "idle with a task, a last message and a result",
			mail:      lead(tmBlock("mate", "blue", "", `{"type":"idle_notification","from":"mate","timestamp":"2026-12-13T10:00:00.000Z","idleReason":"available","summary":"[to peer] hello peer","completedTaskId":"3","result":"Result line one.\nResult line two."}`)),
			collapsed: []string{"", "● Teammate @mate finished", "  Result line one.…"},
			detailed:  []string{"", "● Teammate @mate finished (task #3)", "  Last DM: [to peer] hello peer", "  Result line one.", "  Result line two."},
		},
		{
			name: "a message then the idle notice",
			mail: lead(tmBlock("mate", "blue", "Sum two", "plain then idle") + "\n\n" +
				tmBlock("mate", "blue", "", `{"type":"idle_notification","from":"mate","timestamp":"2026-12-13T10:00:00.000Z","idleReason":"available","result":"pong"}`)),
			collapsed: []string{"", "› Message from @mate (ctrl+o to expand)", "", "● Teammate @mate finished", "  pong"},
			detailed:  []string{"", "@ mate❯ Sum two", "  plain then idle", "", "● Teammate @mate finished", "  pong"},
		},
		{
			name:      "a teammate's opening task",
			mail:      tmBlock("team-lead", "", "Look around", "Your opening task: look around.\n\n- item one\n- item two"),
			collapsed: []string{"", "› Message from @team-lead (ctrl+o to expand)"},
			detailed:  []string{"", "@ team-lead❯ Look around", "  Your opening task: look around.", "", "  - item one", "  - item two"},
		},
		{
			name: "shutdown request with the instruction",
			mail: tmBlock("team-lead", "", "", `{"type":"shutdown_request","requestId":"`+tmShutdownID+`","from":"team-lead","reason":"work is done","timestamp":"2026-12-13T10:00:00.000Z"}`+"\n\n"+tmInstr),
			collapsed: []string{"", top, row("Shutdown request from team-lead"), row(""), row("Reason: work is done"), bot,
				`This is a shutdown request. To approve it, call SendMessage with exactly this input, where "message"`,
				`is a JSON object rather than a string: {"to":"team-lead","message":{"type":"shutdown_response","req`,
				`uest_id":"shutdown-1797122431290@mate","approve":true}}. Approving ends your process; a plain-text`,
				`acknowledgment does not shut you down. To decline, for example because you're mid-task, send the`,
				`same input with "approve": false and a "reason".`, ""},
			detailed: []string{"", top, row("Shutdown request from team-lead"), row(""), row("Reason: work is done"), bot,
				`This is a shutdown request. To approve it, call SendMessage with exactly this input, where "message"`,
				`is a JSON object rather than a string: {"to":"team-lead","message":{"type":"shutdown_response","req`,
				`uest_id":"shutdown-1797122431290@mate","approve":true}}. Approving ends your process; a plain-text`,
				`acknowledgment does not shut you down. To decline, for example because you're mid-task, send the`,
				`same input with "approve": false and a "reason".`, "", `  Request ID: "` + tmShutdownID + `"`},
		},
		{
			name:      "shutdown request alone, no reason",
			mail:      tmBlock("team-lead", "", "", `{"type":"shutdown_request","requestId":"`+tmShutdownID+`","from":"team-lead","timestamp":"2026-12-13T10:00:00.000Z"}`),
			collapsed: []string{"", top, row("Shutdown request from team-lead"), bot, ""},
			detailed:  []string{"", top, row("Shutdown request from team-lead"), bot, "", `  Request ID: "` + tmShutdownID + `"`},
		},
		{
			name:      "a closing tag that nothing follows ends no block",
			mail:      tmBlock("peer", "green", "", "peer no summary body") + "\n\ntrailing unparsed text",
			collapsed: []string{"", "› Message from @peer (ctrl+o to expand)"},
			detailed:  []string{"", "@ peer❯", "  peer no summary body", "  </teammate-message>", "", "  trailing unparsed text"},
		},
		{
			name:      "an unknown frame is a message",
			mail:      tmBlock("mate", "purple", "Json unknown", `{"type":"unknown_kind","x":1}`),
			collapsed: []string{"", "› Message from @mate (ctrl+o to expand)"},
			detailed:  []string{"", "@ mate❯ Json unknown", `  {"type":"unknown_kind","x":1}`},
		},
		{
			name: "failed and interrupted",
			mail: lead(tmBlock("mate", "blue", "", `{"type":"idle_notification","from":"mate","timestamp":"2026-12-13T10:00:00.000Z","idleReason":"failed","failureReason":"API error 500"}`) + "\n\n" +
				tmBlock("mate", "blue", "", `{"type":"idle_notification","from":"mate","timestamp":"2026-12-13T10:00:00.000Z","idleReason":"interrupted"}`)),
			collapsed: []string{"", "● Teammate @mate failed: API error 500", "", "● Teammate @mate was interrupted"},
			detailed:  []string{"", "● Teammate @mate failed: API error 500", "", "● Teammate @mate was interrupted"},
		},
		{
			name:      "a panel under its sender's row when the mail has a summary",
			mail:      lead(tmBlock("mate", "blue", "Bye", `{"type":"teammate_terminated","message":"mate has shut down."}`)),
			collapsed: []string{"@ mate❯ Bye", "", top, row("Teammate stopped (from mate)"), row(""), row("mate has shut down."), bot, ""},
			detailed:  []string{"@ mate❯ Bye", "", top, row("Teammate stopped (from mate)"), row(""), row("mate has shut down."), bot, ""},
		},
	} {
		for _, detailed := range []bool{false, true} {
			want := tc.collapsed
			if detailed {
				want = tc.detailed
			}
			if got := mailRows(t, tc.mail, 100, detailed); strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("%s (detailed %v):\n%s\nwant:\n%s", tc.name, detailed, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		}
	}
}

// The colours of team mail (2.1.341 captured): the collapsed row dim,
// the sender's row in its colour (cyan without one), the shutdown
// request in the warning colour with its instruction dim, the task box
// cyan, the rejection and the stop in the inactive colour.
func TestTeamMailColours(t *testing.T) {
	f := newFx(t)
	th := theme.Default()
	render := func(mail string, detailed bool) string {
		rows, _ := teammateMailRows(mail, transcript.RenderCtx{S: f.s, W: 60, O: transcript.Options{Theme: th, Glyphs: term.Unicode, Now: t0, Detailed: detailed}})
		return strings.Join(rows, "\n")
	}
	bold := func(tok theme.Token, s string) string {
		sp := th.Spec(tok)
		sp.Bold = true
		return sp.Render(s)
	}
	edge := func(tok theme.Token) string { return th.Render(tok, "╭"+strings.Repeat("─", 58)+"╮") }
	plainMail := tmBlock("mate", "blue", "Hi", "body")
	if got := render(plainMail, false); !strings.Contains(got, th.Render(theme.Subtle, "›")+" "+th.Render(theme.Subtle, "Message from @mate (ctrl+o to expand)")) {
		t.Errorf("collapsed row: %q", got)
	}
	if got := render(plainMail, true); !strings.Contains(got, th.Render(theme.Agent2, "@ mate❯")+" Hi") {
		t.Errorf("sender row: %q", got)
	}
	if got := render(tmBlock("team-lead", "", "Hi", "body"), true); !strings.Contains(got, th.Render(theme.Agent8, "@ team-lead❯")+" Hi") {
		t.Errorf("sender row without a colour: %q", got)
	}
	req := render(tmBlock("team-lead", "", "", `{"type":"shutdown_request","requestId":"`+tmShutdownID+`","from":"team-lead","reason":"done","timestamp":"t"}`+"\n\n"+tmInstr), false)
	if !strings.Contains(req, edge(theme.Warning)) || !strings.Contains(req, bold(theme.Warning, "Shutdown request from team-lead")) ||
		!strings.Contains(req, th.Render(theme.Subtle, "This is a shutdown request. To approve it, call SendMessage")) {
		t.Errorf("shutdown request: %q", req)
	}
	rej := render(tmBlock("mate", "", "", `{"type":"shutdown_rejected","requestId":"`+tmShutdownID+`","from":"mate","reason":"busy","timestamp":"t"}`), false)
	if !strings.Contains(rej, edge(theme.Subtle)) || !strings.Contains(rej, bold(theme.Subtle, "Shutdown rejected by mate")) ||
		!strings.Contains(rej, th.Render(theme.Subtle, "Teammate is still working. You can ask it to shut down")) {
		t.Errorf("shutdown rejected: %q", rej)
	}
	task := render(tmBlock("team-lead", "", "", `{"type":"task_assignment","taskId":"3","subject":"Fix","description":"Do it.","assignedBy":"team-lead","timestamp":"t"}`), false)
	if !strings.Contains(task, edge(theme.Agent8)) || !strings.Contains(task, bold(theme.Agent8, "Task #3 assigned by team-lead")) ||
		!strings.Contains(task, theme.Spec{Bold: true}.Render("Fix")) || !strings.Contains(task, th.Render(theme.Subtle, "Do it.")) {
		t.Errorf("task assignment: %q", task)
	}
	done := render(tmBlock("mate", "green", "", `{"type":"task_completed","taskId":"3","taskSubject":"Fix"}`), false)
	if !strings.Contains(done, th.Render(theme.Agent3, "@ mate❯")) || !strings.Contains(done, th.Render(theme.Success, "✔")+" Completed task #3"+th.Render(theme.Subtle, " (Fix)")) {
		t.Errorf("task completed: %q", done)
	}
}

// A teammate's opening task is the input of its first turn (source
// subagent, trigger task_prompt): it is drawn as mail from the lead,
// never as the raw block; a prompt the user typed is left alone.
func TestTeammateOpeningTaskIsMail(t *testing.T) {
	f := newFx(t)
	meta := map[string]string{"source": "subagent", "trigger": "task_prompt", "parent_session_id": "P"}
	f.turn("t1", meta, state.TurnRunning)
	f.item("u1", "t1", state.ItemUser, map[string]any{"text": tmBlock("team-lead", "", "Look around", "Opening-task-marker: look around.")})
	f.item("a1", "t1", state.ItemAssistant, map[string]any{"text": "On it."})
	f.turn("t1", meta, state.TurnCompleted)
	out := f.render(80, false)
	if !strings.Contains(out, "› Message from @team-lead (ctrl+o to expand)\n\n● On it.") || strings.Contains(out, "teammate-message") || strings.Contains(out, "Opening-task-marker") {
		t.Fatalf("opening task:\n%s", out)
	}
	if d := f.render(80, true); !strings.Contains(d, "@ team-lead❯ Look around\n  Opening-task-marker: look around.\n") || strings.Contains(d, "teammate-message") {
		t.Fatalf("detailed opening task:\n%s", d)
	}

	g := newFx(t)
	g.turn("t1", nil, state.TurnRunning)
	g.item("u1", "t1", state.ItemUser, map[string]any{"text": tmBlock("team-lead", "", "", "typed by the user")})
	g.turn("t1", nil, state.TurnCompleted)
	if out := g.render(80, false); !strings.Contains(out, "typed by the user") {
		t.Fatalf("a typed prompt is drawn as mail:\n%s", out)
	}
}

func TestParseTeamMail(t *testing.T) {
	msgs, rest := parseTeamMail(messaging.PeerFrame(tmBlock("a", "red", "s", "one\n</teammate-message> inside") + "\n\n" + tmBlock("b", "", "", "two")))
	if len(msgs) != 2 || rest != "" || msgs[0] != (teamMsg{from: "a", color: "red", summary: "s", content: "one\n</teammate-message> inside"}) || msgs[1] != (teamMsg{from: "b", content: "two"}) {
		t.Fatalf("blocks: %+v, rest %q", msgs, rest)
	}
	if msgs, rest := parseTeamMail("hello " + tmBlock("a", "", "", "x")); len(msgs) != 0 || !strings.HasPrefix(rest, "hello ") {
		t.Fatalf("text before a block: %+v, %q", msgs, rest)
	}
	if isTeamMail("see <teammate-message teammate_id=\"a\">") || !isTeamMail(tmBlock("a", "", "", "x")) {
		t.Fatal("isTeamMail")
	}
	if msgs, _ := parseTeamMail(`<teammate-message teammate_id="a" verified="false">` + "\nx\n</teammate-message>"); len(msgs) != 1 || !msgs[0].unverified {
		t.Fatalf("unverified: %+v", msgs)
	}
}
