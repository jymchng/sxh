package app

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/modelpick"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /model, /effort, Alt+P and the ultrathink keyword (CMD-06, CMD-07,
// HEAD-14). Data: model.list (BE-C); switching: session.configure
// {provider, model, effort}, which applies from the next model call.
//
// /model outcomes are kept in the conversation as Claude Code 2.1.336
// keeps them (docs/cc-parity/local-command-records.md): "Set model to X
// for this session only" as a user record, "Kept model as X" (the picker
// dismissed or left unchanged) and a refused switch as system records.

// modelList is the model.list result (BE-C dto.ModelListResult).
type modelList struct {
	Default struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
	} `json:"default"`
	Models       []state.ModelInfo `json:"models"`
	EffortLevels []string          `json:"effort_levels"`
	Providers    []struct {
		Name string `json:"name"`
	} `json:"providers"`
	Session *struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
		Effort   string `json:"effort"`
	} `json:"session"`
}

func init() {
	commands.Register(&commands.Command{
		Name: "model", ArgHint: "[provider/]model [effort]",
		Description: "Switch the model for this session (applies from the next turn)",
		Gate:        string(daemonlink.GateModelSwitch),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if strings.TrimSpace(args) == "" {
				feature[modelPickState](m, "modelpick").fromCommand = true
				return m.openModelPicker()
			}
			return m.switchModelArgs(args)
		},
	})
	commands.Register(&commands.Command{
		Name: "effort", ArgHint: "[level|auto]",
		Description: "Set how hard the model thinks in this session",
		Gate:        string(daemonlink.GateSessionConfigure),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			args = strings.ToLower(strings.TrimSpace(args))
			if args == "" {
				return m.openEffort()
			}
			if args == "auto" || args == "default" {
				args = ""
			}
			return m.configure(map[string]any{"effort": args}, effortDone(args))
		},
	})
	RegisterActionHandler(keymap.AppModelPicker, func(m *Model, _ string) tea.Cmd {
		if !m.gate(string(daemonlink.GateModelSwitch)) {
			return m.unavailable("switching models", string(daemonlink.GateModelSwitch))
		}
		if m.dlg.Top() != nil && m.dlg.Top().Modal() {
			return nil
		}
		feature[modelPickState](m, "modelpick").fromCommand = false
		return m.openModelPicker()
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(modelpick.Chosen); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd { return m.applyModelChoice(msg.(modelpick.Chosen)) }
	})
	// Esc (or Enter on the model in use) closes the picker with "Kept model
	// as X": a system record.
	closeRecorders[modelpick.ID] = func(m *Model, toast string) tea.Cmd {
		if toast == "" || !feature[modelPickState](m, "modelpick").fromCommand {
			if toast != "" {
				m.toast(toast, 4*time.Second)
			}
			return nil
		}
		text := toast
		if name, ok := strings.CutPrefix(toast, "Kept model as "); ok {
			text = "Kept model as `" + name + "`"
		}
		return m.record("model", "", text, recSystem, toastFallback(toast, 4*time.Second))
	}
	// The catalogue feeds the footer's ctx N% (context window per model).
	RegisterAttachHook(func(m *Model) tea.Cmd {
		if !m.gate(string(daemonlink.GateModelSwitch)) {
			return nil
		}
		return m.loadModels(nil)
	})
	RegisterSubmitOptionsHook(ultrathink)
	// The keyword is drawn as a rainbow in the composer only while it
	// will apply (a prompt, and ultrathinkApplies), as in Claude Code.
	RegisterSetupHook(func(m *Model) tea.Cmd {
		m.comp.AddMarker(func(buf []rune) []composer.Mark {
			if len(buf) == 0 || buf[0] == '/' || buf[0] == '!' || !m.ultrathinkApplies() {
				return nil
			}
			return ultrathinkMarks(buf)
		})
		return nil
	})
}

// modelPickState says whether the open model picker came from /model
// (its outcome is recorded) or from Alt+P (a toast, as before).
type modelPickState struct{ fromCommand bool }

// rainbow is the per-letter colour cycle of the ultrathink highlight.
var rainbow = []theme.Token{theme.Error, theme.Accent, theme.Warning, theme.Success, theme.ModePlan, theme.ModeAcceptEdits}

// ultrathinkMarks colours each letter of every "ultrathink" word (the
// same word rule as ultrathinkRe).
func ultrathinkMarks(buf []rune) []composer.Mark {
	const kw = "ultrathink"
	n := len(kw)
	word := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	var out []composer.Mark
	for i := 0; i+n <= len(buf); i++ {
		if !strings.EqualFold(string(buf[i:i+n]), kw) || (i > 0 && word(buf[i-1])) || (i+n < len(buf) && word(buf[i+n])) {
			continue
		}
		for j := 0; j < n; j++ {
			out = append(out, composer.Mark{Start: i + j, End: i + j + 1, Tok: rainbow[j%len(rainbow)]})
		}
		i += n - 1
	}
	return out
}

// loadModels fetches model.list for the session, stores the catalogue and
// runs then with the result.
func (m *Model) loadModels(then func(m *Model, l modelList) tea.Cmd) tea.Cmd {
	return call(m, "model.list", map[string]any{"session_id": m.sid()}, func(m *Model, l modelList, err error) tea.Cmd {
		if err != nil {
			if then != nil {
				return m.failed("model.list", err)
			}
			return nil
		}
		p, mod := l.Default.Provider, l.Default.Model
		if l.Session != nil && l.Session.Model != "" {
			p, mod = l.Session.Provider, l.Session.Model
		}
		state.SetModelCatalog(m.s, l.Models, p, mod)
		if then != nil {
			return then(m, l)
		}
		return nil
	})
}

func (m *Model) openModelPicker() tea.Cmd {
	return m.loadModels(func(m *Model, l modelList) tea.Cmd {
		provider, model := state.EffectiveModel(m.s)
		effort := state.Effort(m.s)
		if l.Session != nil {
			if l.Session.Model != "" {
				provider, model = l.Session.Provider, l.Session.Model
			}
			effort = l.Session.Effort
		}
		return m.Push(modelpick.New(l.Models, provider, model, effort, l.EffortLevels))
	})
}

func (m *Model) openEffort() tea.Cmd {
	current := state.Effort(m.s)
	open := func(m *Model, levels []string, model string) tea.Cmd {
		if len(levels) == 0 {
			m.toast("sxh-daemon reports no effort levels for this model", 4*time.Second)
			return nil
		}
		return m.Push(modelpick.NewEffort(levels, current, model))
	}
	if m.gate(string(daemonlink.GateModelSwitch)) {
		return m.loadModels(func(m *Model, l modelList) tea.Cmd {
			p, name := state.EffectiveModel(m.s)
			if l.Session != nil {
				current = l.Session.Effort
			}
			if info, ok := state.FindModel(l.Models, p, name); ok {
				if !info.SupportsEffort {
					m.toast(name+" does not support effort levels", 4*time.Second)
					return nil
				}
				if len(info.EffortLevels) > 0 {
					return open(m, info.EffortLevels, name)
				}
			}
			return open(m, l.EffortLevels, name)
		})
	}
	// Older daemons list their effort levels in runtime.capabilities.
	return call(m, "runtime.capabilities", nil, func(m *Model, c struct {
		EffortLevels []string `json:"effort_levels"`
	}, err error) tea.Cmd {
		if err != nil {
			return m.failed("runtime.capabilities", err)
		}
		_, name := state.EffectiveModel(m.s)
		return open(m, c.EffortLevels, name)
	})
}

// switchModelArgs handles `/model [provider/]model [effort]`.
// A `provider/` prefix is split off only when model.list names that
// provider (model ids such as "openai/gpt-oss" may contain a slash).
func (m *Model) switchModelArgs(args string) tea.Cmd {
	return m.loadModels(func(m *Model, l modelList) tea.Cmd {
		return m.switchModel(args, l)
	})
}

// isProvider reports whether model.list names provider p.
func (l modelList) isProvider(p string) bool {
	for _, x := range l.Providers {
		if x.Name == p {
			return true
		}
	}
	for _, x := range l.Models {
		if x.Provider == p {
			return true
		}
	}
	return false
}

func (m *Model) switchModel(args string, l modelList) tea.Cmd {
	f := strings.Fields(args)
	changes := map[string]any{}
	name := f[0]
	if p, mod, ok := strings.Cut(name, "/"); ok && mod != "" && l.isProvider(p) {
		changes["provider"] = p
		name = mod
	}
	changes["model"] = name
	if len(f) > 1 {
		e := strings.ToLower(f[1])
		if e == "auto" || e == "default" {
			e = ""
		}
		changes["effort"] = e
	}
	text := "Set model to `" + name + "`"
	if e, ok := changes["effort"].(string); ok {
		text += " with " + effortWord(e) + " effort"
	}
	return m.configureThen(changes, func(m *Model) tea.Cmd {
		return m.record("model", args, text+" for this session only", recUser, toastFallback(strings.ReplaceAll(text, "`", "")+" · applies from the next turn", 5*time.Second))
	}, func(m *Model, err error) tea.Cmd {
		return m.record("model", args, configureRefusal(err), recSystem, func(m *Model) tea.Cmd { return m.failed("session.configure", err) })
	})
}

// configureRefusal is the daemon's reason for refusing a switch.
func configureRefusal(err error) string { return errText(err) }

func (m *Model) applyModelChoice(c modelpick.Chosen) tea.Cmd {
	changes := map[string]any{}
	if c.ModelChanged {
		changes["provider"] = c.Provider
		changes["model"] = c.Model
	}
	if c.EffortChanged {
		changes["effort"] = c.Effort
	}
	if !c.ModelChanged || !feature[modelPickState](m, "modelpick").fromCommand {
		return m.configure(changes, func(m *Model) {
			switch {
			case c.ModelChanged && c.EffortChanged:
				m.toast("Set model to "+c.Model+" with "+effortWord(c.Effort)+" effort · applies from the next turn", 5*time.Second)
			case c.ModelChanged:
				m.toast("Set model to "+c.Model+" · applies from the next turn", 5*time.Second)
			default:
				effortDone(c.Effort)(m)
			}
		})
	}
	text := "Set model to `" + c.Model + "`"
	if c.EffortChanged {
		text += " with " + effortWord(c.Effort) + " effort"
	}
	return m.configureThen(changes, func(m *Model) tea.Cmd {
		return m.record("model", "", text+" for this session only", recUser, toastFallback(strings.ReplaceAll(text, "`", "")+" · applies from the next turn", 5*time.Second))
	}, func(m *Model, err error) tea.Cmd {
		return m.record("model", "", configureRefusal(err), recSystem, func(m *Model) tea.Cmd { return m.failed("session.configure", err) })
	})
}

func effortWord(e string) string { return strings.ToLower(modelpick.EffortLabel(e)) }

func effortDone(e string) func(m *Model) {
	return func(m *Model) {
		m.toast("Set effort to "+effortWord(e)+" · applies from the next turn", 5*time.Second)
	}
}

// configure sends session.configure; the mirror follows from the
// session.config_changed event.
func (m *Model) configure(changes map[string]any, done func(m *Model)) tea.Cmd {
	return m.configureThen(changes, func(m *Model) tea.Cmd {
		if done != nil {
			done(m)
		}
		return nil
	}, func(m *Model, err error) tea.Cmd { return m.failed("session.configure", err) })
}

// configureThen sends session.configure and runs done or fail with the
// outcome.
func (m *Model) configureThen(changes map[string]any, done func(m *Model) tea.Cmd, fail func(m *Model, err error) tea.Cmd) tea.Cmd {
	if len(changes) == 0 {
		return nil
	}
	if !m.gate(string(daemonlink.GateSessionConfigure)) {
		return m.unavailable("changing the session configuration", string(daemonlink.GateSessionConfigure))
	}
	link, ctx, sid := m.o.Link, m.ctx, m.sid()
	return func() tea.Msg {
		_, err := link.Configure(ctx, sid, changes)
		return later(func(m *Model) tea.Cmd {
			if err != nil {
				return fail(m, err)
			}
			return done(m)
		})
	}
}

// ultrathinkRe matches the keyword as a word, case-insensitively.
var ultrathinkRe = regexp.MustCompile(`(?i)(^|[^\pL\pN_])ultrathink($|[^\pL\pN_])`)

// ultrathinkEffort is the per-turn effort the keyword asks for (Claude
// Code: "typing ultrathink runs the turn at xhigh effort").
const ultrathinkEffort = "xhigh"

// ultrathink maps the keyword to turn.submit{effort: "xhigh"} for this
// turn only (HEAD-14), when ultrathinkApplies.
func ultrathink(m *Model, text string, o *daemonlink.SubmitOptions) {
	if o.Effort != "" || !ultrathinkRe.MatchString(text) || !m.ultrathinkApplies() {
		return
	}
	o.Effort = ultrathinkEffort
	m.toast("ultrathink · xhigh effort for this turn", 3*time.Second)
}

// ultrathinkApplies reports whether the keyword changes the next turn:
// sxh-daemon takes a per-turn effort (GateTurnEffort), the session is not
// already at xhigh or max (the turn then stays as it is), and the
// session's model is not known to lack xhigh (model.list: no effort
// support, or a level list without xhigh). A model missing from the
// catalogue is not refused: sxh-daemon validates the level.
func (m *Model) ultrathinkApplies() bool {
	if !m.gate(string(daemonlink.GateTurnEffort)) {
		return false
	}
	switch state.Effort(m.s) {
	case "xhigh", "max":
		return false
	}
	p, name := state.EffectiveModel(m.s)
	if info, ok := state.FindModel(state.ModelCatalog(m.s), p, name); ok {
		if !info.SupportsEffort {
			return false
		}
		if len(info.EffortLevels) > 0 && !slices.Contains(info.EffortLevels, ultrathinkEffort) {
			return false
		}
	}
	return true
}
