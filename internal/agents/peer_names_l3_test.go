package agents_test

import (
	"path/filepath"
	"regexp"
	"testing"

	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// OWN-122, Claude Code 2.1.358 live (`/list-agents` beside sxh's):
//   - a session nobody named is `<folder>-<two hex digits>` to other
//     sessions (`This session: ws-71 [1b2b3a]`), where sxh said
//     `ws-1228-1013`, its default title;
//   - its own row always carries the short ref;
//   - the name stays over a /clear, and the conversation left with the
//     /clear is not listed as another session (sxh listed it `[idle]`)
//     until it runs again.
func TestPeerNamesOfUnnamedAndClearedSessions(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "any", Match: ".", Steps: []fake.ScriptStep{text("ok")}}}})
	base := filepath.Base(h.ws)
	first := h.session(base+"-1228-1013", "controller")
	h.waitTurn(first, h.submit(first, "hello"), "COMPLETED")
	pp, err := h.c.SessionPeers(h.ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	derived := regexp.MustCompile("^" + regexp.QuoteMeta(messaging.Slug(base)) + "-[0-9a-f]{2}$")
	if !derived.MatchString(pp.Self.Handle) || pp.Self.Ref != messaging.Ref(first) {
		t.Fatalf("self = %q [%s], want %s-<2 hex> [%s]", pp.Self.Handle, pp.Self.Ref, base, messaging.Ref(first))
	}
	name := pp.Self.Handle

	// A name somebody chose stays.
	named := h.session("release notes", "controller")
	if np, err := h.c.SessionPeers(h.ctx, named); err != nil || np.Self.Handle != "release-notes" {
		t.Fatalf("named session: %+v %v", np, err)
	}

	// /clear: the new session has the old one's name; the old one is
	// not another session.
	var created struct {
		ID string `json:"id"`
	}
	if err := h.c.Do(h.ctx, "session.create", map[string]any{"name": base + "-1228-1014", "workspace_path": h.ws, "cleared_from": first}, &created); err != nil {
		t.Fatal(err)
	}
	second := created.ID
	if _, err := h.c.SessionAttach(h.ctx, second, "controller"); err != nil {
		t.Fatal(err)
	}
	pp, err = h.c.SessionPeers(h.ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	if pp.Self.Handle != name {
		t.Errorf("after /clear the session is %q, was %q", pp.Self.Handle, name)
	}
	for _, p := range pp.Peers {
		if p.SessionID == first {
			t.Errorf("the conversation left with /clear is listed as another session: %+v", p)
		}
	}
	// A second /clear keeps the name too.
	if err := h.c.Do(h.ctx, "session.create", map[string]any{"name": base + "-1228-1015", "workspace_path": h.ws, "cleared_from": second}, &created); err != nil {
		t.Fatal(err)
	}
	third := created.ID
	if tp, err := h.c.SessionPeers(h.ctx, third); err != nil || tp.Self.Handle != name {
		t.Errorf("after a second /clear: %+v %v", tp, err)
	}
	// Resumed and run again, the first conversation is a session again.
	h.waitTurn(first, h.submit(first, "again"), "COMPLETED")
	pp, err = h.c.SessionPeers(h.ctx, third)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range pp.Peers {
		found = found || p.SessionID == first
	}
	if !found {
		t.Errorf("the first conversation ran again and is not listed: %+v", pp.Peers)
	}
}
