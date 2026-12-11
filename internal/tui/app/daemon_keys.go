package app

import (
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
)

// The offer to update sxh-daemon's API keys (AUTH-06, owner decision
// 2026-12-10). sxh-daemon keeps the environment it was started with, so
// a key exported in this terminal afterwards does not reach it. Once per
// launch of an interactive session, the TUI compares this terminal's
// provider key variables (the ones runtime.keys names) with the
// daemon's by salted hash; when the daemon lacks one or holds another
// value it asks, in Claude Code's dialog style, whether to restart the
// daemon with this terminal's keys. The values are sent only after Yes,
// over the control socket (runtime.restart env). -p never asks: the
// question needs a person.

type daemonKeysUI struct{ done bool }

// restartResult is the part of runtime.restart's result the toast uses.
type restartResult struct {
	CarriedEnv []string `json:"carried_env"`
}

// insideSessionEnv reports whether this terminal is a session's shell
// (SXH_SESSION_ID, SXHCODE, CLAUDECODE): its environment is the
// session's, which a project's settings may fill, so its keys are never
// offered to the daemon (security review 2026-12-11; sxh-daemon refuses
// them from a session's processes as well).
func insideSessionEnv() bool {
	get := func(k string) string { v, _ := keyLookupEnv(k); return v }
	return get("SXH_SESSION_ID") != "" || get("SXHCODE") == "1" || get("CLAUDECODE") == "1"
}

// keyLookupEnv is os.LookupEnv (tests).
var keyLookupEnv = os.LookupEnv

func init() {
	RegisterAttachHook(func(m *Model) tea.Cmd { return m.daemonKeysCheck() })
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(dialogs.DaemonKeysMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.daemonKeysAnswered(msg.(dialogs.DaemonKeysMsg)) }
		}
		return nil
	})
}

// daemonKeysCheck asks the daemon, once per launch, which credential
// variables it names, then compares this terminal's.
func (m *Model) daemonKeysCheck() tea.Cmd {
	st := feature[daemonKeysUI](m, "daemon_keys")
	if st.done || !m.o.Caps.HasMethod("runtime.keys") || !m.o.Role.CanSubmit() || insideSessionEnv() {
		return nil
	}
	st.done = true
	return call(m, "runtime.keys", map[string]any{}, func(m *Model, names daemonlink.KeyStatus, err error) tea.Cmd {
		if err != nil {
			return nil
		}
		mine := daemonlink.CallerKeyEnv(names, keyLookupEnv)
		if len(mine) == 0 {
			return nil
		}
		return call(m, "runtime.keys", daemonlink.KeysParams(mine), func(m *Model, cmp daemonlink.KeyStatus, err error) tea.Cmd {
			if err != nil {
				return nil
			}
			if differ := daemonlink.KeyEnvDiffers(cmp); len(differ) > 0 {
				return m.Push(dialogs.NewDaemonKeysOffer(differ))
			}
			return nil
		})
	})
}

// daemonKeysAnswered restarts the daemon with this terminal's provider
// key variables after Yes.
func (m *Model) daemonKeysAnswered(a dialogs.DaemonKeysMsg) tea.Cmd {
	if !a.Yes {
		return nil
	}
	return call(m, "runtime.keys", map[string]any{}, func(m *Model, names daemonlink.KeyStatus, err error) tea.Cmd {
		if err != nil {
			return m.failed("Restarting sxh-daemon", err)
		}
		env := daemonlink.CallerKeyEnv(names, keyLookupEnv)
		return call(m, "runtime.restart", map[string]any{"env": env}, func(m *Model, res restartResult, err error) tea.Cmd {
			if err != nil {
				return m.failed("Restarting sxh-daemon", err)
			}
			m.toast("Restarting sxh-daemon with this terminal's keys ("+strings.Join(res.CarriedEnv, ", ")+")…", 8*time.Second)
			return nil
		})
	})
}
