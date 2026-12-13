package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The launch prompt hint (Claude Code 2.1.337's launchWarning, knowledge
// 01:105): while a prompt the launch put in the prompt box waits there,
// a warning row says where it came from: "Prompt from an external link"
// for a deep link, "Pre-filled prompt" for --prefill, then, dimmed, " ·
// review before pressing Enter"; past LaunchPromptLong characters the
// count is shown ("(1,234 chars)") and the advice is " · scroll to review
// it all before pressing Enter". It goes when the prompt box is emptied
// (the prompt was sent or cleared), as in Claude Code.

// LaunchPromptLong is Claude Code's length past which the hint asks to
// scroll.
const LaunchPromptLong = 1000

// LaunchPromptFromLink marks the launch's prefilled prompt as supplied
// by a deep link (cmd/sxh sets it before the model is made).
var LaunchPromptFromLink bool

type launchHint struct {
	armed bool
	link  bool
	n     int
}

func launchHintOf(m *Model) *launchHint { return feature[launchHint](m, "launch.hint") }

func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		if m.o.Prefill != "" && m.o.Role.CanSubmit() && !m.o.PrintMode {
			*launchHintOf(m) = launchHint{armed: true, link: LaunchPromptFromLink, n: len([]rune(m.o.Prefill))}
		}
		return nil
	})
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		if st := launchHintOf(m); st.armed && m.comp.Value() == "" {
			st.armed = false
		}
		return nil
	})
	RegisterLiveRows(func(m *Model, w int) []string {
		st := launchHintOf(m)
		if !st.armed {
			return nil
		}
		head, tail := LaunchPromptHint(st.link, st.n)
		return []string{"  " + m.th.Render(theme.Warning, head) + m.th.Render(theme.Subtle, tail)}
	})
}

// LaunchPromptHint is the hint's two parts: the warning and the dimmed
// advice.
func LaunchPromptHint(link bool, n int) (head, tail string) {
	head = "Pre-filled prompt"
	if link {
		head = "Prompt from an external link"
	}
	if n > LaunchPromptLong {
		return head + " (" + groupThousands(int64(n)) + " chars)", " · scroll to review it all before pressing Enter"
	}
	return head, " · review before pressing Enter"
}
