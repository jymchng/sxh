package workflow

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// cutSpawner starts every agent and ends the ones whose prompt is in
// cut without a result, as an agent that was running when its run was
// stopped (the journal keeps "started" alone).
type cutSpawner struct {
	fakeSpawner
	cut    map[string]bool
	cancel context.CancelFunc
}

func (c *cutSpawner) RunAgent(ctx context.Context, req AgentRequest, ev AgentEvents) AgentOutcome {
	if !c.cut[req.Prompt] {
		return c.fakeSpawner.RunAgent(ctx, req, ev)
	}
	c.mu.Lock()
	c.calls = append(c.calls, req)
	c.mu.Unlock()
	ev.Started("cut-"+req.Prompt, "")
	c.cancel() // the run ends while this agent works
	<-ctx.Done()
	return AgentOutcome{Err: errors.New(ErrAborted)}
}

// Claude Code 2.1.352 (D352-15, live: captures/cc-2.1.353/
// workflow-agent-continue): a resumed workflow continues the agent that
// was cut off mid-run, under the same agent id, in place of starting it
// over. The runtime names that agent to the spawner; agents that
// finished come from the journal, an agent that failed or whose call
// changed starts anew.
func TestResumeContinuesCutOffAgent(t *testing.T) {
	dir := t.TempDir()
	script := head + `const a = await agent('one'); const b = await agent('two'); return [a, b, await agent('three')]`
	_, body, err := ParseMeta(script, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	sp := &cutSpawner{cut: map[string]bool{"two": true}, cancel: cancel}
	Run(ctx, body, Options{Spawner: sp, Journal: NewJournal(dir)})
	cancel()
	if got := strings.Join(sp.prompts(), ","); got != "one,two" {
		t.Fatalf("first run ran %q", got)
	}
	for _, c := range sp.calls {
		if c.ContinueAgentID != "" {
			t.Fatalf("a first run continues %q for %q", c.ContinueAgentID, c.Prompt)
		}
	}

	sp2 := &fakeSpawner{}
	res := runScript(t, script, sp2, Options{Journal: NewJournal(dir)})
	if res.Error != "" || strings.Join(sp2.prompts(), ",") != "two,three" {
		t.Fatalf("resume %+v ran %v", res, sp2.prompts())
	}
	if got := sp2.calls[0].ContinueAgentID; got != "cut-two" {
		t.Fatalf("the cut-off call continues %q, want cut-two", got)
	}
	if got := sp2.calls[1].ContinueAgentID; got != "" {
		t.Fatalf("a call that never started continues %q", got)
	}

	// An edited prompt is another call: nothing to continue.
	dir2 := t.TempDir()
	ctx, cancel = context.WithCancel(context.Background())
	sp = &cutSpawner{cut: map[string]bool{"two": true}, cancel: cancel}
	Run(ctx, body, Options{Spawner: sp, Journal: NewJournal(dir2)})
	cancel()
	sp3 := &fakeSpawner{}
	res = runScript(t, strings.Replace(script, "'two'", "'TWO'", 1), sp3, Options{Journal: NewJournal(dir2)})
	if res.Error != "" || strings.Join(sp3.prompts(), ",") != "TWO,three" || sp3.calls[0].ContinueAgentID != "" {
		t.Fatalf("edited resume %+v ran %v, continues %q", res, sp3.prompts(), sp3.calls[0].ContinueAgentID)
	}
}

// An agent the earlier run recorded as failed starts over.
func TestResumeDoesNotContinueFailedAgent(t *testing.T) {
	dir := t.TempDir()
	script := head + `let a = null; try { a = await agent('one') } catch (e) { a = 'caught' }; return a`
	sp := &fakeSpawner{fn: func(AgentRequest) AgentOutcome { return AgentOutcome{Err: errors.New("broke")} }}
	if res := runScript(t, script, sp, Options{Journal: NewJournal(dir)}); res.Error != "" {
		t.Fatalf("first run %+v", res)
	}
	sp2 := &fakeSpawner{}
	res := runScript(t, script, sp2, Options{Journal: NewJournal(dir)})
	if res.Error != "" || len(sp2.calls) != 1 || sp2.calls[0].ContinueAgentID != "" {
		t.Fatalf("resume %+v calls %+v", res, sp2.calls)
	}
}
