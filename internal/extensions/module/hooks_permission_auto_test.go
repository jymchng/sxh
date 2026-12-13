package extmodule

import (
	"testing"

	"github.com/sxh-io/sxh/internal/hooks"
)

// OWN-027, S346-16: in auto mode the allow of a PermissionRequest hook
// that a skill, a command or an agent declares is ignored, with Claude
// Code 2.1.346's warning; hooks of the settings and of plugins still
// approve, and outside auto mode every allow answers.
func TestPermissionRequestAllowInAutoMode(t *testing.T) {
	allow := func(h hooks.Hook) hooks.Outcome { return hooks.Outcome{Hook: h, Decision: "allow"} }
	skill := hooks.Hook{Skill: "deploy"}
	command := hooks.Hook{Scope: "session"}
	settings := hooks.Hook{}
	plugin := hooks.Hook{Plugin: "guard"}
	for _, h := range []hooks.Hook{skill, command} {
		res := hooks.Result{Outcomes: []hooks.Outcome{allow(h)}}
		if a := permissionAnswerOf(res, true); a.decided || !a.allowIgnored {
			t.Errorf("auto, frontmatter hook %+v: %+v, want the allow ignored", h, a)
		}
		if a := permissionAnswerOf(res, false); !a.decided || !a.approved || a.allowIgnored {
			t.Errorf("default mode, frontmatter hook %+v: %+v, want approved", h, a)
		}
	}
	for _, h := range []hooks.Hook{settings, plugin} {
		if a := permissionAnswerOf(hooks.Result{Outcomes: []hooks.Outcome{allow(h)}}, true); !a.decided || !a.approved || a.allowIgnored {
			t.Errorf("auto, hook %+v: %+v, want approved", h, a)
		}
	}
	// A settings hook beside an ignored one still approves; the warning
	// is still due.
	if a := permissionAnswerOf(hooks.Result{Outcomes: []hooks.Outcome{allow(skill), allow(settings)}}, true); !a.approved || !a.allowIgnored {
		t.Errorf("mixed: %+v", a)
	}
	// A frontmatter hook's deny still denies in auto mode.
	if a := permissionAnswerOf(hooks.Result{Outcomes: []hooks.Outcome{{Hook: skill, Decision: "deny", JSON: true, Message: "no"}}}, true); !a.decided || a.approved {
		t.Errorf("deny: %+v", a)
	}
	if HookAllowIgnoredText != "Auto mode ignored an approval from a skill's, command's, agent's, or plugin's hook. A hook in settings can still answer most prompts." {
		t.Errorf("text: %q", HookAllowIgnoredText)
	}
}
