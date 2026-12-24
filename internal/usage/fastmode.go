package usage

import (
	"context"
	"encoding/json"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"regexp"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/server"
)

// Fast mode as Claude Code 2.1.337's /fast (bundle uzo, czo, A6s):
// session.fast_mode turns it on, off or over, switching an anthropic
// session whose model has no fast output to providers.FastModeModel, and
// answers with Claude Code's message. The client adds " (this session
// only)" when it does not save the choice (settings fastMode).

// fastModeIcon is Claude Code's fast mode mark (t2e).
const fastModeIcon = "↯"

// FastModeResult is the session.fast_mode result.
type FastModeResult struct {
	Enabled bool `json:"enabled"`
	// Changed is false when the call was refused (Text says why).
	Changed       bool   `json:"changed"`
	Provider      string `json:"provider,omitempty"`
	Model         string `json:"model,omitempty"`
	ModelSwitched bool   `json:"model_switched,omitempty"`
	Text          string `json:"text"`
}

// rewriteFastMode switches the model with fast_mode "true" when the
// session's model has no fast output (Claude Code's czo: mainLoopModel
// set to the fast model).
func (m *Module) rewriteFastMode(ctx context.Context, sess *session.Session, changes map[string]string) {
	if sess == nil {
		return
	}
	mode, set := changes[application.ConfigFastMode]
	_, newModel := changes[application.ConfigModel]
	if _, ok := changes[application.ConfigProvider]; ok || newModel {
		// Another model: Fable 5.2 is not fast until /fast is given on
		// it ("Fast mode OFF (/fast turns it on)").
		if sess.Config[application.ConfigFastModeModel] != "" {
			changes[application.ConfigFastModeModel] = ""
		}
		return
	}
	if !set {
		return
	}
	p, model := m.app.ModelSelection(sess)
	if mode == "false" {
		// The session started on fast mode's model instead of the
		// default one: it stays there (Claude Code 2.1.354).
		if sess.Config[application.ConfigModel] == "" && m.app.FastModeStartsOn(sess) {
			changes[application.ConfigProvider], changes[application.ConfigModel] = p, model
		}
		changes[application.ConfigFastModeModel] = ""
		return
	}
	if mode != "true" {
		return
	}
	id := m.app.CanonicalModel(ctx, p, model)
	spec, ok := m.catalog.Spec(p)
	if !ok || providers.FastModeSupported(spec.Type, id) {
		changes[application.ConfigFastModeModel] = id
		return
	}
	changes[application.ConfigProvider], changes[application.ConfigModel] = p, providers.FastModeModel
	changes[application.ConfigFastModeModel] = providers.FastModeModel
}

// fastModelAllowed reports whether the settings allow fast mode's model
// for a session on provider p and model: the session's own when it has
// fast output, else the model /fast switches to. The default model is
// not exempt here (Claude Code's YW, model_not_allowed).
func (m *Module) fastModelAllowed(ctx context.Context, sess *session.Session, p, model string) bool {
	spec, ok := m.catalog.Spec(p)
	if !ok {
		return true
	}
	id := m.app.CanonicalModel(ctx, p, model)
	if spec.Type == "anthropic" && m.app.AllowedModel(sess, p, providers.FastModeModel, providers.FastModeModel) != "" {
		return true
	}
	return providers.FastModeSupported(spec.Type, id) && m.app.AllowedModel(sess, p, id, id) != "" ||
		spec.Type != "anthropic"
}

// displayName is a model's catalog display name, else Claude Code's name
// of it ("Opus 5.5"), else its id.
func (m *Module) displayName(ctx context.Context, provider, model string) string {
	if info, _, _ := m.catalog.Resolve(ctx, provider, model); info.Display != "" {
		return info.Display
	}
	return ccprompt.ModelName(model)
}

// fastPrice is Claude Code's A6s, mapped per provider type. With
// Anthropic's own API (its "firstParty", an anthropic provider here)
// Claude Code names the fast price of the model, "$8/$40 per Mtok"
// (2.1.354, live with an API key; 2.1.337 Nur of $Ri); "2x <model>
// standard price" is its text for the other platforms of Anthropic's
// models, which sxh does not have.
func (m *Module) fastPrice(ctx context.Context, provider, model string) string {
	spec, _ := m.catalog.Spec(provider)
	switch spec.Type {
	case "anthropic":
		in, out := fastRates(m.app.CanonicalModel(ctx, provider, model))
		return usd(in) + "/" + usd(out) + " per Mtok"
	case "openai":
		return "priority service tier"
	}
	return "faster output"
}

// FastMode applies /fast [on|off] ("" toggles) to a session.
func (m *Module) FastMode(ctx context.Context, sessionID, arg, by string) (*FastModeResult, error) {
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	p0, m0 := m.app.ModelSelection(sess)
	// A model at standard speed is not in fast mode, whatever the
	// setting says: /fast then turns it on.
	on := m.app.FastModeActive(ctx, sess, p0, m.app.CanonicalModel(ctx, p0, m0))
	refuse := func(text string) (*FastModeResult, error) {
		return &FastModeResult{Enabled: on, Text: text}, nil
	}
	if application.FastModeDisabled() {
		return refuse("Fast mode is not available")
	}
	var enable bool
	switch arg {
	case "on":
		enable = true
	case "off":
		enable = false
	case "":
		enable = !on
	default:
		return refuse(`Unknown argument "` + arg + `". Use: /fast [on|off]`)
	}
	if enable && m.app.FastModeNeedsOptIn(ctx, sess) {
		return refuse("Fast mode unavailable: Fast mode is not available in the Agent SDK")
	}
	if enable && !m.fastModelAllowed(ctx, sess, p0, m0) {
		name, _, _ := m.fastTarget(ctx, p0, m0)
		return refuse("Fast mode unavailable: " + name + " is not in your organization's allowed models")
	}
	value := "false"
	if enable {
		value = "true"
	}
	sess, err = m.app.SessionConfigure(ctx, sessionID, map[string]string{application.ConfigFastMode: value}, by)
	if err != nil {
		if enable {
			return refuse("Fast mode unavailable: " + err.Error())
		}
		return nil, err
	}
	p, model := m.app.ModelSelection(sess)
	res := &FastModeResult{Enabled: enable, Changed: true, Provider: p, Model: model, ModelSwitched: p != p0 || model != m0}
	if !enable {
		res.Text = "Fast mode OFF"
		return res, nil
	}
	res.Text = fastModeIcon + " Fast mode ON"
	if res.ModelSwitched {
		res.Text += " · model set to " + m.displayName(ctx, p, model)
	}
	res.Text += " · " + m.fastPrice(ctx, p, model)
	return res, nil
}

func fastModeRoute(s *server.Server, mod func() (*Module, *jsonrpc.Error)) server.RouteSpec {
	return server.RouteSpec{Method: methods.SessionFastMode, Role: controllerRole, Session: server.SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			SessionID string `json:"session_id"`
			Mode      string `json:"mode"`
		}
		if e := server.DecodeParams(params, &p); e != nil {
			return nil, e
		}
		if p.SessionID == "" {
			return nil, jsonrpc.InvalidParams("session_id is required")
		}
		m, e := mod()
		if e != nil {
			return nil, e
		}
		res, err := m.FastMode(ctx, p.SessionID, p.Mode, server.ClientIDFrom(ctx))
		if err != nil {
			return nil, server.MapError(err)
		}
		return res, nil
	}}
}

// fastTarget is the model fast mode uses for a session on provider and
// model (Claude Code's r5t): its display name, else "Opus", and whether
// Claude Code calls it a research preview (Opus 4.8, Opus 5).
func (m *Module) fastTarget(ctx context.Context, provider, model string) (display string, preview bool, price string) {
	spec, _ := m.catalog.Spec(provider)
	target := model
	if !providers.FastModeSupported(spec.Type, m.app.CanonicalModel(ctx, provider, model)) {
		target = providers.FastModeModel
	}
	display = "Opus"
	if info, _, _ := m.catalog.Resolve(ctx, provider, target); info.Display != "" {
		display = info.Display
	} else if cm, ok := ccprompt.LookupClaudeModel(target); ok {
		display = cm.Name // Claude Code: "Toggle fast mode (Opus 5.5)"
	} else if target == model && model != "" {
		display = model
	}
	id := dateSuffix.ReplaceAllString(target, "")
	return display, id == "claude-opus-4-8" || id == "claude-opus-5", m.fastPrice(ctx, provider, target)
}

// fastRates are the fast-mode prices of a model in USD per million
// input and output tokens (Claude Code 2.1.337, bS; a model it does not
// list has the price of the first fast models, its pS).
func fastRates(model string) (in, out float64) {
	switch dateSuffix.ReplaceAllString(strings.TrimSuffix(model, "[1m]"), "") {
	case "claude-fable-5-2", "claude-mythos-5-2":
		return 16, 80
	case "claude-opus-5-5":
		return 8, 40
	case "claude-opus-4-8", "claude-opus-5":
		return 10, 50
	}
	return 30, 150
}

// usd is Claude Code's Ca: "$8", "$0.50".
func usd(v float64) string {
	if v == float64(int64(v)) {
		return "$" + strconv.FormatInt(int64(v), 10)
	}
	return "$" + strconv.FormatFloat(v, 'f', 2, 64)
}

// dateSuffix is a dated model id's date ("-20260101").
var dateSuffix = regexp.MustCompile(`-\d{8}$`)
