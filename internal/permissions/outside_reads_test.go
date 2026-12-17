package permissions

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

func outsideInfo(p string) *tools.PathInfo {
	return &tools.PathInfo{Given: p, Abs: p, Real: p, Outside: true}
}

// PERM-33: auto mode reads outside the working directories without
// asking once the choice was made, and asks the choice before that; the
// read block refuses such reads in every mode (Claude Code 2.1.337).
func TestEvaluateOutsideReads(t *testing.T) {
	rs := defaultRules()
	read := func(mode Mode, tool string) Query {
		query := q(mode, tool, readFx, "/etc/hosts")
		query.Path = outsideInfo("/etc/hosts")
		return query
	}
	for _, tool := range []string{"Read", "Glob", "Grep"} {
		v := Evaluate(read(ModeAuto, tool), rs)
		if v.Effect != Ask || !v.OutsideReads || v.Classify || v.Reason != OutsideReadsExplainer {
			t.Errorf("%s, first read: %+v", tool, v)
		}
		query := read(ModeAuto, tool)
		query.OutsideReadsAnswered = true
		if v := Evaluate(query, rs); v.Effect != Allow || v.OutsideReads {
			t.Errorf("%s, after the choice: %+v", tool, v)
		}
	}
	// The other modes ask as before; plan mode never offers the choice.
	for _, m := range []Mode{ModeDefault, ModeAcceptEdits, ModePlan} {
		if v := Evaluate(read(m, "Read"), rs); v.Effect != Ask || v.OutsideReads {
			t.Errorf("%s: %+v", m, v)
		}
	}

	// The read block.
	for _, m := range []Mode{ModeDefault, ModeAcceptEdits, ModePlan, ModeAuto, ModeBypass, ModeDontAsk} {
		query := read(m, "Read")
		query.BlockOutsideReads, query.BlockSource, query.OutsideReadsAnswered = true, "user", true
		v := Evaluate(query, rs)
		if v.Effect != Deny || !strings.Contains(v.Reason, "the user settings block reads outside the working directories (permissions.blockReadsOutsideWorkingDirectories)") ||
			!strings.HasPrefix(v.Reason, "/etc/hosts is outside the working directories;") {
			t.Errorf("%s with the block: %+v", m, v)
		}
	}
	// A read inside, and a write outside, are not its business.
	inside := q(ModeDefault, "Read", readFx, "a.go")
	inside.BlockOutsideReads = true
	if v := Evaluate(inside, rs); v.Effect != Allow {
		t.Errorf("read inside with the block: %+v", v)
	}
	// An allow rule that names the path lifts the block.
	lifted := rs
	lifted.Settings = append(lifted.Settings, mustParse(t, "Read(//etc/**)", Allow)...)
	query := read(ModeDefault, "Read")
	query.BlockOutsideReads = true
	if v := Evaluate(query, lifted); v.Effect != Allow {
		t.Errorf("allow rule on the path with the block: %+v", v)
	}
	// D349-07 (Claude Code 2.1.349): with the block, auto mode and plan
	// mode with auto underneath hand a shell command to the classifier,
	// one that names a path outside included; Read still refuses.
	for _, mode := range []Mode{ModeAuto, ModePlan} {
		for _, cmd := range []string{"cat /etc/hostname", "make test", "git status && cat ../x"} {
			if mode == ModePlan && cmd == "make test" {
				continue // plan mode refuses it before anything else
			}
			c := q(mode, "Bash", shellFx, cmd)
			c.PlanAuto = mode == ModePlan
			if v := Evaluate(c, rs); !v.Classify {
				t.Errorf("%s %q without the block: %+v", mode, cmd, v)
			}
			c.BlockOutsideReads = true
			if v := Evaluate(c, rs); v.Effect != Ask || !v.Classify {
				t.Errorf("%s %q with the block: %+v", mode, cmd, v)
			}
		}
		r := read(mode, "Read")
		r.PlanAuto = mode == ModePlan
		r.BlockOutsideReads = true
		if v := Evaluate(r, rs); v.Effect != Deny {
			t.Errorf("%s Read outside with the block: %+v", mode, v)
		}
	}
}

// PERM-33: the choice as an approval: its title, options and the four
// answers.
func TestCheckOutsideReadsChoice(t *testing.T) {
	svc, db, _ := newTestService(t, 5*time.Second, config.DefaultPermissionRules(), nil)
	ctx := context.Background()
	newSession := func(name string) tools.CheckRequest {
		sess := session.New(name, "/work/proj")
		sess.Config = map[string]string{SessionConfigKey: string(ModeAuto)}
		if err := (sqlite.SessionRepo{}).InsertTx(ctx, db.SQL(), sess); err != nil {
			t.Fatal(err)
		}
		return tools.CheckRequest{SessionID: sess.ID, TurnID: "trn_" + hexStr(), Tool: "Read",
			Resource: "/etc/hostname", Effects: []tools.Effect{tools.EffectRead}, CallID: "c1", Path: outsideInfo("/etc/hostname")}
	}
	type result struct {
		ok     bool
		reason string
	}
	ask := func(req tools.CheckRequest) (string, <-chan result) {
		t.Helper()
		out := make(chan result, 1)
		go func() {
			ok, reason, _ := svc.Check(ctx, req)
			out <- result{ok, reason}
		}()
		return waitPending(t, svc, req.SessionID).ID, out
	}
	runs := func(req tools.CheckRequest) {
		t.Helper()
		ok, reason, err := svc.Check(ctx, req)
		if err != nil || !ok {
			t.Fatalf("read asked or was refused: %v %q %v", ok, reason, err)
		}
	}

	a := newSession("a")
	id, done := ask(a)
	d, err := svc.Detail(ctx, id)
	if err != nil || d.Title != "Read outside the working directories" || d.Reason != OutsideReadsExplainer {
		t.Fatalf("detail %+v (%v)", d, err)
	}
	var opts []GrantOption
	_ = json.Unmarshal(d.GrantOptions, &opts)
	if len(opts) != 2 || opts[0].Scope != ScopeOutsideReads || opts[0].Label != "Yes, and keep allowing any reads outside the working directories" ||
		opts[1].Scope != ScopeOnce || opts[1].Label != "Yes, but ask again next time" {
		t.Fatalf("grant options %+v", opts)
	}
	deny := DenyOptions(d)
	if len(deny) != 2 || deny[0].ID != DenyBlockOutsideReads || deny[0].Label != "No, and block reads outside the working directories from now on" ||
		deny[1].ID != "" || deny[1].Label != "No, and ask again next time" {
		t.Fatalf("deny options %+v", deny)
	}
	// A grant scope is not an answer to the choice.
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Scope: ScopeSession}); !errors.Is(err, ErrInvalidDecision) {
		t.Fatalf("scope session: %v", err)
	}
	// "No, and ask again next time": this read only.
	if _, err := svc.Decide(ctx, id, "alice", false, ""); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.ok || r.reason != "The user did not allow this read outside the working directories." {
		t.Fatalf("plain refusal: %+v", r)
	}
	// "Yes, but ask again next time": the session reads on, the next
	// session asks.
	id, done = ask(a)
	if _, err := svc.Decide(ctx, id, "alice", true, ""); err != nil {
		t.Fatal(err)
	}
	if r := <-done; !r.ok {
		t.Fatalf("yes once: %+v", r)
	}
	runs(a)
	b := newSession("b")
	id, done = ask(b)
	// "No, and block": the caller writes the setting; the model is told.
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{BlockOutsideReads: true}); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.ok || !strings.HasPrefix(r.reason, "The user chose to block reads outside the working directories (permissions.blockReadsOutsideWorkingDirectories).") {
		t.Fatalf("block: %+v", r)
	}
	svc.BlockOutsideReadsFor(b.SessionID)
	if ok, reason, _ := svc.Check(ctx, b); ok || !strings.Contains(reason, "block reads outside the working directories") {
		t.Fatalf("fenced session read: %v %q", ok, reason)
	}
	// "Yes, and keep allowing": remembered for every session.
	c := newSession("c")
	id, done = ask(c)
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Scope: ScopeOutsideReads}); err != nil {
		t.Fatal(err)
	}
	if r := <-done; !r.ok {
		t.Fatalf("keep allowing: %+v", r)
	}
	runs(c)
	runs(newSession("d"))
	// An ordinary approval takes neither answer.
	e := newSession("e")
	e.Tool, e.Resource, e.Effects, e.Path = "Bash", "rm -rf .", []tools.Effect{tools.EffectShell}, nil
	t.Setenv(EnvDisableRemovalTimeout, "1")
	id, done = ask(e)
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Scope: ScopeOutsideReads}); !errors.Is(err, ErrInvalidDecision) {
		t.Fatalf("outside_reads on an ordinary approval: %v", err)
	}
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{BlockOutsideReads: true}); !errors.Is(err, ErrInvalidDecision) {
		t.Fatalf("block on an ordinary approval: %v", err)
	}
	if _, err := svc.Decide(ctx, id, "alice", false, ""); err != nil {
		t.Fatal(err)
	}
	<-done
}
