package transcript

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Activity groups (REND-09, REND-24; captures tui/08 and tui/11; research
// docs/cc-parity/research/tool-groups.md): consecutive reads, listings,
// searches, shell commands and reasoning of one turn fold into a single
// line, as in Claude Code's fullscreen mode. While something in the group
// runs:
//
//	● Thinking for 7s, reading 2 files… (ctrl+o to expand)
//	  ⎿  README.md
//	● Running 2 shell commands · 4s… (ctrl+o to expand)
//	  ⎿  $ go test ./... (4s · 12 lines)
//
// and when everything finished, dim and without a bullet:
//
//	  Searched for 1 pattern, read 2 files, ran 6 shell commands · 1 failed (ctrl+o to expand)
//
// The detailed view (ctrl+o) and a click expand a group into its members.
// Failed calls stay in the group ("· N failed"). Calls that did not run
// stay too, as in Claude Code 2.1.337 (BG-32): a call interrupted while
// it ran is "no result recorded for 1 call", a call whose permission
// prompt was denied is "did not run 1 call"; the group then shows that
// call's hint, `⎿  Interrupted · …` when the turn stopped there, and
// `⎿  Not run · rejected` for calls rejected with a comment:
//
//	  Read 1 file, did not run 1 other call (ctrl+o to expand)
//	  ⎿  $ touch notes.txt
//	  ⎿  Interrupted · What should sxh do instead?
//
// A call waiting for approval is a live member, as Claude Code 2.1.339
// draws it: "● Creating the marker file" (blinking) over "⎿  $ touch …".
// Expired calls are never grouped.

// groupKind classifies a member for the group label.
type groupKind uint8

const (
	gkNone groupKind = iota
	gkThought
	gkRead
	gkList
	gkSearch
	gkShell
	gkMCP
	gkMemRead   // memory tool: view of a file ("recalled N memories")
	gkMemSearch // memory tool: view of a directory ("searched memories")
	gkMemWrite  // memory tool: create, str_replace, insert, delete, rename
	gkCount
)

// memoryKind classifies a call of the memory tool by its command (CC:
// a Read of a memory file is a memory read, a Grep or Glob over the
// memory directory a memory search, an Edit or Write of a memory file a
// memory write).
func memoryKind(args json.RawMessage) groupKind {
	switch argString(args, "command") {
	case "view":
		if memoryDir(argString(args, "path")) {
			return gkMemSearch
		}
		return gkMemRead
	case "create", "str_replace", "insert", "delete", "rename":
		return gkMemWrite
	}
	return gkNone
}

// memoryDir reports whether a memory path names a directory: a scope
// root, a trailing slash, or a last segment without an extension (the
// tool keeps notes in files such as MEMORY.md).
func memoryDir(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" || strings.HasSuffix(p, "/") {
		return true
	}
	base := p[strings.LastIndexByte(p, '/')+1:]
	return !strings.Contains(base, ".")
}

// mcpServer is the server of an MCP tool "mcp__<server>__<tool>" ("" for
// other tools).
func mcpServer(name string) string {
	rest, ok := strings.CutPrefix(name, "mcp__")
	if !ok {
		return ""
	}
	server, _, ok := strings.Cut(rest, "__")
	if !ok || server == "" {
		return ""
	}
	return server
}

// groupTools maps read-only tool names to their group kind (tools whose
// output the user rarely needs to see). Bash is classified per
// command (toolGroupKind).
var groupTools = map[string]groupKind{
	"Read":           gkRead,
	"list_directory": gkList,
	"Glob":           gkSearch,
	"Grep":           gkSearch,
}

// A shell call that runs as a managed background process
// (run_in_background, promoted with Ctrl+B, moved so a message reaches the
// model) folds like any other, as in Claude Code 2.1.341: `Ran 1 shell
// command`, `Listed 1 directory, ran 1 shell command` (live,
// cc-2.1.341/slash-a-l/bg-shell-group.txt); its process shows in the
// footer (`1 shell · ↓ to manage`) and on the done row (`· 1 shell still
// running`).

// toolGroupKind is a tool call's group kind (gkNone: not groupable).
func toolGroupKind(name string, args json.RawMessage) groupKind {
	if name == "Bash" {
		return classifyShell(argString(args, "command"))
	}
	if mcpServer(name) != "" {
		return gkMCP
	}
	if name == "memory" {
		return memoryKind(args)
	}
	return groupTools[name]
}

// toolKind is a tool call's group kind in a session: a Read, Write,
// Edit, Grep or Glob in a memory directory is memory activity, as in
// Claude Code ("recalled 1 memory, wrote 1 memory"). The daemon marks
// such a call in its result (data.memory: read, write or search).
func toolKind(s *state.Session, callID, name string, args json.RawMessage) groupKind {
	if k := memoryActivity(s, callID); k != gkNone {
		return k
	}
	return toolGroupKind(name, args)
}

func memoryActivity(s *state.Session, callID string) groupKind {
	if s == nil || callID == "" {
		return gkNone
	}
	res := s.ToolResult(callID)
	if res == nil {
		return gkNone
	}
	return memoryOf(res)
}

// thought is a reasoning segment observed on the live stream. The daemon
// does not persist reasoning, so these exist only for turns this client
// watched (their duration uses the receive times of the deltas).
type thought struct {
	key      string // block key "thought:<turn>:<n>"
	turnID   string
	afterID  string // the item it follows ("" = start of the turn)
	start    time.Time
	end      time.Time // zero while thinking
	textFrom int       // offset of this segment in Stream.Thinking
	text     string
	rev      int64
}

func (t *thought) active() bool { return t.end.IsZero() }

func (t *thought) duration(now time.Time) time.Duration {
	end := t.end
	if end.IsZero() {
		end = now
	}
	return max(end.Sub(t.start), 0)
}

// observeThinking records the active turn's reasoning segments from its
// stream (called from Sync). It reports whether a segment started.
func (m *Model) observeThinking(s *state.Session) bool {
	t := s.ActiveTurn()
	if t == nil {
		m.closeThoughts("")
		return false
	}
	m.closeThoughts(t.ID)
	st := s.Stream(t.ID)
	list := m.thoughts[t.ID]
	var last *thought
	if n := len(list); n > 0 {
		last = list[n-1]
	}
	live := st != nil && !st.ThinkingStart.IsZero() && st.Thinking != ""
	if last != nil && last.active() && (!live || !last.start.Equal(st.ThinkingStart)) {
		// The segment ended without us seeing its end (the stream was
		// reset or a new segment began): close it at the last activity.
		last.end = m.o.Now
		if st != nil && st.LastActivity.After(last.start) {
			last.end = st.LastActivity
		}
		if st != nil && !st.ThinkingEnd.IsZero() && st.ThinkingEnd.After(last.start) && last.start.Equal(st.ThinkingStart) {
			last.end = st.ThinkingEnd
		}
		last.rev++
	}
	if !live {
		return false
	}
	cur := last
	started := false
	if cur == nil || !cur.start.Equal(st.ThinkingStart) {
		from := 0
		if last != nil {
			from = last.textFrom + len(last.text)
		}
		if from > len(st.Thinking) {
			from = 0
		}
		cur = &thought{
			key: "thought:" + t.ID + ":" + itoa(len(list)), turnID: t.ID,
			afterID: turnAnchor(s, t.ID, st.ThinkingItem), start: st.ThinkingStart, textFrom: from,
		}
		m.thoughts[t.ID] = append(list, cur)
		started = true
	}
	txt := st.Thinking[min(cur.textFrom, len(st.Thinking)):]
	if txt != cur.text || !cur.end.Equal(st.ThinkingEnd) {
		cur.text, cur.end = txt, st.ThinkingEnd
		cur.rev++
	}
	return started
}

// closeThoughts ends the open segments of turns other than keep (a turn
// ended without a non-thinking event).
func (m *Model) closeThoughts(keep string) {
	for tid, list := range m.thoughts {
		if tid == keep {
			continue
		}
		for _, th := range list {
			if th.end.IsZero() {
				th.end = th.start.Add(th.duration(m.o.Now))
				if m.s != nil {
					if t := m.s.Turn(tid); t != nil && t.CompletedAt != nil && t.CompletedAt.After(th.start) {
						th.end = *t.CompletedAt
					}
				}
				th.rev++
			}
		}
	}
}

// turnAnchor is where a thought segment of turn turnID goes: after the
// turn's latest item, or "turn:<id>" (after the turn's prompt) when the
// turn has no item yet. Never after an item of another turn: a local
// notice added meanwhile would otherwise carry the thought below the
// turn. The items of the model call the thought opens (modelItem) are
// passed over: a quick answer is stored before the thought is drawn.
func turnAnchor(s *state.Session, turnID, modelItem string) string {
	items := s.Items()
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].TurnID == turnID && !ofModelCall(s, items[i], modelItem) {
			return items[i].ID
		}
	}
	return "turn:" + turnID
}

// ofModelCall reports whether it came out of the model call whose item
// id is modelItem: its message, a tool call it made or the call's result.
func ofModelCall(s *state.Session, it *state.Item, modelItem string) bool {
	if modelItem == "" {
		return false
	}
	var callID string
	switch it.Type {
	case state.ItemToolCall:
		callID, _, _ = it.ToolCall()
	case state.ItemToolResult:
		callID, _, _ = it.ToolResult()
	default:
		return it.ID == modelItem
	}
	ts := s.Tool(callID)
	return ts != nil && ts.ModelItem == modelItem
}

// memberKind classifies a block for grouping (gkNone = not groupable).
func (m *Model) memberKind(b *block) groupKind {
	switch b.kind {
	case blockThought:
		return gkThought
	case blockItem:
		it := b.item
		if it.Missing {
			return gkNone
		}
		switch it.Type {
		case state.ItemReasoning:
			return gkThought
		case state.ItemToolCall:
			cid, name, args := toolCall(it)
			k := toolKind(m.s, cid, name, args)
			if k == gkNone || cid == "" {
				return gkNone
			}
			// A Bash call with a file-change view keeps its own row
			// (Claude Code 2.1.341, live: the same command folds into
			// "Ran 1 shell command" without the view and not with it).
			if hasBashEditDiff(m.s, cid) {
				return gkNone
			}
			// A call to an MCP tool that does not exist pops out of the
			// group (Claude Code's popsOutOnError; captured from 2.1.339:
			// "Called probe" / "⎿  Error: No such tool available: …" /
			// "Called probe").
			v := inspectTool(m.s, it)
			if k == gkMCP && noSuchTool(v) {
				return gkNone
			}
			switch v.phase {
			case phaseOK, phaseError, phaseRunning, phasePending, phaseApproval, phaseInterrupted:
				return k
			case phaseDenied:
				// A tool with its own rejected rows keeps its row.
				if r, ok := toolRenderer(name); !ok || r.Denied == nil {
					return k
				}
			}
		}
	}
	return gkNone
}

// groupBlocks folds runs of groupable blocks of one turn into group
// blocks. Runs of a single reasoning item stay as they are (the plain
// reasoning row says the same thing).
func (m *Model) groupBlocks(in []block) []block { return m.groupInto(in[:0:0], in) }

// groupInto is groupBlocks appending to out.
func (m *Model) groupInto(out, in []block) []block {
	for i := 0; i < len(in); {
		if isAgentCall(&in[i]) {
			// Claude Code's spawn block: two or more Agent calls in a row.
			j := i + 1
			for j < len(in) && in[j].turnID == in[i].turnID && isAgentCall(&in[j]) {
				j++
			}
			if j-i >= 2 && spawnRenderer != nil {
				g := block{key: "spawn:" + in[i].key, kind: blockGroup, turnID: in[i].turnID, spawn: true, trev: in[i].trev, tn: in[i].tn}
				g.members = append(g.members, in[i:j]...)
				out = append(out, g)
				i = j
				continue
			}
		}
		k := m.memberKind(&in[i])
		if k == gkNone {
			out = append(out, in[i])
			i++
			continue
		}
		// The rows of hooks that ran without a word (hook_success: drawn
		// only as the detailed view's "N PostToolUse hooks ran") do not
		// end a group, as in Claude Code 2.1.346 (live: a turn with
		// PreToolUse and PostToolUse hooks still reads "Committed …,
		// read 1 file, listed 1 directory").
		j := i + 1
		// Nor does a note to the model that is not drawn (Claude Code
		// 2.1.358, live, parity run oddnorun/mixed: the "hasn't heard
		// from you in a while" note between two calls of one group).
		// Nor does a row that stands after its group (afterGroup).
		for j < len(in) && in[j].turnID == in[i].turnID && (m.memberKind(&in[j]) != gkNone || silentHookRow(&in[j]) || silentNote(&in[j]) || afterGroup(&in[j])) {
			j++
		}
		for j > i+1 && (silentNote(&in[j-1]) || afterGroup(&in[j-1])) {
			j-- // a note after the last call is not the group's
		}
		for j > i+1 && silentHookRow(&in[j-1]) && !hookOfMember(in[i:j-1], &in[j-1]) {
			j-- // a hook row of a later call stays with that call
		}
		if j == i+1 && in[i].kind == blockItem && in[i].item.Type == state.ItemReasoning {
			out = append(out, in[i]) // a lone reasoning row already says it
			i++
			continue
		}
		g := block{key: "group:" + in[i].key, kind: blockGroup, turnID: in[i].turnID, trev: in[i].trev, tn: in[i].tn}
		var after []block
		for _, b := range in[i:j] {
			if afterGroup(&b) {
				after = append(after, b)
				continue
			}
			g.members = append(g.members, b)
		}
		out = append(out, g)
		out = append(out, after...)
		i = j
	}
	return out
}

// afterGroupTypes are the item types whose row, when it falls between
// two calls of one group, is drawn after the group and does not end it
// (Claude Code 2.1.358, live: "Ran 5 shell commands", then
// "∷ Could not compact · …", for a failure after the third command).
var afterGroupTypes = map[string]bool{}

// RegisterAfterGroup names such an item type (from an init function).
func RegisterAfterGroup(itemType string) { afterGroupTypes[itemType] = true }

func afterGroup(b *block) bool {
	return b.kind == blockItem && b.item != nil && afterGroupTypes[b.item.Type]
}

// silentNote reports a note the daemon gave the model in the middle of
// a turn (an api_system item with a text and no kind): it has no row.
func silentNote(b *block) bool {
	if b.kind != blockItem || b.item.Missing || b.item.Type != state.ItemAPISystem {
		return false
	}
	var v struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
	}
	return json.Unmarshal(b.item.Content, &v) == nil && v.Kind == "" && v.Text != ""
}

// silentHookRow reports the row of a hook that ran and said nothing.
func silentHookRow(b *block) bool {
	return b.kind == blockItem && !b.item.Missing && hookRanRow(b.item)
}

// hookOfMember reports whether the hook row b belongs to a tool call
// among the members.
func hookOfMember(members []block, b *block) bool {
	var r hookRow
	if json.Unmarshal(b.item.Content, &r) != nil || r.ToolUseID == "" {
		return false
	}
	for i := range members {
		if it := members[i].item; it != nil && it.Type == state.ItemToolCall {
			if cid, _, _ := toolCall(it); cid == r.ToolUseID {
				return true
			}
		}
	}
	return false
}

// groupState summarises a group for its label.
type groupState struct {
	running  bool          // a member runs or waits to start
	thinking bool          // a thought segment is still open
	thought  time.Duration // total reasoning time
	counts   [gkCount]int  // members per kind (reads: read operations)
	paths    []string      // distinct paths read (CC counts files, not reads)
	servers  []string      // MCP servers called, in call order
	memPaths []string      // distinct memory files viewed
	failed   int           // members whose result is an error
	hint     []string      // hint lines of the running (else newest) call
	shell    *toolView     // that call, when it is a running shell command
	activity string        // what the newest running call does ("Running the tests")
	startAt  time.Time     // start of the newest live member (blink phase)
	runAt    time.Time     // server start of the newest started call (elapsed)

	// Calls that did not run (Claude Code's "no result recorded for" and
	// "did not run" parts); they are not counted under their kind.
	calls       int      // tool calls in the group
	noResult    int      // interrupted while they ran
	didNotRun   int      // permission prompt denied
	rejected    int      // of didNotRun: rejected with a comment, the turn went on
	denied      int      // of didNotRun: refused without a prompt (a rule, a mode, a setting, a hook)
	interrupted bool     // the turn stopped at a call of the group
	sendNow     bool     // ... cut by send now (no question on the row)
	unrunHint   []string // hint lines of the first call that did not run

	// net: the calls the sandbox blocked sites of (netprompt.go).
	net []netCall

	// Git operations of the group's shell commands (group_git.go). A
	// command that did one is named by it and leaves the shell count.
	gitOps   int
	commits  []gitCommit
	pushes   []string // distinct branches pushed to
	branches []gitBranch
	prs      []gitPR
	links    bool // OSC 8 links are on (a PR with a URL is a link)
}

// reads is the "read N files" count: distinct paths, or the number of
// read operations when no call named a path (cat through the shell).
func (g groupState) reads() int {
	if len(g.paths) > 0 {
		return len(g.paths)
	}
	return g.counts[gkRead]
}

func (m *Model) inspectGroup(b *block, now time.Time) groupState {
	var g groupState
	g.links = m.o.Hyperlinks
	hintRank := 0
	for i := range b.members {
		mb := &b.members[i]
		switch mb.kind {
		case blockThought:
			g.counts[gkThought]++
			g.thought += mb.thought.duration(now)
			if mb.thought.active() {
				g.running, g.thinking = true, true
				g.startAt = mb.thought.start
			}
		case blockItem:
			it := mb.item
			if it.Type == state.ItemReasoning {
				g.counts[gkThought]++
				if d, ok := reasoningTime(m.s, it); ok {
					g.thought += d
				}
				continue
			}
			if it.Type != state.ItemToolCall {
				continue // a silent hook row
			}
			v := inspectTool(m.s, it)
			k := toolKind(m.s, v.callID, v.name, v.args)
			g.calls++
			if v.phase == phaseDenied && v.stopTurn && v.name == "Read" {
				// Claude Code 2.1.341 (live): a Read refused with Esc at
				// its prompt still counts as read, with no hint
				// (`Read 1 file` / `⎿  Interrupted · …`).
				g.counts[k]++
				g.interrupted = true
				continue
			}
			if v.phase == phaseError && v.refused && k == gkShell {
				g.didNotRun++
				g.denied++
				if g.unrunHint == nil {
					g.unrunHint = unrunHint(v, it, m.o.Glyphs)
				}
				continue
			}
			if v.phase == phaseInterrupted || v.phase == phaseDenied {
				switch {
				case v.phase == phaseInterrupted:
					g.noResult++
					g.interrupted, g.sendNow = true, v.sendNow
				case v.stopTurn:
					g.didNotRun++
					g.interrupted = true
				default:
					g.didNotRun++
					g.rejected++
				}
				if g.unrunHint == nil {
					g.unrunHint = unrunHint(v, it, m.o.Glyphs)
				}
				continue
			}
			g.counts[k]++
			if v.name == "Bash" && v.result != nil {
				// Also without a site: the sandbox may ask about a path.
				g.net = append(g.net, netCall{callID: v.callID, hosts: resultOf(v.result).Shell.BlockedHosts})
			}
			if k == gkShell && v.name == "Bash" && v.result != nil {
				g.addGitOps(parseGitOps(argString(v.args, "command"), v.output))
			}
			if v.name == "Read" && k != gkMemRead {
				if p := toolArg(it); p != "" && !slices.Contains(g.paths, p) {
					g.paths = append(g.paths, p)
				}
			}
			if k == gkMemRead {
				p := argString(v.args, "path")
				if v.name == "Read" {
					p = toolArg(it)
				}
				if !slices.Contains(g.memPaths, p) {
					g.memPaths = append(g.memPaths, p)
				}
			}
			if k == gkMCP {
				if sv := term.Sanitize(mcpServer(v.name), term.Inline); !slices.Contains(g.servers, sv) {
					g.servers = append(g.servers, sv)
				}
			}
			if v.phase == phaseError {
				g.failed++
			}
			live := v.phase == phaseRunning || v.phase == phasePending || v.phase == phaseApproval
			if live {
				g.running = true
				g.startAt = v.started()
			}
			if v.ticks() {
				g.runAt = v.ts.StartedAt
			}
			// The hint names the newest running call, else the newest
			// waiting one, else the newest call (CC: the running call's
			// display hint).
			rank := 0
			switch v.phase {
			case phaseRunning, phaseApproval:
				rank = 2
			case phasePending:
				rank = 1
			}
			// A call without a hint (an MCP call without a query) keeps
			// the previous one (CC keeps its latest display hint).
			if h := toolHint(v, it, m.o.Glyphs); rank >= hintRank && h != nil {
				g.hint, g.shell, hintRank = h, nil, rank
				if v.phase == phaseRunning && v.name == "Bash" {
					g.shell = &v
				}
			}
			if rank == 2 {
				if a := activityText(v, it); a != "" {
					g.activity = a
				}
			}
		}
	}
	return g
}

// hintScan bounds how much of a command the hint looks at.
const hintScan = 4 << 10

// unrunHint is the hint of a call that did not run: an MCP call names
// its tool and arguments (Claude Code 2.1.341, live: `demo - echo
// (MCP)(text: "hello")`); other calls show their running hint.
func unrunHint(v toolView, it *state.Item, g *term.GlyphSet) []string {
	if title, arg, ok := mcpTitle(v.name, v.args); ok {
		h := term.Sanitize(title, term.Inline)
		if arg = strings.TrimSpace(term.Sanitize(arg, term.Inline)); arg != "" {
			h += "(" + arg + ")"
		}
		return []string{h}
	}
	return toolHint(v, it, g)
}

// toolHint is what a running group shows under its header for a call:
// the path read or listed, the pattern in quotes, "$ <command>".
func toolHint(v toolView, it *state.Item, g *term.GlyphSet) []string {
	if g == nil {
		g = term.Unicode
	}
	if v.name == "Bash" {
		cmd := argString(v.args, "command")
		if len(cmd) > hintScan {
			// The hint keeps 300 characters: do not sanitise a huge command.
			cut := hintScan
			for cut > 0 && !utf8.RuneStart(cmd[cut]) {
				cut--
			}
			cmd = cmd[:cut]
		}
		return shellHint(shownCommand(cmd), g.Ellipsis)
	}
	if v.name == "memory" {
		// CC: memory reads, searches and writes leave the hint as it was.
		return nil
	}
	if mcpServer(v.name) != "" {
		// CC: the query argument in quotes, nothing otherwise.
		q := strings.TrimSpace(term.Sanitize(argString(v.args, "query"), term.Inline))
		if q == "" {
			return nil
		}
		return []string{`"` + q + `"`}
	}
	a := displayArg(v.name, toolArg(it), v.ws)
	if a == "" {
		return nil
	}
	if groupTools[v.name] == gkSearch {
		a = `"` + a + `"`
	}
	return []string{a}
}

// addGitOps records what a shell command did with git.
func (g *groupState) addGitOps(o gitOps) {
	if !o.any() {
		return
	}
	g.gitOps++
	if o.commit != nil {
		g.commits = append(g.commits, *o.commit)
	}
	if o.push != "" && !slices.Contains(g.pushes, o.push) {
		g.pushes = append(g.pushes, o.push)
	}
	if o.branch != nil {
		g.branches = append(g.branches, *o.branch)
	}
	if o.pr != nil {
		g.prs = append(g.prs, *o.pr)
	}
}

// groupPart is one comma-separated part of a group label: a verb, an
// object, a bold count and a noun ("read 2 files", "called github 3
// times"), or a verb alone ("thought for 3s").
type groupPart struct {
	verb  string
	count int // < 0: no count
	noun  string
	obj   string // between the verb and the count
	// bold follows the verb in bold (a commit, a branch, `PR #12`);
	// link makes it a hyperlink.
	bold string
	link string
}

// parts lists the label parts in Claude Code's order: reasoning,
// searches, reads, listings, MCP calls, shell commands, memory.
func (g groupState) parts() []groupPart {
	var ps []groupPart
	verb := func(present, past string) string {
		if g.running {
			return present
		}
		return past
	}
	noun := func(n int, one, many string) string {
		if n == 1 {
			return one
		}
		return many
	}
	if g.counts[gkThought] > 0 {
		switch {
		case g.thinking:
			ps = append(ps, groupPart{verb: "thinking for " + anim.FormatElapsed(g.thought.Truncate(time.Second)), count: -1})
		case g.thought > 0:
			// The time is bold (live 2.1.358: "Thought for" dim, "1s" dim and bold).
			ps = append(ps, groupPart{verb: "thought for", count: -1, bold: anim.FormatElapsed(max(g.thought, time.Second).Truncate(time.Second))})
		default:
			ps = append(ps, groupPart{verb: "thought", count: -1})
		}
	}
	// Git operations (Claude Code 2.1.337, the same live in 2.1.346):
	// commits by kind, pushes, merges and rebases, pull requests. Their
	// verbs do not change while the group runs.
	for _, k := range []struct{ kind, verb string }{{"committed", "committed"}, {"amended", "amended commit"}, {"cherry-picked", "cherry-picked"}} {
		var shas []string
		for _, c := range g.commits {
			if c.kind == k.kind {
				shas = append(shas, c.sha)
			}
		}
		if len(shas) > 0 {
			ps = append(ps, groupPart{verb: k.verb, count: -1, bold: strings.Join(shas, ", ")})
		}
	}
	if len(g.pushes) > 0 {
		ps = append(ps, groupPart{verb: "pushed to", count: -1, bold: term.Sanitize(strings.Join(g.pushes, ", "), term.Inline)})
	}
	for _, br := range g.branches {
		ps = append(ps, groupPart{verb: map[string]string{"merged": "merged", "rebased": "rebased onto"}[br.action], count: -1, bold: term.Sanitize(br.ref, term.Inline)})
	}
	for _, pr := range g.prs {
		p := groupPart{verb: prVerbs[pr.action], count: -1, bold: pr.label()}
		if g.links {
			p.link = linkTarget(pr.url)
		}
		ps = append(ps, p)
	}
	if n := g.counts[gkSearch]; n > 0 {
		ps = append(ps, groupPart{verb: verb("searching for", "searched for"), count: n, noun: noun(n, "pattern", "patterns")})
	}
	if n := g.reads(); n > 0 {
		ps = append(ps, groupPart{verb: verb("reading", "read"), count: n, noun: noun(n, "file", "files")})
	}
	if n := g.counts[gkList]; n > 0 {
		ps = append(ps, groupPart{verb: verb("listing", "listed"), count: n, noun: noun(n, "directory", "directories")})
	}
	if n := g.counts[gkMCP]; n > 0 {
		// "called github", "called github 3 times", "called github, linear 2 times".
		p := groupPart{verb: verb("calling", "called"), obj: strings.Join(g.servers, ", "), count: -1}
		if p.obj == "" {
			p.obj = "MCP"
		}
		if n > 1 {
			p.count, p.noun = n, "times"
		}
		ps = append(ps, p)
	}
	if n := g.counts[gkShell] - g.gitOps; n > 0 {
		ps = append(ps, groupPart{verb: verb("running", "ran"), count: n, noun: noun(n, "shell command", "shell commands")})
	}
	// Calls without a result, then calls that never ran; "other call"
	// when a part that counts calls precedes (reasoning does not).
	for _, u := range []struct {
		verb string
		n    int
	}{{"no result recorded for", g.noResult}, {"did not run", g.didNotRun}} {
		if u.n == 0 {
			continue
		}
		one, many := "call", "calls"
		if len(ps) > min(g.counts[gkThought], 1) {
			one, many = "other call", "other calls"
		}
		ps = append(ps, groupPart{verb: u.verb, count: u.n, noun: noun(u.n, one, many)})
	}
	// Memory parts close the label (CC "mem-read", "mem-search",
	// "mem-write"): recalled counts distinct files, a search has no count.
	if n := len(g.memPaths); n > 0 {
		ps = append(ps, groupPart{verb: verb("recalling", "recalled"), count: n, noun: noun(n, "memory", "memories")})
	}
	if g.counts[gkMemSearch] > 0 {
		ps = append(ps, groupPart{verb: verb("searching", "searched"), obj: "memories", count: -1})
	}
	if n := g.counts[gkMemWrite]; n > 0 {
		ps = append(ps, groupPart{verb: verb("writing", "wrote"), count: n, noun: noun(n, "memory", "memories")})
	}
	return ps
}

// labelSpans joins the parts with ", ", the first capitalised and the
// counts in bold.
func (g groupState) labelSpans(sp theme.Spec) []span {
	var out []span
	bold := sp.Merge(theme.Spec{Bold: true})
	for i, p := range g.parts() {
		v := p.verb
		if i == 0 {
			v = strings.ToUpper(v[:1]) + v[1:]
		} else {
			out = append(out, span{text: ", ", sp: sp})
		}
		if p.obj != "" {
			v += " " + p.obj
		}
		if p.bold != "" {
			out = append(out, span{text: v + " ", sp: sp}, span{text: p.bold, sp: bold, link: p.link})
			continue
		}
		if p.count < 0 {
			out = append(out, span{text: v, sp: sp})
			continue
		}
		out = append(out, span{text: v + " ", sp: sp}, span{text: itoa(p.count), sp: bold}, span{text: " " + p.noun, sp: sp})
	}
	return out
}

// label is the label as text: "Thought for 25s, read 2 files" (done) or
// "Thinking for 7s, reading 2 files" (running).
func (g groupState) label() string {
	return sline(g.labelSpans(theme.Spec{})).plain()
}

// groupElapsed is a running group's " · 4s": the time since the newest
// running call started, from two seconds on. Nothing while reasoning (the
// label ticks itself) or with motion off (the row would not tick).
func groupElapsed(gs groupState, o Options) string {
	if !gs.running || gs.thinking || gs.runAt.IsZero() || o.Motion == anim.MotionOff {
		return ""
	}
	d := o.Now.Sub(gs.runAt)
	if d < 2*time.Second {
		return ""
	}
	return " " + o.Glyphs.Sep + " " + anim.FormatElapsed(d)
}

// shellMeta is a running shell command's " (4s · 12 lines)" after its
// hint, from three seconds on (lines: of the live tail). Claude Code
// 2.1.358 (live, sampled every 0.2 s): the row has no "(2s)"; "(3s)"
// comes with the hint to move the command to the background, while the
// group's own " · 2s" shows from two seconds.
func shellMeta(v *toolView, o Options) string {
	if v == nil || v.ts == nil || v.ts.StartedAt.IsZero() || o.Motion == anim.MotionOff {
		return ""
	}
	d := o.Now.Sub(v.ts.StartedAt)
	if d < BackgroundHintAfter {
		return ""
	}
	meta := anim.FormatElapsed(d)
	if tail := strings.TrimRight(v.ts.Tail, "\n"); tail != "" {
		meta += " " + o.Glyphs.Sep + " " + plural(strings.Count(tail, "\n")+1, "line")
	}
	return " (" + meta + ")"
}

// renderGroup renders a group collapsed, or its members when expanded.
func (m *Model) renderGroup(b *block, c RenderCtx) []string {
	ls := m.renderGroupRows(b, c)
	if c.O.Detailed {
		return ls // the members carry their own rows
	}
	for i := range b.members {
		if it := b.members[i].item; it != nil && it.Type == state.ItemToolCall {
			if cid, name, _ := it.ToolCall(); cid != "" {
				if name == "Read" && len(ls) > 0 {
					ls = append(ls, readThumb(it, m.s.ToolResult(cid), c)...)
				}
				ls = append(ls, loadedRows(m.s.LoadedBy(cid), c)...)
			}
		}
	}
	return ls
}

func (m *Model) renderGroupRows(b *block, c RenderCtx) []string {
	if b.spawn && !c.O.Detailed {
		items := make([]*state.Item, len(b.members))
		for i := range b.members {
			items[i] = b.members[i].item
		}
		return spawnRenderer(items, c)
	}
	if c.O.Detailed {
		var out []string
		for i := range b.members {
			ls := m.renderMember(&b.members[i], c)
			if len(ls) == 0 {
				continue
			}
			// "⎿  N PostToolUse hooks ran" hangs under its call.
			if len(out) > 0 && !silentHookRow(&b.members[i]) {
				out = append(out, "")
			}
			out = append(out, ls...)
		}
		return out
	}
	th, g := c.O.Theme, c.O.Glyphs
	gs := m.inspectGroup(b, c.O.Now)
	sub := th.Spec(theme.Subtle)
	flash := m.groupFlashing(b)
	flashSp := th.Spec(theme.TextStrong)
	flashSp.Bold = true
	if !gs.running {
		// Done: dim, no bullet, counts in bold, failures in the error colour.
		label := gs.labelSpans(sub)
		if len(label) == 0 {
			return nil
		}
		spans := label
		if gs.failed > 0 {
			spans = append(spans, span{text: " " + g.Sep + " ", sp: sub}, tokSpan(th, theme.Error, itoa(gs.failed)+" failed"))
		}
		// Claude Code 2.1.339 (fullscreen) draws no "(ctrl+o to
		// expand)" after the label.
		lines := wrapSpans(spans, c.W-2, c.W-2)
		for i, l := range lines {
			if i == 0 && flash && term.Width(g.Bullet) == 1 {
				// REND-18: the member that just ended flashes the
				// group's bullet, which then goes (Claude Code's done
				// group has none).
				lines[i] = l.prefixed(span{text: g.Bullet, sp: flashSp}, plainSpan(" "))
				continue
			}
			lines[i] = l.prefixed(plainSpan("  "))
		}
		return append(append(fitLines(lines, c.W), fitLines(gs.unrunRows(c), c.W)...), fitLines(netRows(gs.net, c), c.W)...)
	}
	// While a call runs, the row says what it does (Claude Code
	// 2.1.339: "● Verifying live with no warning · 2s", the description
	// of the newest running call in the -ing form, else its activity:
	// "Running sleep 7", "Finding **/*.go"); before any call starts it
	// counts them: "● Running 2 shell commands…".
	label := gs.labelSpans(th.Spec(theme.TextStrong))
	if gs.activity != "" && !gs.thinking {
		label = []span{{text: gs.activity, sp: th.Spec(theme.TextStrong)}}
	}
	if len(label) == 0 {
		return nil
	}
	bullet, bsp := g.Bullet, sub
	if flash {
		bsp = flashSp
	} else if !anim.BlinkOn(c.O.Now.Sub(gs.startAt), c.O.Motion) {
		bullet = strings.Repeat(" ", term.Width(g.Bullet))
	}
	bw := term.Width(g.Bullet) + 1
	var head []sline
	if gs.activity != "" && !gs.thinking {
		// The activity on as many rows as it needs, then the elapsed
		// time (Claude Code 2.1.358, live: a description of 119 letters
		// takes two rows).
		head = wrapSpans(append(label, span{text: groupElapsed(gs, c.O), sp: sub}), c.W-bw, c.W-bw)
	} else {
		spans := append(label, span{text: groupElapsed(gs, c.O), sp: sub},
			span{text: g.Ellipsis, sp: th.Spec(theme.TextStrong)})
		head = wrapSpans(spans, c.W-bw, c.W-bw)
	}
	for i, l := range head {
		if i == 0 {
			head[i] = l.prefixed(span{text: bullet, sp: bsp}, plainSpan(" "))
		} else {
			head[i] = l.prefixed(plainSpan(strings.Repeat(" ", bw)))
		}
	}
	out := fitLines(head, c.W)
	// The sites blocked so far show while the turn goes on (Claude Code
	// 2.1.353: `⎿  Blocked example.org, example.net` above the running
	// call's hint).
	out = append(out, fitLines(netRows(gs.net, c), c.W)...)
	if gs.rejected > 0 {
		out = append(out, fitLines(rejectedRows(c, gs.rejected, gs.calls == 1), c.W)...)
	}
	if gs.denied > 0 {
		out = append(out, fitLines(deniedRows(c, gs.denied, gs.calls == 1), c.W)...)
	}
	if len(gs.hint) > 0 {
		var rows []sline
		for i, h := range gs.hint {
			// A long line takes the rows it needs (Claude Code 2.1.358,
			// live: a command of 300 letters stands on three).
			rs := []rune(h)
			for _, r := range term.WrapRows(rs, max(c.W-ResultIndent, 1)) {
				rows = append(rows, sline{{text: strings.TrimRight(string(rs[r[0]:r[1]]), " "), sp: sub}})
			}
			if i == len(gs.hint)-1 && len(rows) > 0 {
				last := len(rows) - 1
				rows[last] = truncSpans(append(rows[last], span{text: shellMeta(gs.shell, c.O), sp: sub}), c.W-ResultIndent, g.Ellipsis)
			}
		}
		// A running shell command keeps the rows its own row would show
		// under the hint: where it runs when that is outside the
		// workspace (shell.md, every view) and, after 15 s, the hint to
		// move it to the background (REND-10; Claude Code draws that
		// hint outside the tool row, so the group does not hide it).
		if gs.shell != nil {
			rows = append(rows, shellWhereRows(*gs.shell, c)...)
			rows = append(rows, backgroundHintRows(*gs.shell, c)...)
		}
		out = append(out, fitLines(hintBlock(rows, c), c.W)...)
	}
	return out
}

// unrunHintLines is how many lines of a call that did not run a
// finished group shows.
const unrunHintLines = 2

// unrunRows are the rows under a finished group's label for its calls
// that did not run: the first one's hint, the interrupted row when the
// turn stopped there, and the row of the calls rejected with a comment.
func (g groupState) unrunRows(c RenderCtx) []sline {
	var out []sline
	if len(g.unrunHint) > 0 {
		sub := c.O.Theme.Spec(theme.Subtle)
		// Two lines of the command at most, "…" after the second
		// (Claude Code 2.1.358, live: a refused command of four lines
		// reads "$ touch a.txt" / "touch b.txt…"; its prompt showed
		// all four while it waited).
		hint := g.unrunHint
		if len(hint) > unrunHintLines {
			hint = append([]string{}, hint[:unrunHintLines]...)
			hint[unrunHintLines-1] = strings.TrimSuffix(hint[unrunHintLines-1], c.O.Glyphs.Ellipsis) + c.O.Glyphs.Ellipsis
		}
		rows := make([]sline, len(hint))
		for i, h := range hint {
			rows[i] = truncSpans(sline{{text: h, sp: sub}}, c.W-ResultIndent, c.O.Glyphs.Ellipsis)
		}
		out = append(out, resultBlock(rows, c)...)
	}
	if g.interrupted {
		out = append(out, interruptedRows(c, g.sendNow)...)
	}
	if g.rejected > 0 {
		out = append(out, rejectedRows(c, g.rejected, g.calls == 1)...)
	}
	if g.denied > 0 {
		out = append(out, deniedRows(c, g.denied, g.calls == 1)...)
	}
	return out
}

// renderMember renders one member of an expanded group.
func (m *Model) renderMember(b *block, c RenderCtx) []string {
	switch b.kind {
	case blockThought:
		return renderThought(b.thought, c)
	case blockItem:
		c.flash = m.flashing(b.item)
		return renderItem(b.item, c)
	}
	return nil
}

// renderThought renders an observed reasoning segment: collapsed
// "  Thought for 7s" (dim, the time in bold) or a live "● Thinking for
// 7s…" (Claude Code 2.1.339 adds no "(ctrl+o to expand)"), detailed
// "∴" and the thinking text as dim Markdown.
func renderThought(t *thought, c RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	sub := th.Spec(theme.Subtle)
	d := anim.FormatElapsed(t.duration(c.O.Now).Truncate(time.Second))
	if !c.O.Detailed {
		if t.active() {
			bullet := g.Bullet
			if !anim.BlinkOn(c.O.Now.Sub(t.start), c.O.Motion) {
				bullet = strings.Repeat(" ", term.Width(g.Bullet))
			}
			return fitLines([]sline{{span{text: bullet, sp: sub}, plainSpan(" "),
				{text: "Thinking for " + d + g.Ellipsis, sp: th.Spec(theme.TextStrong)}}}, c.W)
		}
		return thoughtForRow(d, c)
	}
	// The detailed view shows the thinking text itself (thinkingRows);
	// a live block that has no text yet says so.
	if rows := thinkingRows(t.text, c); rows != nil || !t.active() {
		return rows
	}
	return fitLines([]sline{{span{text: g.Reasoning + " Thinking" + g.Ellipsis, sp: sub}}}, c.W)
}

// thoughtForRow is the collapsed "  Thought for 7s": dim, the duration
// in bold, as Claude Code 2.1.339.
func thoughtForRow(d string, c RenderCtx) []string {
	sub := c.O.Theme.Spec(theme.Subtle)
	bold := sub
	bold.Bold = true
	return fitLines(wrapSpans([]span{plainSpan("  "), {text: "Thought for ", sp: sub}, {text: d, sp: bold}}, c.W, c.W-2), c.W)
}

// reasoningTime is a persisted reasoning item's duration: from its content
// when the daemon reports one, else from server timestamps (the previous
// item of the turn, or the turn start, to the item's creation).
func reasoningTime(s *state.Session, it *state.Item) (time.Duration, bool) {
	if d, ok := reasoningDuration(it); ok {
		return d, true
	}
	if s == nil || it.CreatedAt.IsZero() {
		return 0, false
	}
	var from time.Time
	if t := s.Turn(it.TurnID); t != nil && t.StartedAt != nil {
		from = *t.StartedAt
	}
	for _, o := range s.Items() {
		if o.ID == it.ID {
			break
		}
		if o.TurnID == it.TurnID && o.CreatedAt.After(from) {
			from = o.CreatedAt
		}
	}
	if from.IsZero() || !it.CreatedAt.After(from) {
		return 0, false
	}
	return it.CreatedAt.Sub(from), true
}

// groupAnimating reports whether a group or thought block changes with
// time, and since when: a live "thinking for Ns" counter and a running
// group's elapsed time tick unless motion is off; a running group's bullet
// blinks only with full motion.
func (m *Model) groupAnimating(b *block, o Options) (bool, time.Time) {
	if o.Motion == anim.MotionOff {
		return false, time.Time{}
	}
	switch b.kind {
	case blockThought:
		return b.thought.active(), b.thought.start
	case blockGroup:
		if m.groupSettled(b) {
			return false, time.Time{}
		}
		if b.spawn {
			var start time.Time
			for i := range b.members {
				if blinks, _, st := m.animation(b.members[i].item); blinks && (start.IsZero() || st.Before(start)) {
					start = st
				}
			}
			return !start.IsZero(), start
		}
		// A running group's bullet blinks with full motion; its elapsed
		// time ticks once a call has started (a waiting call is static
		// with reduced motion, as a tool row is).
		gs := m.inspectGroup(b, o.Now)
		return gs.thinking || (gs.running && o.Motion == anim.MotionFull) || !gs.runAt.IsZero(), gs.startAt
	}
	return false, time.Time{}
}

// groupSettled reports a group whose members all belong to turns that
// ended: none of its calls can be waiting, running or ticking (an ended
// turn's call without a result is interrupted or has no result,
// inspectTool), and no observed thought is still open, so nothing in it
// animates. It answers without inspecting the members' results, which
// matters on every frame for the groups of old turns (PERF-TUI-03).
func (m *Model) groupSettled(b *block) bool {
	if m.s == nil {
		return false
	}
	for i := range b.members {
		mb := &b.members[i]
		switch mb.kind {
		case blockThought:
			if mb.thought.active() {
				return false
			}
		case blockItem:
			t := m.s.Turn(mb.item.TurnID)
			if t == nil || !(state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// The spawn block (Claude Code 2.1.337's grouped Agent calls):
//
//	● Running 2 agents… (ctrl+o to expand)
//	   ├ Summarise calc.py
//	   │ ⎿  Initializing…
//	   └ List tests in test_calc.py
//	     ⎿  Initializing…
//
// collapsing to "● 3 background agents launched (↓ to manage)" once
// every agent runs in the background. The hub package renders it.

// SpawnRenderer renders a spawn block from its Agent calls.
type SpawnRenderer func(calls []*state.Item, c RenderCtx) []string

var spawnRenderer SpawnRenderer

// RegisterSpawnRenderer sets the spawn block's renderer (nil: Agent
// calls are not grouped).
func RegisterSpawnRenderer(r SpawnRenderer) { spawnRenderer = r }

// isAgentCall reports an Agent tool call block.
func isAgentCall(b *block) bool {
	if b.kind != blockItem || b.item == nil || b.item.Missing || b.item.Type != state.ItemToolCall {
		return false
	}
	_, name, _ := toolCall(b.item)
	// A web fetch is one tool call of its own, never a row of a spawn
	// block (tool_webfetch_agent.go).
	return name == "Agent" && !isWebFetchAgentCall(b.item)
}

// noSuchToolText starts the result of a call to a tool that does not
// exist (tools.NoSuchTool).
const noSuchToolText = "Error: No such tool available: "

// noSuchTool reports a failed call to a tool the session does not have.
func noSuchTool(v toolView) bool {
	return v.isErr && strings.HasPrefix(noSuchToolOutput(v), noSuchToolText)
}

// invalidParamsText is Claude Code's row for a call of a tool without a
// row of its own whose input the tool refused.
const invalidParamsText = "Invalid tool parameters"

// invalidParams reports a call that failed the check of its input (the
// result is Claude Code's InputValidationError).
func invalidParams(v toolView) bool {
	return v.isErr && strings.HasPrefix(noSuchToolOutput(v), "InputValidationError:")
}

// noSuchToolOutput is the result text without Claude Code's
// <tool_use_error> tags, which its screen does not show.
func noSuchToolOutput(v toolView) string {
	s := strings.TrimSpace(v.output)
	if strings.HasPrefix(s, "<tool_use_error>") && strings.HasSuffix(s, "</tool_use_error>") {
		s = strings.TrimSuffix(strings.TrimPrefix(s, "<tool_use_error>"), "</tool_use_error>")
	}
	return s
}

// activityText is what a running call does, as Claude Code 2.1.339's
// running group row says it (q1r): the call's description in its running
// form ("Verify the build" → "Verifying the build"), else the description
// as written, else the tool's activity ("Running <command>", "Reading
// <file>", "Finding <pattern>", "Searching for <pattern>"). "" for a call
// without one (an MCP call): the row then counts the calls.
func activityText(v toolView, it *state.Item) string {
	desc := strings.Join(strings.Fields(term.Sanitize(argString(v.args, "description"), term.Inline)), " ")
	if desc != "" {
		if r := runningForm(desc); r != "" {
			return r
		}
		// Its first letter is a capital (Claude Code 2.1.358, live).
		r := []rune(desc)
		r[0] = unicode.ToUpper(r[0])
		return string(r)
	}
	arg := displayArg(v.name, toolArg(it), v.ws)
	switch v.name {
	case "Bash", "PowerShell":
		cmd := strings.TrimSpace(term.Sanitize(argString(v.args, "command"), term.Inline))
		if cmd == "" {
			return "Running command"
		}
		// At most 50 characters of the command (Claude Code 2.1.358,
		// live).
		r := []rune(strings.Join(strings.Fields(cmd), " "))
		if len(r) > 50 {
			r = append(r[:49:49], '…')
		}
		return "Running " + string(r)
	case "Read":
		return orElse(arg, "Reading ", "Reading file")
	case "Glob":
		return orElse(arg, "Finding ", "Finding files")
	case "Grep":
		return orElse(arg, "Searching for ", "Searching")
	case "list_directory":
		return orElse(arg, "Listing ", "Listing directory")
	case "WebFetch":
		return orElse(arg, "Fetching ", "Fetching web page")
	case "WebSearch":
		return orElse(arg, "Searching for ", "Searching the web")
	}
	return ""
}

// shownCommand is a shell command as the row under a running call shows
// it: its hidden characters by their code points, unusual spaces as
// spaces (Claude Code 2.1.358, live: `touch a<U+200B>b`).
func shownCommand(cmd string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r > 0x7f && unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, term.Sanitize(cmd, term.Subject))
}

func orElse(arg, verb, none string) string {
	if arg == "" {
		return none
	}
	return verb + arg
}
