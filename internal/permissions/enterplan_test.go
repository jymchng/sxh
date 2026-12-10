package permissions

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// EnterPlanMode asks the user in every mode but plan mode, whatever
// the allow rules; dontAsk denies, a deny rule blocks, and the approval
// offers only "Yes" (TOOL-37).
func TestEnterPlanModeAlwaysAsks(t *testing.T) {
	allowAll := shipped()
	allowAll.Settings = []PolicyRule{{ID: "s:0", Source: SourceSettings, ToolPattern: "EnterPlanMode", Effect: Allow}}
	for _, mode := range []Mode{ModeDefault, ModeAcceptEdits, ModeBypass} {
		q := Query{Tool: EnterPlanModeTool, Mode: mode}
		if v := Evaluate(q, allowAll); v.Effect != Ask || v.Reason != EnterPlanModePrompt {
			t.Fatalf("%s: %+v", mode, v)
		}
		if g := GrantOptions(q); len(g) != 1 || g[0].Scope != ScopeOnce {
			t.Fatalf("%s grant options: %+v", mode, g)
		}
	}
	if v := Evaluate(Query{Tool: EnterPlanModeTool, Mode: ModeDontAsk}, shipped()); v.Effect != Deny {
		t.Fatalf("dontAsk: %+v", v)
	}
	if v := Evaluate(Query{Tool: EnterPlanModeTool, Mode: ModePlan}, shipped()); v.Effect != Allow {
		t.Fatalf("plan: %+v", v)
	}
	deny := shipped()
	deny.Settings = []PolicyRule{{ID: "s:1", Source: SourceSettings, ToolPattern: "EnterPlanMode", Effect: Deny}}
	if v := Evaluate(Query{Tool: EnterPlanModeTool, Mode: ModeDefault}, deny); v.Effect != Deny {
		t.Fatalf("deny rule: %+v", v)
	}
	if got := TitleFor(Query{Tool: EnterPlanModeTool}); got != "Enter plan mode" {
		t.Fatalf("title %q", got)
	}
}

// T6: EnterWorktree's trust question asks in every mode, whatever the
// rules or a hook's allow; dontAsk refuses; only "Yes" is offered.
func TestWorktreeTrustAlwaysAsks(t *testing.T) {
	allowAll := shipped()
	allowAll.Settings = []PolicyRule{{ID: "s:0", Source: SourceSettings, ToolPattern: WorktreeTrustTool, Effect: Allow}}
	for _, mode := range []Mode{ModeDefault, ModeAcceptEdits, ModeBypass, ModeAuto, ModePlan} {
		q := Query{Tool: WorktreeTrustTool, Mode: mode, Resource: "/r"}
		v := Evaluate(q, allowAll)
		if v.Effect != Ask || v.Classify || v.Reason != WorktreeTrustTitle {
			t.Fatalf("%s: %+v", mode, v)
		}
		if v = applyHookDecision(&tools.HookDecision{Decision: "allow"}, q, v); v.Effect != Ask {
			t.Fatalf("%s: a hook's allow answered it", mode)
		}
		if g := GrantOptions(q); len(g) != 1 || g[0].Scope != ScopeOnce {
			t.Fatalf("%s grant options: %+v", mode, g)
		}
	}
	if v := Evaluate(Query{Tool: WorktreeTrustTool, Mode: ModeDontAsk}, shipped()); v.Effect != Deny {
		t.Fatalf("dontAsk: %+v", v)
	}
}
