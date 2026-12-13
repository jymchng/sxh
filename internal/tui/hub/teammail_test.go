package hub

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/teams"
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

// Claude Code's `db` / `rOi` (2.1.337): an invisible character is
// spelled `\u{HEX}` unless the text gives it a job.
func TestSpellInvisible(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
		n              int
	}{
		{"plain", "hello\tworld\n", "hello\tworld\n", 0},
		{"zero width space in Latin", "pass​word", `pass\u{200B}word`, 1},
		{"bidi override", "abc‮def", `abc\u{202E}def`, 1},
		{"tag characters", "hi\U000E0041\U000E0042", `hi\u{E0041}\u{E0042}`, 2},
		{"control", "a\x07b\x7f", `a\u{7}b\u{7F}`, 2},
		{"CR LF stays, a lone CR does not", "a\r\nb\rc", "a\r\nb" + `\u{D}` + "c", 1},
		{"emoji joiner", "\U0001F468‍\U0001F469‍\U0001F467", "\U0001F468‍\U0001F469‍\U0001F467", 0},
		{"emoji joiner after a skin tone and a selector", "\U0001F3C3\U0001F3FD‍♀️", "\U0001F3C3\U0001F3FD‍♀️", 0},
		{"joiner between Latin letters", "a‍b", `a\u{200D}b`, 1},
		{"selector after an emoji, after a letter", "❤️ x️", "❤️" + ` x\u{FE0F}`, 1},
		{"keycap", "1️⃣", "1️⃣", 0},
		{"ZWNJ in Persian", "می‌خواهم", "می‌خواهم", 0},
		{"ZWJ in Devanagari", "क्‍ष", "क्‍ष", 0},
		{"RLM on a Hebrew line, on a Latin one", "שלום!‏\nabc‏!", "שלום!‏\nabc" + `\u{200F}!`, 1},
		{"flag of Scotland", "\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F", "\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F", 0},
		{"soft hyphen", "co­op", `co\u{AD}op`, 1},
	} {
		if got, n := spellInvisible(tc.in); got != tc.want || n != tc.n {
			t.Errorf("%s: %q (%d), want %q (%d)", tc.name, got, n, tc.want, tc.n)
		}
	}
}

// The detailed view spells a mail's invisible characters and counts
// those of the body under it; a frame that holds any is shown as a
// message, not as its panel. The normal view is unchanged.
func TestTeamMailInvisibleCharacters(t *testing.T) {
	mail := tmBlock("mate", "blue", "Sum​mary", "pass​word and ‮evil")
	want := []string{"", `@ mate❯ Sum\u{200B}mary`, `  pass\u{200B}word and \u{202E}evil`,
		`  This message's body has 2 invisible characters shown as \u{…}. The model reads them.`}
	if got := mailRows(t, mail, 100, true); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("detailed:\n%s", strings.Join(got, "\n"))
	}
	if got := mailRows(t, tmBlock("mate", "", "", "a​b"), 100, true); got[len(got)-1] != `  This message's body has 1 invisible character shown as \u{…}. The model reads it.` {
		t.Fatalf("one character:\n%s", strings.Join(got, "\n"))
	}
	if got := mailRows(t, mail, 100, false); strings.Join(got, "\n") != "\n› Message from @mate (ctrl+o to expand)" {
		t.Fatalf("normal view:\n%s", strings.Join(got, "\n"))
	}
	frame := tmBlock("mate", "", "", `{"type":"teammate_terminated","message":"gone`+"​"+`"}`)
	if got := strings.Join(mailRows(t, frame, 100, true), "\n"); strings.Contains(got, "Teammate stopped") || !strings.Contains(got, `"message":"gone\u{200B}"`) || !strings.Contains(got, "1 invisible character") {
		t.Fatalf("a frame with an invisible character, detailed:\n%s", got)
	}
	if got := strings.Join(mailRows(t, frame, 100, false), "\n"); !strings.Contains(got, "Teammate stopped (from mate)") {
		t.Fatalf("the same frame, normal view:\n%s", got)
	}
}

// A colour that is no agent colour is the terminal's colour of that
// name (Claude Code's `ansi:<colour>`); an unknown name is no colour.
func TestTeamMailAnsiColour(t *testing.T) {
	f := newFx(t)
	th := theme.Default()
	render := func(color string) string {
		rows, _ := teammateMailRows(tmBlock("mate", color, "Hi", "body"), transcript.RenderCtx{S: f.s, W: 60, O: transcript.Options{Theme: th, Glyphs: term.Unicode, Now: t0, Detailed: true}})
		return strings.Join(rows, "\n")
	}
	magenta, err := theme.ParseColor("ansi:magenta")
	if err != nil {
		t.Fatal(err)
	}
	if got := render("magenta"); !strings.Contains(got, theme.Spec{FG: magenta}.Render("@ mate❯")+" Hi") {
		t.Errorf("magenta: %q", got)
	}
	if got := render("purple"); !strings.Contains(got, th.Render(theme.Agent5, "@ mate❯")+" Hi") {
		t.Errorf("purple (an agent colour): %q", got)
	}
	if got := render("nocolour"); !strings.Contains(got, "\n@ mate❯ Hi") {
		t.Errorf("unknown colour: %q", got)
	}
}

// The mail the daemon itself writes (Claude Code's TaskUpdate and
// InboxPoller): a task_assignment in the owner's transcript, and the
// "system" sender's teammate_terminated in the lead's.
func TestTeamMailDaemonFrames(t *testing.T) {
	assign := teams.TaskAssignment("1", "Fix the parser", "Look at parse.go", "team-lead", t0)
	want := []string{"Task #1 assigned by team-lead", "Fix the parser", "Look at parse.go"}
	got := strings.Join(mailRows(t, tmBlock("team-lead", "", "", assign), 60, false), "\n")
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Fatalf("task_assignment rows lack %q:\n%s", w, got)
		}
	}
	if strings.Contains(got, "task_assignment") || strings.Contains(got, "teammate-message") {
		t.Fatalf("raw frame drawn:\n%s", got)
	}

	msg := teams.TerminatedMessage("mate", false, []teams.TaskRef{{ID: "1", Subject: "Fix the parser"}})
	stop := messaging.PeerFrame(tmBlock(teams.SystemName, "", "", teams.TeammateTerminated(msg)))
	got = strings.Join(mailRows(t, stop, 200, false), "\n")
	for _, w := range []string{"Teammate stopped (from system)", `mate has shut down. 1 task(s) were unassigned: #1 "Fix the parser". Use TaskList to check availability and TaskUpdate with owner to reassign them to idle teammates.`} {
		if !strings.Contains(got, w) {
			t.Fatalf("teammate_terminated rows lack %q:\n%s", w, got)
		}
	}
	if strings.Contains(got, "teammate_terminated") {
		t.Fatalf("raw frame drawn:\n%s", got)
	}
}
