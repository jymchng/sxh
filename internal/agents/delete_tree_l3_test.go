package agents_test

import (
	"slices"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// HUB-12: session.delete removes the whole subagent tree, as Claude
// Code's `claude rm` removes a job with the subagents running inside it:
// still-running descendants are stopped first, every session of the tree
// is deleted, deleted_ids lists them (the session first), and a client
// attached to a descendant cannot delete the tree.
func TestSessionDeleteTree(t *testing.T) {
	h := start(t, func(c *config.Config) { c.Agents.MaxDepth = 2 }) // a grandchild
	caps, err := h.c.Capabilities(h.ctx)
	if err != nil || !caps.Has("session_delete_tree") || !caps.HasMethod("session.delete") {
		t.Fatalf("runtime.capabilities lacks session_delete_tree (%v)", err)
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "spawn", Match: "^spawn$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "kid", "KID", true)), text("spawned"),
		}},
		{Name: "kid", Match: "^KID$", Steps: []fake.ScriptStep{
			calls(taskCall("c2", "grandkid", "GK", true)),
			{Text: []string{"kid"}, Hold: "kid-hold"},
		}},
		{Name: "gk", Match: "^GK$", Steps: []fake.ScriptStep{{Text: []string{"gk"}, Hold: "gk-hold"}}},
		{Name: "any", Match: ".", Steps: []fake.ScriptStep{text("ok")}},
	}})
	defer h.d.Fake().Release("kid-hold")
	defer h.d.Fake().Release("gk-hold")
	other := h.session("other", "admin")
	p := h.session("parent", "admin")
	h.waitTurn(p, h.submit(p, "spawn"), "COMPLETED")
	kids := h.children(p)
	if len(kids) != 1 {
		t.Fatalf("children %v", kids)
	}
	kid := kids[0]
	if err := h.d.Fake().WaitHeld(h.ctx, "kid-hold"); err != nil {
		t.Fatal(err)
	}
	if err := h.d.Fake().WaitHeld(h.ctx, "gk-hold"); err != nil {
		t.Fatal(err)
	}
	gks := h.children(kid)
	if len(gks) != 1 {
		t.Fatalf("grandchildren %v", gks)
	}
	gk := gks[0]
	if _, err := h.d.App.SessionArchive(h.ctx, p); err != nil {
		t.Fatal(err)
	}

	// A client attached to a descendant cannot delete the tree: the
	// attached session is never deleted.
	viewer := h.d.Client(t, client.Options{ClientID: "viewer"})
	if _, err := viewer.SessionAttach(h.ctx, gk, "observer"); err != nil {
		t.Fatal(err)
	}
	if _, err := viewer.SessionAttach(h.ctx, p, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := viewer.SessionDelete(h.ctx, p); err == nil {
		t.Fatal("a client attached to a subagent deleted its tree")
	}
	for _, id := range []string{p, kid, gk} {
		if _, err := h.d.App.SessionGet(h.ctx, id); err != nil {
			t.Fatalf("refused delete removed %s: %v", id, err)
		}
	}
	if err := viewer.Detach(h.ctx, gk); err != nil {
		t.Fatal(err)
	}

	res, err := h.c.SessionDelete(h.ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Deleted || !slices.Equal(res.DeletedIDs, []string{p, kid, gk}) {
		t.Fatalf("delete result %+v, want [%s %s %s]", res, p, kid, gk)
	}
	for _, id := range []string{p, kid, gk} {
		if _, err := h.d.App.SessionGet(h.ctx, id); err == nil {
			t.Fatalf("session %s survived the delete", id)
		}
		if envs, err := h.d.App.EventsReplay(h.ctx, id, 0, 10, nil); err == nil && len(envs) > 0 {
			t.Fatalf("session %s kept %d events", id, len(envs))
		}
	}
	if _, err := h.d.App.SessionGet(h.ctx, other); err != nil {
		t.Fatalf("unrelated session deleted: %v", err)
	}
	// A non-archived session still cannot be deleted.
	if _, err := h.c.SessionDelete(h.ctx, other); err == nil {
		t.Fatal("deleted an open session")
	}
}
