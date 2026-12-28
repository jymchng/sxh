package extmodule_test

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// hookLog is a directory hooks append their stdin JSON to, one file per
// label.
type hookLog struct {
	t   *testing.T
	dir string
}

// spec returns a hook that records its stdin under label (and prints
// extra, when given, as its stdout).
func (l hookLog) spec(label, matcher, extra string) config.HookSpec {
	f := filepath.Join(l.dir, label+".jsonl")
	// One append per payload: hooks of several sessions may run at once.
	cmd := "printf '%s\\n' \"$(cat)\" >> '" + f + "'"
	if extra != "" {
		cmd += "; " + extra
	}
	return config.HookSpec{Matcher: matcher, Command: cmd}
}

// read returns the payloads recorded under label.
func (l hookLog) read(label string) []map[string]any {
	l.t.Helper()
	f, err := os.Open(filepath.Join(l.dir, label+".jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			l.t.Fatalf("%s: bad hook payload %q: %v", label, line, err)
		}
		out = append(out, m)
	}
	return out
}

func (l hookLog) wait(label string, n int) []map[string]any {
	l.t.Helper()
	var got []map[string]any
	waitFor(l.t, label+" hook payloads", func() bool {
		got = l.read(label)
		return len(got) >= n
	})
	return got
}

func (e *env) waitTurn(sid, turnID string) *client.Turn {
	e.t.Helper()
	var got client.Turn
	waitFor(e.t, "turn "+turnID, func() bool {
		if err := e.c.Do(context.Background(), "turn.get", map[string]any{"session_id": sid, "turn_id": turnID}, &got); err != nil {
			return false
		}
		return got.Status == "COMPLETED" || got.Status == "FAILED" || got.Status == "CANCELLED"
	})
	return &got
}

// TestLifecycleHooks: SubagentStart/SubagentStop, PreCompact/PostCompact,
// InstructionsLoaded, ConfigChange and SessionEnd run at the daemon's
// own moments with Claude Code's stdin shapes and matcher subjects
// (EXT-01).
func TestLifecycleHooks(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	e := fullEnv(t, map[string]string{"AGENTS.md": "Project instructions: be kind.\n"}, func(c *config.Config) {
		h := &c.Hooks
		h.SessionStart = hookList(log.spec("SessionStart", "", ""))
		h.Stop = hookList(log.spec("Stop", "", ""))
		h.SubagentStart = hookList(
			log.spec("SubagentStart", "general-purpose", "echo SUBAGENT-START-CONTEXT"),
			log.spec("SubagentStart-other", "Explore", ""),
		)
		h.SubagentStop = hookList(log.spec("SubagentStop", "general-*", ""), log.spec("SubagentStop-other", "Plan", ""))
		h.PreCompact = hookList(log.spec("PreCompact", "manual", ""), log.spec("PreCompact-auto", "auto", ""))
		h.PostCompact = hookList(log.spec("PostCompact", "", ""))
		h.InstructionsLoaded = hookList(log.spec("InstructionsLoaded", "", ""))
		h.ConfigChange = hookList(log.spec("ConfigChange", "local_settings", ""), log.spec("ConfigChange-user", "user_settings", ""))
		h.SessionEnd = hookList(log.spec("SessionEnd", "other", ""), log.spec("SessionEnd-clear", "clear", ""))
	})
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	// Driven as by -p: the subagent runs in the foreground.
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "entrypoint": "sdk-cli"}, nil); err != nil {
		t.Fatal(err)
	}

	hl, err := e.c.HooksList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range []string{"SessionEnd", "SubagentStart", "SubagentStop", "PostCompact", "InstructionsLoaded", "ConfigChange"} {
		if !contains(hl.Events, ev) {
			t.Fatalf("hooks.list events lack %s: %v", ev, hl.Events)
		}
	}

	taskArgs, _ := json.Marshal(map[string]any{"description": "look around", "prompt": "CHILD look around", "run_in_background": false})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Agent", Args: taskArgs}}},
			{Text: []string{"parent done"}},
		}},
		{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{{Text: []string{"child found 42"}}}},
		{Name: "rest", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"SUMMARY-OR-REPLY"}}}},
	}})

	// --- subagent start and stop ---
	if tr := e.run(e.c, sid, "delegate"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	started := e.events(sid, "subagent.started")
	if len(started) != 1 {
		t.Fatalf("subagent.started = %v", started)
	}
	child, _ := started[0]["child_session_id"].(string)
	start := log.wait("SubagentStart", 1)
	if len(start) != 1 || start[0]["hook_event_name"] != "SubagentStart" || start[0]["session_id"] != sid ||
		start[0]["agent_id"] != child || start[0]["agent_type"] != "general-purpose" || start[0]["cwd"] != e.ws {
		t.Fatalf("SubagentStart payload = %v", start)
	}
	stop := log.wait("SubagentStop", 1)
	if len(stop) != 1 || stop[0]["hook_event_name"] != "SubagentStop" || stop[0]["session_id"] != sid || stop[0]["agent_id"] != child ||
		stop[0]["agent_type"] != "general-purpose" || stop[0]["last_assistant_message"] != "child found 42" || stop[0]["stop_hook_active"] != false {
		t.Fatalf("SubagentStop payload = %v", stop)
	}
	if log.read("SubagentStart-other") != nil || log.read("SubagentStop-other") != nil {
		t.Fatal("a subagent hook ran for another agent type (the matcher is the agent type)")
	}
	// The SubagentStart stdout is context for the subagent, not the parent.
	childReqs := e.d.Fake().RequestsFor("child")
	if len(childReqs) == 0 || !strings.Contains(reqText(childReqs[0]), "SUBAGENT-START-CONTEXT") {
		t.Fatalf("SubagentStart context did not reach the subagent: %v", len(childReqs))
	}
	for _, r := range e.d.Fake().RequestsFor("parent") {
		if strings.Contains(reqText(r), "SUBAGENT-START-CONTEXT") {
			t.Fatal("SubagentStart context leaked into the parent")
		}
	}
	// A subagent runs SubagentStart/SubagentStop, not SessionStart/Stop.
	if n := len(log.wait("Stop", 1)); n != 1 {
		t.Fatalf("Stop ran %d times, want 1 (the parent's turn only)", n)
	}
	if n := len(log.read("SessionStart")); n != 1 {
		t.Fatalf("SessionStart ran %d times, want 1 (not for the subagent)", n)
	}
	var recorded []string
	for _, ev := range e.events(child, "hook.executed") {
		if ev["event"] != "InstructionsLoaded" { // asynchronous: checked below
			recorded = append(recorded, ev["event"].(string))
		}
	}
	if strings.Join(recorded, ",") != "SubagentStart,SubagentStop" {
		t.Fatalf("hook.executed in the subagent's log = %v", recorded)
	}

	// --- instructions loaded: once per file, not once per turn ---
	// The subagent loads the instruction files too; its payloads carry
	// agent_id. own keeps the main session's.
	own := func(n int) []map[string]any {
		t.Helper()
		var out []map[string]any
		waitFor(t, "InstructionsLoaded payloads", func() bool {
			out = nil
			for _, p := range log.read("InstructionsLoaded") {
				if p["agent_id"] == nil {
					out = append(out, p)
				}
			}
			return len(out) >= n
		})
		return out
	}
	il := own(1)
	agents := filepath.Join(e.ws, "AGENTS.md")
	if il[0]["hook_event_name"] != "InstructionsLoaded" || il[0]["file_path"] != agents || il[0]["memory_type"] != "Project" ||
		il[0]["load_reason"] != "session_start" || il[0]["session_id"] != sid {
		t.Fatalf("InstructionsLoaded payload = %v", il)
	}
	waitFor(t, "the subagent's InstructionsLoaded", func() bool {
		for _, p := range log.read("InstructionsLoaded") {
			if p["agent_id"] == child && p["session_id"] == sid && p["agent_type"] == "general-purpose" {
				return true
			}
		}
		return false
	})
	if tr := e.run(e.c, sid, "again"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	time.Sleep(300 * time.Millisecond)
	if got := own(1); len(got) != 1 {
		t.Fatalf("InstructionsLoaded ran %d times for one file over two turns", len(got))
	}

	// --- compaction ---
	ct, err := e.c.SessionCompact(ctx, sid, client.CompactOptions{Instructions: "keep the number"})
	if err != nil {
		t.Fatal(err)
	}
	if tr := e.waitTurn(sid, ct.ID); tr.Status != "COMPLETED" {
		t.Fatalf("compaction turn = %+v", tr)
	}
	pre := log.wait("PreCompact", 1)
	if len(pre) != 1 || pre[0]["hook_event_name"] != "PreCompact" || pre[0]["trigger"] != "manual" ||
		pre[0]["custom_instructions"] != "keep the number" || pre[0]["session_id"] != sid {
		t.Fatalf("PreCompact payload = %v", pre)
	}
	post := log.wait("PostCompact", 1)
	if len(post) != 1 || post[0]["hook_event_name"] != "PostCompact" || post[0]["trigger"] != "manual" || post[0]["compact_summary"] != "SUMMARY-OR-REPLY" {
		t.Fatalf("PostCompact payload = %v", post)
	}
	if log.read("PreCompact-auto") != nil {
		t.Fatal("a PreCompact hook with matcher auto ran for a manual compaction")
	}
	// Without instructions custom_instructions is JSON null, as in Claude Code.
	ct, err = e.c.SessionCompact(ctx, sid, client.CompactOptions{})
	if err == nil {
		e.waitTurn(sid, ct.ID)
		if pre := log.read("PreCompact"); len(pre) == 2 {
			if v, present := pre[1]["custom_instructions"]; !present || v != nil {
				t.Fatalf("custom_instructions without instructions = %v (present %v)", v, present)
			}
		}
	}
	// After a compaction the instruction files are reported again.
	if tr := e.run(e.c, sid, "after compaction"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	il = own(2)
	if il[1]["load_reason"] != "compact" || il[1]["file_path"] != agents {
		t.Fatalf("InstructionsLoaded after compaction = %v", il[1])
	}

	// --- config change ---
	if _, err := e.c.SettingsUpdate(ctx, sid, "local", "outputStyle", "set", "Concise"); err != nil {
		t.Fatal(err)
	}
	// Every session of the workspace gets the hook; the runs may land in
	// any order, so look for this session's.
	var cc []map[string]any
	waitFor(t, "this session's ConfigChange", func() bool {
		for _, p := range log.read("ConfigChange") {
			if p["session_id"] == sid {
				cc = []map[string]any{p}
				return true
			}
		}
		return false
	})
	if cc[0]["hook_event_name"] != "ConfigChange" || cc[0]["source"] != "local_settings" ||
		cc[0]["file_path"] != filepath.Join(e.ws, ".sxh", "settings.local.json") {
		t.Fatalf("ConfigChange payload = %v (session %s)", cc, sid)
	}
	if log.read("ConfigChange-user") != nil {
		t.Fatal("a ConfigChange hook with matcher user_settings ran for a local settings change")
	}

	// --- session end: the client's process ends (OWN-122), then the
	// session is archived; the hooks run once ---
	if err := e.c.Do(ctx, "session.detach", map[string]any{"session_id": sid, "reason": "other", "session_end": true}, nil); err != nil {
		t.Fatal(err)
	}
	se := log.wait("SessionEnd", 1)
	if se[0]["hook_event_name"] != "SessionEnd" || se[0]["reason"] != "other" || se[0]["session_id"] != sid {
		t.Fatalf("SessionEnd payload = %v", se)
	}
	if _, err := e.c.SessionAttach(ctx, sid, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := e.c.Do(ctx, "session.archive", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(log.read("SessionEnd")); n != 1 {
		t.Fatalf("SessionEnd ran %d times", n)
	}
	if log.read("SessionEnd-clear") != nil {
		t.Fatal("a SessionEnd hook with matcher clear ran for reason other")
	}
}

// TestPreCompactHookBlocksCompaction: a PreCompact hook exiting 2 stops
// the compaction; nothing is summarised or stored.
func TestPreCompactHookBlocksCompaction(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.PreCompact = hookList(config.HookSpec{Command: `echo "not now" >&2; exit 2`})
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "any", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"reply"}}}},
	}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	before := len(e.d.Fake().Requests())
	ct, err := e.c.SessionCompact(ctx, sid, client.CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tr := e.waitTurn(sid, ct.ID)
	if tr.Status != "FAILED" || !strings.Contains(tr.Error, "Compaction blocked by PreCompact hook: [") || !strings.Contains(tr.Error, "not now") {
		t.Fatalf("blocked compaction turn = %+v", tr)
	}
	if n := len(e.d.Fake().Requests()); n != before {
		t.Fatalf("a blocked compaction called the model (%d -> %d requests)", before, n)
	}
	if evs := e.events(sid, "session.compacted"); len(evs) != 0 {
		t.Fatalf("session.compacted after a blocked compaction: %v", evs)
	}
	evs := e.events(sid, "hook.executed")
	if last := evs[len(evs)-1]; last["event"] != "PreCompact" || last["blocked"] != true || last["matcher"] != "" {
		t.Fatalf("hook.executed = %v", last)
	}
}

// TestHookProgressAndBlockWording: while hooks run the daemon emits
// hook.progress (status and n/m) for the activity line, a hook's
// statusMessage replaces the default status, and a blocking PreToolUse
// hook is worded as Claude Code words it.
func TestHookProgressAndBlockWording(t *testing.T) {
	t.Parallel()
	const blocker = "sh deny.sh"
	e := newEnv(t, envOpts{
		files: map[string]string{"secret.txt": "x", "deny.sh": "echo secrets stay put >&2\nexit 2\n"},
		configure: func(c *config.Config) {
			c.Hooks.PreToolUse = hookList(
				config.HookSpec{Matcher: "Read", Command: "sleep 0.2", StatusMessage: "Checking policy"},
				config.HookSpec{Matcher: "Read", Command: blocker},
			)
		},
	})
	ctx := context.Background()
	sid := e.session(e.c, "controller")
	stream, err := e.c.Subscribe(ctx, sid, 0, 256)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Unsubscribe()
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"path":"secret.txt"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	if tr := e.run(e.c, sid, "read it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	want := "PreToolUse:Read hook error: [" + blocker + "]: secrets stay put"
	if got := reqText(reqs[len(reqs)-1]); !strings.Contains(got, want) {
		t.Fatalf("the tool result lacks %q: %s", want, got)
	}

	var seen []string
	deadline := time.After(20 * time.Second)
collect:
	for {
		select {
		case env, ok := <-stream.C:
			if !ok {
				break collect
			}
			if env.Type != "hook.progress" {
				continue
			}
			var p struct {
				Event  string `json:"event"`
				State  string `json:"state"`
				Index  int    `json:"index"`
				Total  int    `json:"total"`
				Status string `json:"status"`
				Tool   string `json:"tool"`
				TurnID string `json:"turn_id"`
			}
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				t.Fatal(err)
			}
			if p.Event != "PreToolUse" || p.Tool != "Read" || p.TurnID == "" || p.Total != 2 {
				t.Fatalf("hook.progress = %+v", p)
			}
			seen = append(seen, p.State+" "+p.Status+" "+string(rune('0'+p.Index))+"/"+string(rune('0'+p.Total)))
			if p.State == "done" {
				break collect
			}
		case <-deadline:
			t.Fatalf("hook.progress events so far: %v", seen)
		}
	}
	wantSeen := "running Checking policy 1/2|running running PreToolUse hooks 2/2|done  2/2"
	if got := strings.Join(seen, "|"); got != wantSeen {
		t.Fatalf("hook.progress\n got %s\nwant %s", got, wantSeen)
	}
}

// TestSessionEndReason (EXT-01): session.archive carries Claude Code's
// SessionEnd reason; the hook whose matcher is that reason runs, the
// event says it, and an unknown reason is refused.
func TestSessionEndReason(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.SessionEnd = hookList(log.spec("SessionEnd-logout", "logout", ""), log.spec("SessionEnd-other", "other", ""))
	})
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	err := e.c.Do(ctx, "session.archive", map[string]any{"session_id": sid, "reason": "bored"}, nil)
	if code := rpcCode(err); code != -32602 {
		t.Fatalf("unknown reason: %v", err)
	}
	if _, err := e.c.SessionArchive(ctx, sid, "logout"); err != nil {
		t.Fatal(err)
	}
	se := log.wait("SessionEnd-logout", 1)
	if se[0]["reason"] != "logout" || se[0]["session_id"] != sid {
		t.Fatalf("SessionEnd payload = %v", se)
	}
	if log.read("SessionEnd-other") != nil {
		t.Fatal("the hook for reason other ran for logout")
	}
	if ev := e.events(sid, "session.archived"); len(ev) != 1 || ev[0]["reason"] != "logout" {
		t.Fatalf("session.archived = %v", ev)
	}
}

// TestConfigChangeHookVetoes (EXT-01): ConfigChange hooks run before
// settings.update writes the change; exit 2 vetoes it (the call fails
// with the hook's reason and the file is unchanged); a hook that lets it
// through sees the change once for the session that made it.
func TestConfigChangeHookVetoes(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.ConfigChange = hookList(log.spec("ConfigChange", "local_settings",
			`case "$(cat '`+filepath.Join(log.dir, "ConfigChange.jsonl")+`' | wc -l)" in *1) echo "no style changes today" >&2; exit 2;; esac`))
	})
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	local := filepath.Join(e.ws, ".sxh", "settings.local.json")

	_, err := e.c.SettingsUpdate(ctx, sid, "local", "outputStyle", "set", "Concise")
	if code := rpcCode(err); code != -32004 || !strings.Contains(err.Error(), "no style changes today") {
		t.Fatalf("vetoed update: %v", err)
	}
	if b, _ := os.ReadFile(local); strings.Contains(string(b), "Concise") {
		t.Fatalf("the vetoed change was written: %s", b)
	}

	if _, err := e.c.SettingsUpdate(ctx, sid, "local", "outputStyle", "set", "Concise"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(local); !strings.Contains(string(b), "Concise") {
		t.Fatalf("the allowed change was not written: %s", b)
	}
	time.Sleep(300 * time.Millisecond) // a second (observer) run would land here
	if runs := log.read("ConfigChange"); len(runs) != 2 || runs[1]["file_path"] != local || runs[1]["source"] != "local_settings" {
		t.Fatalf("ConfigChange runs = %v", runs)
	}
}
