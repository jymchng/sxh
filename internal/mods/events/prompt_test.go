package events

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/ccprompt"
)

// MOD-131: the section ids of sxh's main prompts are Claude Code's
// (live, 2.1.341, 2026-12-10, a prompt.compose hook listing them).
func TestSplitSectionsClaudeCodeIDs(t *testing.T) {
	const tokens = "<total_tokens>15000000 tokens left</total_tokens>"
	lean := "lean_body pronouns action_caution user_privacy session_guidance memory env_info_simple context_management act_dont_rederive"
	rnd := "lean_body pronouns action_caution user_privacy llm_rnd_capabilities session_guidance memory env_info_simple context_management act_dont_rederive"
	cases := []struct {
		model  string
		legacy bool
		extra  string
		want   string
	}{
		{"claude-opus-5-5", false, "", lean + " original_games"},
		{"claude-sonnet-5-5", false, "", lean},
		// Claude Code 2.1.354 (a prompt.compose mod, 2026-12-22).
		{"claude-opus-5-6", false, "", rnd},
		{"claude-sonnet-5-6", false, "", rnd + " original_works legitimate_work"},
		{"claude-haiku-5-5", false, tokens, lean + " heron_brook total_tokens"},
		{"claude-opus-5", false, tokens, lean + " delivering_work_max overcorrection opus5_reduced_delegation total_tokens"},
		{"claude-fable-5-2", false, "", "lean_body pronouns action_caution user_privacy fable_identity llm_rnd_capabilities session_guidance memory env_info_simple context_management act_dont_rederive original_games finishing_work notes_and_feedback"},
		{"claude-sonnet-4-5", true, tokens, "intro system doing_tasks actions tools tone communication pronouns user_privacy session_guidance memory env_info_simple context_management act_dont_rederive total_tokens"},
	}
	for _, c := range cases {
		m := ccprompt.Main{Interactive: true, Skills: true, Model: c.model, Legacy: c.legacy, Memory: "# Memory\n\nYou have a memory.\n"}
		if c.legacy {
			m.Memory = "# auto memory\n\nYou have a persistent memory.\n\n"
		}
		static, session := ccprompt.MainPrompt(m)
		sys := ccprompt.Identity(true) + "\n" + static + "\n\n" + session
		if c.extra != "" {
			sys += "\n\n" + c.extra
		}
		prefix, secs := SplitSections(sys)
		var ids []string
		for _, s := range secs {
			ids = append(ids, s.ID)
		}
		if got := strings.Join(ids, " "); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.model, got, c.want)
		}
		if prefix != ccprompt.Identity(true) || JoinSections(prefix, secs) != sys {
			t.Errorf("%s: the sections do not add up to the prompt", c.model)
		}
		if secs[0].Scope != "shared" || secs[len(secs)-1].Scope != "session" || !strings.HasPrefix(secs[0].Text, "\n") {
			t.Errorf("%s: scopes or lean body: %+v", c.model, secs[0])
		}
	}
}
