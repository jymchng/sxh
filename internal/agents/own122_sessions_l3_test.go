package agents_test

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// OWN-122, Claude Code 2.1.358 (live, two sessions sharing one config
// directory): SendMessage with notify_when_idle and no message is a pure
// subscription. The other session's model is told nothing, its user
// reads who asked, and the asking session gets one idle notice.
func TestNotifyWhenIdleWithoutMessage(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "b", Match: "^warm$", Steps: []fake.ScriptStep{text("warm done")}},
		{Name: "a", Match: "^watch$", Steps: []fake.ScriptStep{
			calls(sendTool("n1", map[string]any{"to": "bee", "notify_when_idle": true})), text("subscribed"),
		}},
		{Name: "a-notice", Match: `Cross-session idle notice`, Steps: []fake.ScriptStep{text("good")}},
	}})
	a := h.session("ay", "controller")
	b := h.session("bee", "controller")
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": a, "message_peers": b}, nil); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(b, h.submit(b, "warm"), "COMPLETED")
	h.waitTurn(a, h.submit(a, "watch"), "COMPLETED")
	got := lastToolResult(h.req("a", 1))
	if want := `{"success":true,"message":"Subscribed — you will get one notice here when \"bee\" is next idle (or exits). Do not poll or wait for it; carry on. (bee is another sxh session on this machine)"`; !strings.HasPrefix(got, want) {
		t.Fatalf("result %q, want prefix %q", got, want)
	}
	h.eventually("a gets the idle notice", func() bool { return len(h.d.Fake().RequestsFor("a-notice")) == 1 })
	nr := h.req("a-notice", 0)
	if last := nr.Messages[len(nr.Messages)-1].Text(); !strings.Contains(last, "Its harness reports: «warm done».") {
		t.Fatalf("notice %q", last)
	}
	// b's user reads who asked, once; b's model was not called again.
	asked := 0
	for _, it := range h.items(b) {
		if it.Type == "message_notice" && strings.Contains(string(it.Content), "ay asked to be told when this session is next idle") {
			asked++
		} else if it.Type == "message_notice" {
			t.Fatalf("another notice in the watched session: %s", it.Content)
		}
	}
	if asked != 1 {
		t.Fatalf("%d notices of who asked, want 1", asked)
	}
	if n := len(h.d.Fake().RequestsFor("b")); n != 1 {
		t.Fatalf("the watched session's model was called %d times, want 1", n)
	}
	in, err := h.c.SessionMessages(h.ctx, b, client.MessagesOptions{Direction: "inbox"})
	if err != nil || len(in.Messages) != 1 {
		t.Fatalf("the watched session's inbox: %v %+v", err, in)
	}
	for _, m := range in.Messages {
		if m.State == "pending" {
			t.Fatalf("a subscription waits to be delivered: %+v", m)
		}
	}
	// A message is still required without notify_when_idle.
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "e", Match: "^empty$", Steps: []fake.ScriptStep{calls(sendTool("e1", map[string]any{"to": "bee"})), text("ok")}},
	}})
	// The turn of the idle notice may still be ending.
	h.waitTurn(a, h.submitIdle(a, "empty"), "COMPLETED")
	if got := lastToolResult(h.req("e", 1)); !strings.Contains(got, "message") {
		t.Fatalf("a call without message and subscription: %q", got)
	}
}

// OWN-122, Claude Code 2.1.358 (live): a session that ended is not
// reachable, and a new session started under its name gets the message.
// In sxh the ended session stays in the daemon: of several sessions of
// one name, the one a client has open is the one addressed.
func TestSendToNameOfOpenSession(t *testing.T) {
	h := start(t)
	a := h.session("ay", "controller")
	old := h.session("twin", "controller")
	cur := h.session("twin", "controller")
	send := func() (map[string]any, error) {
		return h.sendRaw(map[string]any{"from_session_id": a, "to": "twin", "text": "hi " + time.Now().Format(time.RFC3339Nano)})
	}
	if _, err := send(); err == nil {
		t.Fatal("two open sessions of one name: want an ambiguous refusal")
	} else if reason, _ := client.MessageRefusal(err); reason != "ambiguous_target" {
		t.Fatalf("refusal %v", err)
	}
	if err := h.c.Detach(h.ctx, old); err != nil {
		t.Fatal(err)
	}
	r, err := send()
	if err != nil || r["to_session_id"] != cur {
		t.Fatalf("sent to %v (%v), want the open session %s", r["to_session_id"], err, cur)
	}
}

// OWN-122, Claude Code 2.1.358 (live: `claude --bg` on a request that
// does not answer): a background session that has reported nothing yet
// reads `starting…` in the agents view (its job state has
// `detail: "starting…"`), where a reply to a job that already ran reads
// the reply's text. sxh read the prompt in both cases
// (`slowjob three  slowjob three`). A session that is no background job
// reads its prompt as before.
func TestBackgroundJobReadsStartingUntilItReports(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "first", Match: "^first job$", Steps: []fake.ScriptStep{{Text: []string{"first done"}, Hold: "g-first"}}},
		{Name: "reply", Match: "^a reply$", Steps: []fake.ScriptStep{{Text: []string{"reply done"}, Hold: "g-reply"}}},
		{Name: "plain", Match: "^plain one$", Steps: []fake.ScriptStep{{Text: []string{"plain done"}, Hold: "g-plain"}}},
	}})
	job := h.session("job", "controller")
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": job, "background": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	// `sxh --bg` marks its session so.
	if err := h.c.Do(h.ctx, "session.update", map[string]any{"session_id": job, "metadata": map[string]string{"background": "1"}}, nil); err != nil {
		t.Fatal(err)
	}
	first := h.submit(job, "first job")
	if err := h.d.Fake().WaitHeld(h.ctx, "g-first"); err != nil {
		t.Fatal(err)
	}
	h.waitEntry(job, "running", "starting…")
	h.d.Fake().Release("g-first")
	h.waitTurn(job, first, "COMPLETED")
	// A reply to the job: its text, not `starting…`.
	second := h.submitIdle(job, "a reply")
	if err := h.d.Fake().WaitHeld(h.ctx, "g-reply"); err != nil {
		t.Fatal(err)
	}
	if e := h.waitEntry(job, "running", ""); e.Activity != "a reply" {
		t.Fatalf("a reply to a job that ran: activity %q, want the reply", e.Activity)
	}
	h.d.Fake().Release("g-reply")
	h.waitTurn(job, second, "COMPLETED")
	// A session started from the agents view (background, not `--bg`)
	// reads its prompt from the start (Claude Code 2.1.358, live).
	view := h.session("view", "controller")
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": view, "background": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "view", Match: "^view task$", Steps: []fake.ScriptStep{{Text: []string{"view done"}, Hold: "g-view"}}},
		{Name: "plain", Match: "^plain one$", Steps: []fake.ScriptStep{{Text: []string{"plain done"}, Hold: "g-plain"}}},
	}})
	fourth := h.submit(view, "view task")
	if err := h.d.Fake().WaitHeld(h.ctx, "g-view"); err != nil {
		t.Fatal(err)
	}
	if e := h.waitEntry(view, "running", ""); e.Activity != "view task" {
		t.Fatalf("a session started from the agents view: activity %q, want its prompt", e.Activity)
	}
	h.d.Fake().Release("g-view")
	h.waitTurn(view, fourth, "COMPLETED")
	// A session that is not a background job reads its prompt.
	plain := h.session("plain", "controller")
	third := h.submit(plain, "plain one")
	if err := h.d.Fake().WaitHeld(h.ctx, "g-plain"); err != nil {
		t.Fatal(err)
	}
	if e := h.waitEntry(plain, "running", ""); e.Activity != "plain one" {
		t.Fatalf("a session in a terminal: activity %q, want its prompt", e.Activity)
	}
	h.d.Fake().Release("g-plain")
	h.waitTurn(plain, third, "COMPLETED")
}

// OWN-122, Claude Code 2.1.358 (live): the label of a background job is
// refused when another job that is not over has it: a second `--bg` job
// whose label came out as the name of the first, which had answered and
// was idle, was asked three times and kept its prompt as its name. sxh
// counted only the sessions in a turn, so both read the same name.
func TestJobLabelOfAnIdleJobIsTaken(t *testing.T) {
	on := true
	h := start(t, func(c *config.Config) {
		c.Agents.JobStateDetail = &on
		c.Agents.AutoName = &on
	})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "cls", MatchSystem: "HANDED OVER", Then: "repeat_last", Steps: []fake.ScriptStep{
			text(`{"state":"working","detail":"waiting on the deploy","tempo":"idle"}`)}},
		{Name: "label", Match: "2-4 word lowercase label", Then: "repeat_last", Steps: []fake.ScriptStep{text("deploy watch")}},
		{Name: "job", Match: "^watch the (first|second) deploy$", Then: "repeat_last", Steps: []fake.ScriptStep{text("The deploy is rolling; I will check back.")}},
	}})
	job := func(prompt string) string {
		sid := h.session(prompt, "controller")
		if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": sid, "background": "true"}, nil); err != nil {
			t.Fatal(err)
		}
		if err := h.c.Do(h.ctx, "session.update", map[string]any{"session_id": sid, "name": prompt, "metadata": map[string]string{"background": "1", "name_source": ""}}, nil); err != nil {
			t.Fatal(err)
		}
		h.waitTurn(sid, h.submit(sid, prompt), "COMPLETED")
		return sid
	}
	first := job("watch the first deploy")
	h.eventually("the first job's label", func() bool { return h.entryOf(first).Name == "deploy watch" })
	h.waitEntry(first, "working", "waiting on the deploy")
	labels := func() int {
		n := 0
		for _, r := range h.d.Fake().RequestsFor("label") {
			if strings.Contains(r.Messages[len(r.Messages)-1].Text(), `User: "watch the second deploy"`) {
				n++
			}
		}
		return n
	}
	second := job("watch the second deploy")
	h.eventually("the second job to be asked again, told what is taken", func() bool { return labels() >= 3 })
	h.waitEntry(second, "working", "waiting on the deploy")
	if e := h.entryOf(second); e.Name != "watch the second deploy" {
		t.Fatalf("the second job took the first one's name: %q", e.Name)
	}
	reqs := h.d.Fake().RequestsFor("label")
	if last := reqs[len(reqs)-1].Messages; !strings.Contains(last[len(last)-1].Text(), "Avoid these (already taken): deploy watch") {
		t.Fatalf("the last label request does not name what is taken: %q", last[len(last)-1].Text())
	}
}
