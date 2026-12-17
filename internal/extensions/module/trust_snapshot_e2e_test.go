package extmodule_test

import (
	"context"
	"testing"
)

// TestTrustDecisionReachesExtensionsAtOnce: a project skill joins the
// session's skills at the very next call after workspace.trust.set
// trusts the workspace, and leaves it at the very next call after the
// trust is withdrawn. The workspace snapshot read under the old
// decision was kept for snapshotTTL (3 s) before: the session went on
// seeing (and session.context on reporting, source "project") the
// project's skills of an untrusted workspace, which made
// TestContextCachedEqualsFresh flaky.
func TestTrustDecisionReachesExtensionsAtOnce(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		".claude/skills/deploy/SKILL.md": "---\ndescription: Deploy the service.\n---\nDEPLOY-BODY\n",
	}, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	has := func() (bool, string) {
		s, ok := skillMap(t, e, sid)["deploy"]
		return ok, s.Scope
	}
	// Read under each decision, then change it: no wait in between.
	for i, trusted := range []bool{true, false, true, false} {
		if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, trusted); err != nil {
			t.Fatal(err)
		}
		ok, scope := has()
		if ok != trusted || (ok && scope != "project") {
			t.Fatalf("step %d: trusted %t: project skill listed %t (scope %q)", i, trusted, ok, scope)
		}
	}
}
