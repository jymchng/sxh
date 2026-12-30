package main

// The SDK control protocol's initialize, can_use_tool, hook callbacks
// and SDK MCP servers (headless_sdk.go has the rest).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/codereview"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/version"
	"github.com/sxh-io/sxh/pkg/client"
)

// ---- initialize ----

// initialize applies the host's options (hooks, SDK MCP servers, system
// prompt, structured output, agents) and answers what Claude Code's
// initialize answers (probe1): the commands, agents, output styles,
// models, account and session state.
func (c *sdkCtl) initialize(ctx context.Context, id string, req map[string]any) {
	c.mu.Lock()
	again := c.inited
	c.inited = true
	c.mu.Unlock()
	if !again {
		if msg := c.applyInitialize(ctx, req); msg != "" {
			c.fail(id, msg, "")
			c.releaseSDKMCP(ctx)
			return
		}
	}
	body := c.initializeBody(ctx)
	if parked := manifestsParked(req); len(parked) > 0 && !again {
		body["sdk_mcp_manifests_parked"] = parked
	}
	c.success(id, body)
	c.releaseSDKMCP(ctx)
}

func (c *sdkCtl) applyInitialize(ctx context.Context, req map[string]any) string {
	changes := map[string]any{}
	if sp, ok := req["systemPrompt"].(string); ok {
		changes["system_prompt"] = sp
		changes["system_prompt_replace"] = "true"
	}
	if ap, ok := req["appendSystemPrompt"].(string); ok {
		changes["append_system_prompt"] = ap
	}
	if js, ok := req["jsonSchema"].(map[string]any); ok {
		changes["json_schema"] = string(mustJSON(js))
	}
	if ag, ok := req["agents"].(map[string]any); ok && len(ag) > 0 {
		changes["agents"] = string(mustJSON(ag))
	}
	if len(changes) > 0 {
		if err := c.attach(ctx); err != nil {
			return err.Error()
		}
		if _, err := c.link.Configure(ctx, c.sid, changes); err != nil {
			return err.Error()
		}
	}
	if on, ok := req["proactivity"].(bool); ok && on {
		// The host turns proactivity levels on (Claude Code's `lBl`).
		c.mu.Lock()
		c.levels = true
		c.mu.Unlock()
	}
	if hooks, ok := req["hooks"].(map[string]any); ok && len(hooks) > 0 {
		if err := c.registerHooks(ctx, hooks); err != nil {
			return err.Error()
		}
	}
	var names []string
	if list, ok := req["sdkMcpServers"].([]any); ok {
		for _, x := range list {
			if n, ok := x.(string); ok && n != "" {
				names = append(names, n)
			}
		}
	}
	if len(names) > 0 {
		if err := c.serveSDKMCP(ctx, names); err != nil {
			return err.Error()
		}
	}
	return ""
}

func (c *sdkCtl) initializeBody(ctx context.Context) map[string]any {
	sid := map[string]any{"session_id": c.sid}
	var ml client.ModelList
	listed := c.link.Call(ctx, "model.list", sid, &ml) == nil
	body := map[string]any{"commands": c.ccCommands(ctx, !listed || ccTakesXHigh(ml)), "agents": c.ccAgents(ctx)}
	var styles struct {
		Current string `json:"current"`
		Styles  []struct {
			Name string `json:"name"`
		} `json:"styles"`
	}
	body["output_style"] = "default"
	available := []string{}
	if c.link.Call(ctx, "output_style.list", sid, &styles) == nil {
		if styles.Current != "" {
			body["output_style"] = styles.Current
		}
		for _, s := range styles.Styles {
			available = append(available, s.Name)
		}
	}
	body["available_output_styles"] = available
	models := []any{}
	account := map[string]any{"tokenSource": "none", "apiKeySource": "none", "apiProvider": "firstParty"}
	if listed {
		models = ccModelOptions(ml)
		account["apiKeySource"] = apiKeySource(ml)
		if src := apiKeySource(ml); src == "none" {
			account["apiKeySource"] = "none"
		}
	}
	body["models"] = models
	body["account"] = account
	body["pid"] = os.Getpid()
	body["claude_code_version"] = version.String()
	info := c.sessionInfo(ctx)
	mode := info.Config["permission_mode"]
	if mode == "" {
		mode = "default"
	}
	body["current_permission_mode"] = mode
	// The hook promises of Claude Code 2.1.351's answer (parity
	// scenarios sdk/hookfail and sdk/hookask): the host's hooks are in
	// place, a callback's onFailure is honoured, no hook is kept waiting
	// on an unanswered callback, another hook's ask outranks the host's
	// allow (sxh's hooks merge deny > ask > allow), and a host hook's
	// permissionDisplay words the can_use_tool card, ask rule or not.
	c.mu.Lock()
	hooked := c.hooks != nil
	c.mu.Unlock()
	if hooked {
		body["hooks_applied"] = true
	}
	body["hook_on_failure_supported"] = true
	body["hooks_when_unanswered_kept"] = 0
	body["other_hook_ask_outranks_host"] = true
	if hooked || c.stdio {
		body["host_worded_asks"] = true
		body["host_worded_ask_rules"] = true
	}
	body["analytics_disabled"] = true
	var sb struct {
		Enabled bool `json:"enabled"`
	}
	body["sandbox_enabled"] = c.link.Call(ctx, "sandbox.status", sid, &sb) == nil && sb.Enabled
	id, _ := sid["session_id"].(string)
	fast, why := fastModeState(c.link, id)
	setFastMode(body, fast, why)
	c.mu.Lock()
	busy := c.turn != "" || c.running != nil
	c.mu.Unlock()
	body["session_state"] = "idle"
	if busy {
		body["session_state"] = "running"
	}
	body["capabilities"] = sdkInitCapabilities
	// Claude Code 2.1.351's other answers that hold for sxh (live, the
	// parity scenario sdk): no feedback reports, no Remote Control, the
	// user's output styles folder and the work in flight.
	body["feedback_mode"] = map[string]any{"kind": "disabled"}
	body["remote_control_auto_enable"] = false
	body["remote_control_auto_connect_default"] = false
	body["remote_control_available"] = false
	body["remote_control_auto_on_by_default"] = false
	body["ide_rc_auto_enable_gate"] = false
	body["user_output_styles_dir"] = filepath.Join(sxhConfigDir(), "output-styles")
	body["work_in_flight"] = c.workInFlight(ctx, body["session_state"] != "idle")
	return body
}

// workInFlight is initialize's work_in_flight: the background tasks
// and the session's schedules (the lists a Stop hook's input carries:
// running processes, session cron jobs and wake-ups) and whether the
// session is busy.
func (c *sdkCtl) workInFlight(ctx context.Context, busy bool) map[string]any {
	var procs struct {
		Processes []json.RawMessage `json:"processes"`
	}
	_ = c.link.Call(ctx, "process.list", map[string]any{"session_id": c.sid, "status": "running"}, &procs)
	var sch struct {
		Schedules []struct {
			ID         string `json:"id"`
			Kind       string `json:"kind"`
			Cron       string `json:"cron"`
			IntervalMS int64  `json:"interval_ms"`
			Prompt     string `json:"prompt"`
			Enabled    *bool  `json:"enabled"`
			CreatedBy  string `json:"created_by"`
		} `json:"schedules"`
	}
	_ = c.link.Call(ctx, "schedule.list", map[string]any{"session_id": c.sid}, &sch)
	crons := []any{}
	for _, s := range sch.Schedules {
		if (s.Enabled != nil && !*s.Enabled) || s.CreatedBy == "agent_durable" {
			continue
		}
		spec := s.Cron
		if spec == "" && s.IntervalMS > 0 {
			spec = "@every " + (time.Duration(s.IntervalMS) * time.Millisecond).String()
		}
		crons = append(crons, map[string]any{"id": s.ID, "schedule": spec, "recurring": s.Kind == "recurring", "prompt": s.Prompt})
	}
	c.mu.Lock()
	busy = busy || len(c.queue) > 0
	c.mu.Unlock()
	return map[string]any{"background_tasks": len(procs.Processes), "session_crons": len(crons),
		"session_cron_list": crons, "busy": busy}
}

// ccCommands is initialize's commands: the session's commands and
// skills, then the built-in commands print mode runs, each {name,
// description, argumentHint, aliases?, builtin?}.
// ccHostLineRunsOwn are the built-in commands Claude Code 2.1.351 marks
// hostLineRunsOwn in its initialize answer (parity scenario sdk): a
// host's user line with the command runs it in the CLI, as sxh -p does
// (they are local commands of the daemon, not prompts).
var ccHostLineRunsOwn = map[string]bool{"compact": true, "auto-mode-setup": true, "autocompact": true}

func (c *sdkCtl) ccCommands(ctx context.Context, ultracode bool) []any {
	var cmds struct {
		Commands []struct {
			ccListedCommand
			Description     string   `json:"description"`
			ArgumentHint    string   `json:"argument_hint"`
			Aliases         []string `json:"aliases"`
			MenuDescription string   `json:"menu_description"`
		} `json:"commands"`
	}
	byName := map[string]map[string]any{}
	listed := []ccListedCommand{}
	// no_wait: the host's servers finish their handshake after this
	// answer only (serveSDKMCP), and Claude Code's lists no prompt of a
	// server. Waiting for them held every such start up for 10 s.
	params := map[string]any{"session_id": c.sid, "no_wait": true}
	if c.link.Call(ctx, "commands.list", params, &cmds) == nil {
		for _, x := range cmds.Commands {
			if x.Unlisted {
				continue
			}
			listed = append(listed, x.ccListedCommand)
			e := map[string]any{"name": x.Name, "description": x.Description, "argumentHint": x.ArgumentHint}
			if x.Source == "workflow" && x.Scope == "bundled" {
				// Claude Code marks a bundled workflow's description
				// (parity scenario sdk/control).
				e["description"] = x.Description + " (dynamic workflow)"
				e["descriptionEnding"] = " (dynamic workflow)"
				// 2.1.353 names the source too (parity run sdk/control:
				// commands[deep-research].source).
				e["source"] = "workflow"
			}
			if len(x.Aliases) > 0 {
				e["aliases"] = x.Aliases
			}
			if x.Scope == "bundled" {
				e["builtin"] = true
				if x.Name == codereview.Name {
					// The skill's description with the sentence on the
					// nits filter, as its skill listing has it: Claude
					// Code 2.1.353's initialize lists it so (golden
					// sdk_control, commands[code-review]).
					e["description"] = codereview.ListingDescription(false)
				}
			}
			if x.MenuDescription != "" {
				e["menuDescription"] = x.MenuDescription
			}
			byName[x.Name] = e
		}
	}
	// The order is the init's slash_commands (Claude Code lists the same
	// names in the same order in both).
	slash, _ := ccSlashOrder(listed)
	out := []any{}
	for _, name := range slash {
		e := byName[name]
		if e == nil {
			if !ccFrontBuiltin(name) && !containsString(printCommandNames(name), name) {
				continue
			}
			e = map[string]any{"name": name, "description": "", "argumentHint": "", "builtin": true}
			if cmd, ok := commands.Lookup(name); ok {
				e["description"] = cmd.Description
				e["argumentHint"] = cmd.ArgHint
				if len(cmd.Aliases) > 0 {
					e["aliases"] = cmd.Aliases
				}
			}
		}
		if e["builtin"] == true {
			if t, ok := ccBuiltinTexts[name]; ok {
				if t.description != "" {
					e["description"] = t.description
				}
				if t.argumentHint != nil {
					e["argumentHint"] = *t.argumentHint
				}
				if name == "effort" && !ultracode {
					e["argumentHint"] = "<low|medium|high|xhigh|max|auto>"
				}
			}
			if ccHostLineRunsOwn[name] {
				e["hostLineRunsOwn"] = true
			}
		}
		if md, _ := e["menuDescription"].(string); md != "" && md == e["description"] {
			// Claude Code lists a menu description only where it is not
			// the description (parity scenario sdk: init has none).
			delete(e, "menuDescription")
		}
		out = append(out, e)
	}
	return out
}

// ccText is a built-in command's description and argument hint in
// Claude Code 2.1.351's initialize answer ("" description: sxh's;
// nil hint: sxh's).
type ccText struct {
	description  string
	argumentHint *string
}

func hint(s string) *string { return &s }

// ccBuiltinTexts are the built-in commands whose texts in Claude Code
// 2.1.351's initialize answer differ from the / menu's (parity scenario
// sdk, golden sdk_control). The SDK host shows these; the owner's
// wording substitutions (docs/differences-from-cc.md §9: "Claude" the
// assistant reads "the model", the product reads sxh, /init writes
// AGENTS.md) stay sxh's.
var ccBuiltinTexts = map[string]ccText{
	"goal":              {"Set a goal — keep working until the condition is met", hint("")},
	"usage":             {"Show session cost, plan usage, and what's contributing to your limits", nil},
	"context":           {"Show current context usage", hint("")},
	"auto-mode-setup":   {"Teach auto mode about your environment, plus optional rule tweaks", hint("[--request-id <uuid>] (--wizard posture=… scope=… depth=… --propose | --expect-sha256 <64-hex> --apply-file <path>)")},
	"config":            {"Set a setting by key", hint("key=value")},
	"effort":            {"", hint("<low|medium|high|xhigh|max|auto|ultracode [on|off]>")},
	"fast":              {"Toggle fast mode (Opus 5.5)", nil},
	"focus":             {"", hint("[on|off]")},
	"heapdump":          {"Dump the JS heap to the Desktop; on Linux with no Desktop folder, the home directory", nil},
	"mcp":               {"", hint("[reconnect|enable|disable [<server>|all]]")},
	"model":             {"Set the AI model for sxh", hint("<model>")},
	"__remote-workflow": {"Run the workflow script delivered in this session environment (server-launched sessions only)", nil},
}

// ccAgentTexts are the built-in agents' description and model in Claude
// Code 2.1.351's initialize answer (golden sdk_control): Explore's
// description there is its picker text, not the Agent tool's listing,
// and Explore and Plan name the model "inherit".
var ccAgentTexts = map[string]struct{ description, model string }{
	"Explore": {"Fast read-only search agent for locating code. Use it to find files by pattern (eg. \"src/components/**/*.tsx\"), grep for symbols or keywords (eg. \"API endpoints\"), or answer \"where is X defined / which files reference Y.\" Do NOT use it for code review, design-doc auditing, cross-file consistency checks, or open-ended analysis — it reads excerpts rather than whole files and will miss content past its read window. When calling, specify search breadth: \"quick\" for a single targeted lookup, \"medium\" for moderate exploration, or \"very thorough\" to search across multiple locations and naming conventions.", "inherit"},
	"Plan":    {"", "inherit"},
}

func (c *sdkCtl) ccAgents(ctx context.Context) []any {
	var defs struct {
		Definitions []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Model       string `json:"model"`
			Source      string `json:"source"`
		} `json:"definitions"`
	}
	out := []any{}
	if c.link.Call(ctx, "agent.definitions.list", map[string]any{"session_id": c.sid}, &defs) == nil {
		for _, d := range defs.Definitions {
			e := map[string]any{"name": d.Name, "description": d.Description}
			if t, ok := ccAgentTexts[d.Name]; ok && d.Source == "builtin" {
				if t.description != "" {
					e["description"] = t.description
				}
				if d.Model == "" {
					d.Model = t.model
				}
			}
			if d.Model != "" {
				e["model"] = d.Model
			}
			out = append(out, e)
		}
	}
	return out
}

// ccModelOptions is initialize's models: "default" first, then each
// model the session may use, as Claude Code's /model options {value,
// resolvedModel, displayName, description, supportsEffort,
// supportedEffortLevels}.
func ccModelOptions(ml client.ModelList) []any {
	provider := ml.Default.Provider
	if ml.Session != nil && ml.Session.Provider != "" {
		provider = ml.Session.Provider
	}
	out := []any{}
	opt := func(value, resolved, display, desc string, m *client.Model) map[string]any {
		if m != nil && m.Priced && m.Pricing != nil {
			desc += " · " + ccPrice(m.Pricing.InputPerMTok) + "/" + ccPrice(m.Pricing.OutputPerMTok) + " per Mtok"
		}
		e := map[string]any{"value": value, "resolvedModel": resolved, "displayName": display, "description": desc}
		if m != nil {
			e["supportsEffort"] = m.SupportsEffort
			if len(m.EffortLevels) > 0 {
				e["supportedEffortLevels"] = m.EffortLevels
			}
			e["supportsAdaptiveThinking"] = m.SupportsThinking
		}
		// Claude Code 2.1.351's model flags (parity scenario sdk):
		// fast output on the models that have it, auto mode on every
		// model, thinking that can be turned off on none of its catalog.
		if claudemodel.FastOutput(resolved) {
			e["supportsFastMode"] = true
		}
		e["supportsAutoMode"] = true
		e["supportsThinkingOff"] = !claudemodel.RejectsDisabledThinking(resolved)
		return e
	}
	def := ml.Default.Model
	dm, ok := ml.Find(ml.Default.Provider, def)
	if !ok {
		for _, m := range ml.Models {
			if (m.Model == def || m.Resolved == def) && (m.Provider == provider || m.Provider == ml.Default.Provider) {
				dm, ok = m, true
				break
			}
		}
	}
	if ok {
		out = append(out, opt("default", def, "Default (recommended)", "Use the default model (currently "+fullNameOf(dm)+")", &dm))
	} else if def != "" {
		out = append(out, opt("default", def, "Default (recommended)", "Use the default model (currently "+def+")", nil))
	}
	seen := map[string]bool{}
	for i := range ml.Models {
		m := ml.Models[i]
		if m.Provider != provider || seen[m.Model] {
			continue
		}
		seen[m.Model] = true
		resolved := m.Model
		if m.Resolved != "" {
			resolved = m.Resolved
		}
		desc := m.Description
		if desc == "" {
			desc = displayOf(m)
		}
		out = append(out, opt(m.Model, resolved, displayOf(m), desc, &m))
	}
	if own, family := ccOwnModel(ml, provider); own != nil {
		// Behind the family rows; an older Fable right behind Fable's.
		at := len(out)
		for i, o := range out {
			if family == "fable" && o.(map[string]any)["value"] == family {
				at = i + 1
			}
		}
		out = slices.Insert(out, at, any(own))
	}
	return out
}

// ccSessionModel is the session's model setting and the model it runs;
// both "" when the daemon does not say.
func ccSessionModel(ml client.ModelList) (setting, model string) {
	if ml.Session == nil {
		return "", ""
	}
	setting, model = ml.Session.Configured, ml.Session.Model
	if setting == "" {
		setting = model
	}
	return setting, model
}

// ccTakesXHigh reports whether the session's model takes the xhigh
// effort: only then /effort's hint names ultracode (Claude Code 2.1.358,
// live, 2026-12-30: not for claude-sonnet-4-6, claude-opus-4-6 and the
// 4.5 models).
func ccTakesXHigh(ml client.ModelList) bool {
	_, model := ccSessionModel(ml)
	if model == "" {
		return true
	}
	if _, replaced := claudemodel.LegacyRemap(model); replaced {
		return true
	}
	if m, ok := ml.Find(ml.Session.Provider, model); ok {
		return slices.Contains(m.EffortLevels, "xhigh")
	}
	if !strings.Contains(model, "claude-") {
		return true // a model Claude Code does not know is called as its newest
	}
	return claudemodel.SupportsXHighEffort(model)
}

// ccOwnModel is the entry of the session's own model when no listed row
// stands for it, and the family it belongs to: an older Claude model
// ("Newer version available · select Sonnet for Sonnet 5.6"), opusplan,
// or a custom one (Claude Code 2.1.358, live, 2026-12-30, --model with
// 20 names; parity runs autocompact/turns, refill and refused). Unlike
// the listed rows it leaves out what the model has not: no effort before
// 4.5 and on Sonnet and Haiku 4.5, and neither adaptive thinking nor auto
// mode on the models with a thinking budget.
func ccOwnModel(ml client.ModelList, provider string) (map[string]any, string) {
	setting, model := ccSessionModel(ml)
	if model == "" {
		return nil, ""
	}
	if _, replaced := claudemodel.LegacyRemap(model); replaced {
		return nil, "" // claude-opus-4-1 runs as the latest Opus
	}
	plan := claudemodel.IsOpusPlan(setting)
	if !plan {
		if _, ok := ml.Find(provider, model); ok {
			return nil, ""
		}
		for _, m := range ml.Models {
			if m.Provider == provider && (m.Resolved == model || strings.EqualFold(m.Model, setting)) {
				return nil, ""
			}
		}
	}
	e := map[string]any{"value": model, "resolvedModel": model, "displayName": model, "description": "Custom model"}
	family := ""
	if plan {
		e["value"], e["displayName"], e["description"] = strings.ToLower(strings.TrimSpace(setting)), "Opus Plan Mode", "Use Opus in plan mode, Sonnet otherwise"
	} else if cm, ok := ccprompt.LookupClaudeModel(model); ok {
		e["displayName"], e["description"] = ccprompt.ModelName(model), "Custom model ("+model+")"
		if strings.HasPrefix(claudemodel.Canonical(cm.ID), "claude-3-") {
			// "Claude 3.5 Haiku", where the catalog says "Haiku 3.5".
			if kind, number, ok := strings.Cut(cm.Name, " "); ok {
				e["displayName"] = "Claude " + number + " " + kind
			}
		}
		for _, m := range ml.Models {
			if m.Provider == provider && m.Resolved != "" && slices.Contains(strings.Split(cm.ID, "-"), m.Model) {
				family = m.Model
				e["description"] = "Newer version available · select " + displayOf(m) + " for " + ccprompt.ModelName(m.Resolved)
				if family == "fable" { // named, not called old
					_, what, _ := strings.Cut(m.Description, " · ")
					e["description"] = ccprompt.ModelName(model) + " · " + what
				}
				break
			}
		}
	}
	adaptive := claudemodel.SupportsMaxEffort(model)
	switch {
	case claudemodel.SupportsXHighEffort(model):
		e["supportedEffortLevels"] = []string{"low", "medium", "high", "xhigh", "max"}
	case adaptive:
		e["supportedEffortLevels"] = []string{"low", "medium", "high", "max"}
	case claudemodel.Canonical(model) == "claude-opus-4-5":
		e["supportedEffortLevels"] = []string{"low", "medium", "high"}
	}
	if e["supportedEffortLevels"] != nil {
		e["supportsEffort"] = true
	}
	if adaptive {
		e["supportsAdaptiveThinking"], e["supportsAutoMode"] = true, true
	}
	if claudemodel.FastOutput(model) {
		e["supportsFastMode"] = true
	}
	e["supportsThinkingOff"] = !claudemodel.RejectsDisabledThinking(model)
	return e, family
}

// ccPrice is a price per million tokens as Claude Code writes it in a
// model's description: "$4", "$0.10".
func ccPrice(v float64) string {
	if v == float64(int64(v)) {
		return "$" + strconv.FormatInt(int64(v), 10)
	}
	return "$" + strconv.FormatFloat(v, 'f', 2, 64)
}

// fullNameOf is a model's name with its version ("Opus 5.5"): its
// description's first part, else its display name.
func fullNameOf(m client.Model) string {
	if name, _, ok := strings.Cut(m.Description, " · "); ok && name != "" {
		return name
	}
	return displayOf(m)
}

func displayOf(m client.Model) string {
	if m.Display != "" {
		return m.Display
	}
	return m.Model
}

// ---- can_use_tool ----

// askPending sends each new pending approval of the turn to the host as
// can_use_tool (--permission-prompt-tool stdio) and decides it with the
// host's answer.
func (c *sdkCtl) askPending(ctx context.Context, s *state.Session, turnID string) {
	for _, a := range s.PendingApprovals() {
		if a.TurnID != turnID {
			continue
		}
		c.mu.Lock()
		asked := c.asked[a.ID]
		c.asked[a.ID] = true
		c.mu.Unlock()
		if asked {
			continue
		}
		call := s.ToolCallItem(a.CallID)
		var name string
		var input json.RawMessage
		toolUseID := a.CallID
		if call != nil {
			toolUseID, name, input = call.ToolCall()
		}
		if name == "" {
			name = a.Tool
		}
		if len(input) == 0 {
			input = a.Input
		}
		if len(input) == 0 {
			input = json.RawMessage(`{}`)
		}
		go c.askTool(ctx, *a, name, input, toolUseID)
	}
}

// approvalDetail is what permission.get adds to the state's approval.
type approvalDetail struct {
	GrantOptions []struct {
		Scope         string   `json:"scope"`
		SettingsRules []string `json:"settings_rules"`
		AddDir        string   `json:"add_dir"`
		ThenMode      string   `json:"then_mode"`
	} `json:"grant_options"`
	About *struct {
		Name string `json:"name"`
	} `json:"about"`
	Reason string `json:"reason"`
}

// removalAsk reports the prompt of a critical removal by its warning line.
func removalAsk(tool, reason string) bool {
	return tool == "Bash" && (strings.HasPrefix(reason, "Dangerous rm operation ") || strings.HasPrefix(reason, "Dangerous rmdir operation "))
}

func (c *sdkCtl) askTool(ctx context.Context, a state.Approval, name string, input json.RawMessage, toolUseID string) {
	var det approvalDetail
	_ = c.link.Call(ctx, "permission.get", map[string]any{"approval_id": a.ID}, &det)
	req := map[string]any{"subtype": "can_use_tool", "tool_name": name, "display_name": ccDisplayName(name, det), "input": input}
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	if d, ok := in["description"].(string); ok && d != "" {
		req["description"] = d
	}
	if server, ok := mcpServerOf(name); ok {
		src := "dynamic"
		if c.isSDKServer(server) {
			src = "sdk"
		}
		req["mcp_server"] = map[string]any{"name": server, "source": src}
	}
	if d := c.hostWorded(toolUseID); d != nil {
		// A host-worded ask (host_worded_asks, Claude Code 2.1.351
		// parity scenario sdk/hookask): the hook's permissionDisplay
		// words the card, with no suggestions, no always-allow rule,
		// and No as the default.
		if v, ok := d["title"].(string); ok && v != "" {
			req["title"] = v
		}
		if v, ok := d["displayName"].(string); ok && v != "" {
			req["display_name"] = v
		}
		if v, ok := d["description"].(string); ok && v != "" {
			req["description"] = v
		}
		req["decision_reason"] = ""
		req["decision_reason_code"] = "host_worded"
		req["tool_use_id"] = toolUseID
		req["suppress_always_allow_rule"] = true
		req["default_to_no"] = true
		req["requires_user_interaction"] = true
	} else {
		req["permission_suggestions"] = ccSuggestions(det)
		if strings.HasPrefix(a.Resource, "/") {
			req["blocked_path"] = a.Resource
		} else if cmd, _ := in["command"].(string); name == "Bash" && cmd != "" {
			// Claude Code names the file a simple write command
			// writes (parity scenario sdk/control: touch → the file).
			info := c.sessionInfo(ctx)
			if p := bashWritePath(cmd, info.Config[state.ConfigShellCwd], info.WorkspacePath); p != "" {
				req["blocked_path"] = p
			}
		}
		if server, ok := mcpServerOf(name); ok && c.isSDKServer(server) && !a.Escalated &&
			c.sessionInfo(ctx).Config["permission_mode"] != "plan" {
			// server_policy_ask_only: nothing but the default prompt of
			// a tool no rule allows asked, for a tool of the host's own
			// server, outside plan mode (Claude Code 2.1.351, parity
			// scenarios sdk/mcp, sdk/listchanged and sdk/manifests).
			req["server_policy_ask_only"] = true
		}
		if removalAsk(name, det.Reason) {
			// Claude Code 2.1.358 (live, OWN-139): why a removal of a
			// critical path asks, and that no rule answers for it.
			delete(req, "blocked_path")
			req["decision_reason"] = det.Reason
			req["decision_reason_type"] = "safetyCheck"
			if strings.Contains(det.Reason, " operation on critical path: ") {
				req["decision_reason_code"] = "wide_removal"
			}
			req["classifier_approvable"] = false
			req["suppress_always_allow_rule"] = true
			if _, ok := req["description"]; !ok {
				req["description"] = in["command"]
			}
		}
		req["tool_use_id"] = toolUseID
	}
	reply := c.request(ctx, req, false)
	approve := false
	note := ""
	var updated json.RawMessage
	scope, thenMode := "", ""
	interrupt := false
	switch {
	case !reply.ok:
		// Claude Code's tool result for a request the host failed or
		// never answered (probe6).
		e := reply.error
		if e == "Stream closed" {
			e = "AbortError: Stream closed"
		} else if !strings.HasPrefix(e, "Error") {
			e = "Error: " + e
		}
		note = "Tool permission request failed: " + e
	case reply.resp["behavior"] == "allow":
		approve = true
		if u, ok := reply.resp["updatedInput"].(map[string]any); ok {
			updated = mustJSON(u)
		}
		scope, thenMode = grantOf(reply.resp["updatedPermissions"], det)
	case reply.resp["behavior"] == "deny":
		note, _ = reply.resp["message"].(string)
		interrupt, _ = reply.resp["interrupt"].(bool)
	default:
		note = "Tool permission request failed: Error: the host's answer has no valid behavior"
	}
	c.mu.Lock()
	if approve {
		c.decided[toolUseID] = "allow"
	} else {
		c.decided[toolUseID] = "deny"
	}
	c.mu.Unlock()
	actx := context.WithoutCancel(ctx)
	if approve {
		params := map[string]any{"approval_id": a.ID}
		if len(updated) > 0 {
			params["updated_input"] = updated
		}
		if scope != "" {
			params["scope"] = scope
		}
		if thenMode != "" {
			params["then_mode"] = thenMode
		}
		if err := c.link.Call(actx, "permission.approve", params, nil); err != nil && (scope != "" || thenMode != "") {
			delete(params, "scope")
			delete(params, "then_mode")
			_ = c.link.Call(actx, "permission.approve", params, nil)
		}
		return
	}
	_, _ = c.link.Decide(actx, a.ID, daemonlink.Decision{Note: note})
	if interrupt {
		c.mu.Lock()
		turn := c.turn
		c.mu.Unlock()
		if turn != "" {
			_ = c.link.Cancel(actx, c.sid, turn)
		}
	}
}

// decidedBy reports how the host answered a call's can_use_tool.
func (c *sdkCtl) decidedBy(callID string) string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.decided[callID]
}

func ccDisplayName(name string, det approvalDetail) string {
	if det.About != nil && det.About.Name != "" {
		if i := strings.LastIndex(det.About.Name, " — "); i >= 0 {
			return det.About.Name[i+len(" — "):]
		}
		return det.About.Name
	}
	return name
}

// mcpServerOf splits mcp__<server>__<tool>.
func mcpServerOf(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, "mcp__")
	if !ok {
		return "", false
	}
	server, _, ok := strings.Cut(rest, "__")
	return server, ok
}

// ccSuggestions turns the daemon's grant options into Claude Code's
// permission_suggestions: addRules (localSettings), addDirectories and
// setMode (session).
func ccSuggestions(det approvalDetail) []any {
	out := []any{}
	for _, g := range det.GrantOptions {
		if len(g.SettingsRules) > 0 && (g.Scope == "local" || g.Scope == "user") {
			dest := "localSettings"
			if g.Scope == "user" {
				dest = "userSettings"
			}
			rules := []any{}
			for _, r := range g.SettingsRules {
				tool, content, hasContent := strings.Cut(r, "(")
				e := map[string]any{"toolName": tool}
				if hasContent {
					e["ruleContent"] = strings.TrimSuffix(content, ")")
				}
				rules = append(rules, e)
			}
			out = append(out, map[string]any{"type": "addRules", "rules": rules, "behavior": "allow", "destination": dest})
		}
		if g.AddDir != "" {
			out = append(out, map[string]any{"type": "addDirectories", "directories": []string{g.AddDir}, "destination": "session"})
		}
		if g.ThenMode != "" && (g.ThenMode != "auto" || g.AddDir != "") {
			// The switch to auto mode is a dialog's answer: Claude Code
			// 2.1.351 suggests no setMode auto (auto mode available,
			// probe2 and probe5).
			out = append(out, map[string]any{"type": "setMode", "mode": g.ThenMode, "destination": "session"})
		}
	}
	return out
}

// grantOf reads an allow answer's updatedPermissions: a rule kept in
// the local or user settings, or for the session, and a mode to switch
// to; only what the approval offers.
func grantOf(v any, det approvalDetail) (scope, thenMode string) {
	list, _ := v.([]any)
	offered := map[string]bool{}
	for _, g := range det.GrantOptions {
		offered[g.Scope] = true
	}
	for _, x := range list {
		m, _ := x.(map[string]any)
		switch m["type"] {
		case "addRules", "replaceRules":
			switch m["destination"] {
			case "localSettings", "projectSettings":
				if offered["local"] {
					scope = "local"
				}
			case "userSettings":
				if offered["user"] {
					scope = "user"
				}
			case "session", "cliArg":
				if offered["session"] {
					scope = "session"
				}
			}
		case "addDirectories":
			// The directory answer of the approval (a session grant).
			if scope == "" && addDirOffered(det) {
				scope = "session"
			}
		case "setMode":
			if mode, _ := m["mode"].(string); mode == "acceptEdits" || mode == "auto" || mode == "default" {
				thenMode = mode
			}
		}
	}
	return scope, thenMode
}

// addDirOffered reports an approval whose session answer adds a
// directory.
func addDirOffered(det approvalDetail) bool {
	for _, g := range det.GrantOptions {
		if g.Scope == "session" && g.AddDir != "" {
			return true
		}
	}
	return false
}

// ---- hook callbacks ----

// sdkHooks serves the host's callback hooks: each is an http hook of
// the session's flag settings whose URL points at this process, which
// asks the host with hook_callback and returns its answer as the hook's
// output.
type sdkHooks struct {
	ids map[string]bool
	// block are the callbacks a matcher gave onFailure "block".
	block map[string]bool
	// display is the permissionDisplay of a host hook's PreToolUse ask,
	// by tool_use_id: the words of the can_use_tool request that follows
	// (Claude Code 2.1.351's host_worded_asks).
	display map[string]map[string]any
}

// registerHooks adds the initialize hooks ({Event: [{matcher,
// hookCallbackIds, timeout}]}) to the session's flag settings.
func (c *sdkCtl) registerHooks(ctx context.Context, hooks map[string]any) error {
	base, err := c.server()
	if err != nil {
		return err
	}
	add := map[string][]any{}
	ids, block := map[string]bool{}, map[string]bool{}
	for event, v := range hooks {
		list, _ := v.([]any)
		for _, x := range list {
			m, _ := x.(map[string]any)
			cbs, _ := m["hookCallbackIds"].([]any)
			var handlers []any
			for _, cb := range cbs {
				cid, _ := cb.(string)
				if cid == "" {
					continue
				}
				ids[cid] = true
				h := map[string]any{"type": "http", "url": base + "/hook/" + cid}
				if t, ok := m["timeout"].(float64); ok && t > 0 {
					h["timeout"] = t
				}
				if m["onFailure"] == "block" {
					// A failed callback (an error answer, or one that
					// is not a hook's output) blocks.
					h["onFailure"] = "block"
					block[cid] = true
				}
				handlers = append(handlers, h)
			}
			if len(handlers) == 0 {
				continue
			}
			entry := map[string]any{"hooks": handlers}
			if mt, ok := m["matcher"].(string); ok && mt != "" {
				entry["matcher"] = mt
			}
			add[event] = append(add[event], entry)
		}
	}
	if len(add) == 0 {
		return nil
	}
	c.mu.Lock()
	c.hooks = &sdkHooks{ids: ids, block: block, display: map[string]map[string]any{}}
	c.mu.Unlock()
	return c.mergeFlagSettings(ctx, func(m map[string]any) {
		h, _ := m["hooks"].(map[string]any)
		if h == nil {
			h = map[string]any{}
		}
		for event, entries := range add {
			cur, _ := h[event].([]any)
			h[event] = append(cur, entries...)
		}
		m["hooks"] = h
	})
}

func (c *sdkCtl) serveHook(w http.ResponseWriter, r *http.Request, cid string) {
	c.mu.Lock()
	known := c.hooks != nil && c.hooks.ids[cid]
	c.mu.Unlock()
	if !known || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	var input map[string]any
	_ = json.Unmarshal(body, &input)
	if ev, _ := input["hook_event_name"].(string); ev == "PreToolUse" && input["agent_id"] == nil {
		// A subagent's calls are not waited for: their lines are written
		// later, if at all.
		if id, _ := input["tool_use_id"].(string); id != "" {
			c.awaitCall(r.Context(), id)
		}
	}
	req := map[string]any{"subtype": "hook_callback", "callback_id": cid, "input": input}
	if tu, ok := input["tool_use_id"].(string); ok {
		req["tool_use_id"] = tu
	}
	reply := c.request(r.Context(), req, true)
	out := reply.resp
	if out == nil {
		out = map[string]any{}
	}
	event, _ := input["hook_event_name"].(string)
	if !reply.ok || !validHookAnswer(out) {
		// Claude Code 2.1.351 (parity scenario sdk/hookfail and its
		// probes): a warning, the host's error on stderr, then the
		// matcher's onFailure: "block" blocks, "continue" (the default)
		// reads the answer as empty.
		if !reply.ok {
			fmt.Fprintf(c.errw, "Error in hook callback %s: %s\n", cid, reply.error)
		} else {
			fmt.Fprintf(c.errw, "Error in hook callback %s: the answer is not a hook's output\n", cid)
		}
		c.mu.Lock()
		block := c.hooks.block[cid] && !hookFailureIgnored(event)
		c.mu.Unlock()
		failed := "Hook callback " + cid + " failed: the SDK host replied with an error or an invalid answer."
		then := " Its answer was treated as empty."
		if block {
			then = " onFailure is \"block\", so this failure counts as a block."
		}
		c.system("informational", map[string]any{"content": event + ": " + failed + then, "level": "warning", "tag": "hook_callback_failed"})
		if block {
			w.Header().Set(hookCallbackFailureHeader, failed)
			http.Error(w, failed, http.StatusBadGateway)
			return
		}
		out = map[string]any{}
	}
	if tu, _ := input["tool_use_id"].(string); tu != "" && event == "PreToolUse" {
		if hso, ok := out["hookSpecificOutput"].(map[string]any); ok && hso["permissionDecision"] == "ask" {
			if d, ok := hso["permissionDisplay"].(map[string]any); ok {
				c.mu.Lock()
				c.hooks.display[tu] = d
				c.mu.Unlock()
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// bashWriteCommands are the file commands whose target is the file a
// Bash call writes (the first operand; cp and mv write their last).
var bashWriteCommands = map[string]bool{"touch": true, "mkdir": true, "rm": true, "rmdir": true, "tee": true, "cp": true, "mv": true}

// bashWritePath is the absolute path a simple Bash write command (one
// command, no shell syntax) names, "" for any other command.
func bashWritePath(cmd, cwd, workspace string) string {
	if strings.ContainsAny(cmd, "|;&<>$`()'\"\\*?[]{}~\n") {
		return ""
	}
	argv := strings.Fields(cmd)
	if len(argv) < 2 || !bashWriteCommands[argv[0]] {
		return ""
	}
	var ops []string
	for _, a := range argv[1:] {
		if !strings.HasPrefix(a, "-") {
			ops = append(ops, a)
		}
	}
	if len(ops) == 0 {
		return ""
	}
	target := ops[0]
	if argv[0] == "cp" || argv[0] == "mv" {
		target = ops[len(ops)-1]
	}
	if filepath.IsAbs(target) {
		return filepath.Clean(target)
	}
	if cwd == "" {
		cwd = workspace
	}
	if cwd == "" {
		return ""
	}
	return filepath.Join(cwd, target)
}

// hookCallbackFailureHeader is internal/hooks' CallbackFailureHeader
// (the client does not link the daemon's packages): the daemon's http
// hook reads the error response as a failed callback.
const hookCallbackFailureHeader = "X-Sxh-Hook-Callback-Failure"

// hookFailureIgnored lists the events where onFailure "block" does
// nothing (Claude Code: "Ignored on Stop, SubagentStop, TaskCompleted
// and TeammateIdle").
func hookFailureIgnored(event string) bool {
	switch event {
	case "Stop", "SubagentStop", "TaskCompleted", "TeammateIdle":
		return true
	}
	return false
}

// validHookAnswer checks the host's hook_callback answer as Claude
// Code's schema does where a wrong value would change the outcome: an
// async answer, or a sync one whose continue is a boolean, decision
// approve or block, and hookSpecificOutput.permissionDecision allow,
// deny, ask or defer.
func validHookAnswer(m map[string]any) bool {
	if m["async"] == true {
		return true
	}
	if v, ok := m["continue"]; ok {
		if _, b := v.(bool); !b {
			return false
		}
	}
	if v, ok := m["decision"]; ok && v != "approve" && v != "block" {
		return false
	}
	if v, ok := m["hookSpecificOutput"]; ok {
		hso, ok := v.(map[string]any)
		if !ok {
			return false
		}
		if d, ok := hso["permissionDecision"]; ok {
			switch d {
			case "allow", "deny", "ask", "defer":
			default:
				return false
			}
		}
	}
	return true
}

// hostWorded is the permissionDisplay a host hook gave a tool call's
// ask, taken once.
func (c *sdkCtl) hostWorded(toolUseID string) map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hooks == nil || toolUseID == "" {
		return nil
	}
	d := c.hooks.display[toolUseID]
	delete(c.hooks.display, toolUseID)
	return d
}

// ---- SDK MCP servers ----

// sdkMCPProxy is the local Streamable HTTP endpoint of the host's SDK
// MCP servers: each JSON-RPC message the daemon posts is sent to the
// host as mcp_message and the host's mcp_response is the answer.
type sdkMCPProxy struct{}

// serveSDKMCP registers the host's SDK servers with the daemon as http
// servers of the session's dynamic scope (--mcp-config).
func (c *sdkCtl) serveSDKMCP(ctx context.Context, names []string) error {
	base, err := c.server()
	if err != nil {
		return err
	}
	if err := c.attach(ctx); err != nil {
		return err
	}
	cur := map[string]any{}
	if raw := c.sessionInfo(ctx).Config["mcp_config"]; raw != "" {
		var doc struct {
			MCPServers map[string]any `json:"mcpServers"`
		}
		if json.Unmarshal([]byte(raw), &doc) == nil && doc.MCPServers != nil {
			cur = doc.MCPServers
		}
	}
	sort.Strings(names)
	c.mu.Lock()
	for _, n := range names {
		c.served[n] = true
		cur[n] = map[string]any{"type": "http", "url": base + "/mcp/" + n}
	}
	c.mcp = &sdkMCPProxy{}
	c.mcpInit = map[string]bool{}
	c.mcpGate, c.mcpReady = make(chan struct{}), make(chan struct{})
	c.mu.Unlock()
	b, _ := json.Marshal(map[string]any{"mcpServers": cur})
	if _, err := c.link.Configure(ctx, c.sid, map[string]any{"mcp_config": string(b)}); err != nil {
		c.releaseSDKMCP(ctx)
		return err
	}
	// Claude Code 2.1.358 answers the host's initialize once its SDK
	// servers answered theirs (at most 30 s, probe7), and sends them
	// what follows (notifications/initialized, tools/list) after that
	// response; a message of the host starts when their tools are
	// listed (live, parity runs sdk/mcp, sdk/listchanged and
	// sdk/manifests: mcp_message initialize, control_response,
	// mcp_message notifications/initialized, command_lifecycle queued,
	// mcp_message tools/list, command_lifecycle started). So: wait here
	// for each server's initialize (or its failure); serveMCP holds the
	// rest back until releaseSDKMCP.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		// A server not listed yet, or known and not started ("idle"),
		// is still to connect.
		status := map[string]string{}
		for _, s := range c.mcpList(ctx) {
			status[s.Name] = s.Status
		}
		settled := true
		for _, n := range names {
			c.mu.Lock()
			answered := c.mcpInit[n]
			c.mu.Unlock()
			switch status[n] {
			case "", "idle", "pending", "starting", "connecting":
				if !answered {
					settled = false
				}
			}
		}
		if settled {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}

// releaseSDKMCP lets the SDK servers' handshakes go on once the
// initialize response is written, and marks them ready when none is
// still connecting (at most until the 30 s of serveSDKMCP are over).
func (c *sdkCtl) releaseSDKMCP(ctx context.Context) {
	c.mu.Lock()
	gate, ready := c.mcpGate, c.mcpReady
	c.mcpGate, c.mcpReady = nil, nil
	c.mu.Unlock()
	if gate == nil {
		return
	}
	close(gate)
	c.mu.Lock()
	c.mcpSettling = ready
	c.mu.Unlock()
	go func() {
		defer close(ready)
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) && ctx.Err() == nil {
			settled := true
			for _, s := range c.mcpList(ctx) {
				if c.isSDKServer(s.Name) && (s.Status == "pending" || s.Status == "starting" || s.Status == "connecting") {
					settled = false
				}
			}
			if settled {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
}

// waitSDKMCP waits until the SDK servers registered with initialize
// have connected.
func (c *sdkCtl) waitSDKMCP(ctx context.Context) {
	c.mu.Lock()
	ready := c.mcpSettling
	c.mu.Unlock()
	if ready == nil {
		return
	}
	select {
	case <-ready:
	case <-ctx.Done():
	}
}

func (c *sdkCtl) serveMCP(w http.ResponseWriter, r *http.Request, name string) {
	if !c.isSDKServer(name) {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodPost:
	case http.MethodGet:
		c.listenMCP(w, r, name)
		return
	case http.MethodDelete:
		w.WriteHeader(http.StatusOK)
		return
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	var msg map[string]any
	if json.Unmarshal(bytes.TrimSpace(body), &msg) != nil {
		http.Error(w, "invalid JSON-RPC message", http.StatusBadRequest)
		return
	}
	if msg["method"] == "server/discover" {
		// sxh's MCP client asks a server for the 2026 protocol first;
		// Claude Code never sends it, so the host does not see it.
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg["id"],
			"error": map[string]any{"code": -32601, "message": "Method not found"}})
		return
	}
	if params, ok := msg["params"].(map[string]any); ok && msg["method"] == "initialize" {
		// Claude Code offers an SDK server no client capability (no
		// roots, no elicitation; parity scenario sdk/mcp): the host's
		// server then asks for neither.
		params["capabilities"] = map[string]any{}
	}
	c.mu.Lock()
	gate := c.mcpGate
	c.mu.Unlock()
	if gate != nil && msg["method"] != "initialize" {
		// After the host's initialize response (serveSDKMCP).
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
	}
	reply := c.request(r.Context(), map[string]any{"subtype": "mcp_message", "server_name": name, "message": msg}, true)
	if msg["method"] == "initialize" {
		c.mu.Lock()
		if c.mcpInit != nil {
			c.mcpInit[name] = true
		}
		c.mu.Unlock()
	}
	if _, hasID := msg["id"]; !hasID {
		w.WriteHeader(http.StatusAccepted) // a notification
		return
	}
	var resp any
	if reply.ok {
		resp = reply.resp["mcp_response"]
	}
	if resp == nil {
		e := reply.error
		if e == "" {
			e = "SDK MCP server " + name + " gave no response"
		}
		resp = map[string]any{"jsonrpc": "2.0", "id": msg["id"], "error": map[string]any{"code": -32603, "message": e}}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// listenMCP is the GET stream of an SDK server (Streamable HTTP): the
// daemon's MCP client keeps it open for the server's own messages, and
// each notification the host sends with mcp_message (sdk_mcp_tools_list_changed:
// notifications/tools/list_changed) goes down it, so that the client
// lists the tools again, as Claude Code's does (parity scenario
// sdk/listchanged: one tools/list through mcp_message).
func (c *sdkCtl) listenMCP(w http.ResponseWriter, r *http.Request, name string) {
	fl, ok := w.(http.Flusher)
	if !ok || !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ch := make(chan []byte, 16)
	c.mu.Lock()
	if c.mcpListen == nil {
		c.mcpListen = map[string][]chan []byte{}
	}
	c.mcpListen[name] = append(c.mcpListen[name], ch)
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		list := c.mcpListen[name]
		for i, x := range list {
			if x == ch {
				c.mcpListen[name] = append(list[:i:i], list[i+1:]...)
				break
			}
		}
		c.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	fl.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", msg); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

// mcpNotify passes a message the host sent for one of its SDK servers
// (mcp_message from the host) to the daemon's client of that server.
func (c *sdkCtl) mcpNotify(req map[string]any) {
	name, _ := req["server_name"].(string)
	msg, ok := req["message"].(map[string]any)
	if !ok || !c.isSDKServer(name) {
		return
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return
	}
	c.mu.Lock()
	list := append([]chan []byte(nil), c.mcpListen[name]...)
	c.mu.Unlock()
	for _, ch := range list {
		select {
		case ch <- b:
		default:
		}
	}
}

// mcpProtocolVersion is the MCP version sxh's client asks an SDK server
// for (internal/mcp ProtocolVersion, Claude Code 2.1.351's too).
const mcpProtocolVersion = "2025-11-25"

// manifestsParked is initialize's sdk_mcp_manifests_parked: what became
// of each sdkMcpServerManifests entry of a server initialize names.
// Claude Code 2.1.351 answers "parked" for a usable entry and
// "protocol_version_mismatch" for one whose initializeResult names
// another protocol version, and connects every server with the full
// handshake over mcp_message all the same (parity scenario
// sdk/manifests, offline); sxh does the same. Entries of servers
// initialize does not name are ignored.
func manifestsParked(req map[string]any) map[string]any {
	man, ok := req["sdkMcpServerManifests"].(map[string]any)
	if !ok {
		return nil
	}
	named := map[string]bool{}
	if list, ok := req["sdkMcpServers"].([]any); ok {
		for _, x := range list {
			if n, ok := x.(string); ok {
				named[n] = true
			}
		}
	}
	out := map[string]any{}
	for name, v := range man {
		if !named[name] {
			continue
		}
		m, _ := v.(map[string]any)
		ir, _ := m["initializeResult"].(map[string]any)
		switch {
		case ir == nil:
			out[name] = "malformed"
		case ir["protocolVersion"] != mcpProtocolVersion:
			out[name] = "protocol_version_mismatch"
		default:
			out[name] = "parked"
		}
	}
	return out
}

// ---- the local endpoint ----

var sdkServerOnce sync.Mutex

// server starts the local HTTP endpoint of the hooks and SDK MCP
// servers (127.0.0.1, a random port) and returns its base URL.
func (c *sdkCtl) server() (string, error) {
	sdkServerOnce.Lock()
	defer sdkServerOnce.Unlock()
	if c.base != "" {
		return c.base, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("sdk endpoint: %w", err)
	}
	// A random path segment: only the daemon this process configured
	// knows the URLs.
	key := strings.ReplaceAll(newKey(), "-", "")
	mux := http.NewServeMux()
	mux.HandleFunc("/"+key+"/hook/", func(w http.ResponseWriter, r *http.Request) {
		c.serveHook(w, r, strings.TrimPrefix(r.URL.Path, "/"+key+"/hook/"))
	})
	mux.HandleFunc("/"+key+"/mcp/", func(w http.ResponseWriter, r *http.Request) {
		c.serveMCP(w, r, strings.TrimPrefix(r.URL.Path, "/"+key+"/mcp/"))
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	c.base = "http://" + ln.Addr().String() + "/" + key
	return c.base, nil
}

// askInteractions has the SDK host answer the turn's questions
// (AskUserQuestion) and plan approvals (ExitPlanMode) as Claude Code
// asks them with --permission-prompt-tool stdio: a can_use_tool request
// with the tool's input. "allow" approves the plan, or answers the
// questions with updatedInput.answers ({question: label}, labels of a
// multi-select question joined by ", ", any other text is the "Other"
// answer); "deny" rejects the plan (its message is the feedback) or
// declines the questions.
func (c *sdkCtl) askInteractions(ctx context.Context, s *state.Session, turnID string) {
	for _, in := range state.PendingInteractions(s) {
		if in.TurnID != turnID || (in.Kind != "question" && in.Kind != "plan") {
			continue
		}
		c.mu.Lock()
		asked := c.asked[in.ID]
		c.asked[in.ID] = true
		c.mu.Unlock()
		if !asked {
			go c.askInteraction(ctx, *in)
		}
	}
}

func (c *sdkCtl) askInteraction(ctx context.Context, in state.Interaction) {
	tool := "AskUserQuestion"
	var input map[string]any
	qs := in.Questions()
	if in.Kind == "plan" {
		tool = "ExitPlanMode"
		plan, path := in.Plan()
		input = map[string]any{"plan": plan, "planFilePath": path}
	} else {
		input = map[string]any{"questions": ccQuestionList(qs)}
	}
	req := map[string]any{"subtype": "can_use_tool", "tool_name": tool, "display_name": tool, "input": input,
		"tool_use_id": in.CallID, "requires_user_interaction": true}
	reply := c.request(ctx, req, false)
	allow := reply.ok && reply.resp["behavior"] == "allow"
	bg := context.WithoutCancel(ctx)
	if in.Kind == "plan" {
		answer := map[string]any{"approved": allow}
		if msg, _ := reply.resp["message"].(string); !allow && msg != "" {
			answer["feedback"] = msg
		}
		_ = c.link.Call(bg, "interaction.answer", map[string]any{"interaction_id": in.ID, "answer": answer}, nil)
		return
	}
	var given, notes map[string]any
	if u, ok := reply.resp["updatedInput"].(map[string]any); ok {
		given, _ = u["answers"].(map[string]any)
		notes, _ = u["annotations"].(map[string]any)
	}
	annotations := sdkAnnotations(qs, notes)
	answers := sdkQuestionAnswers(qs, given)
	if !allow || answers == nil {
		_ = c.link.Call(bg, "interaction.cancel", map[string]any{"interaction_id": in.ID}, nil)
		return
	}
	answer := map[string]any{"answers": answers, "partial": true}
	if len(annotations) > 0 {
		answer["annotations"] = annotations
	}
	if c.link.Call(bg, "interaction.answer", map[string]any{"interaction_id": in.ID, "answer": answer}, nil) != nil {
		_ = c.link.Call(bg, "interaction.cancel", map[string]any{"interaction_id": in.ID}, nil)
	}
}

// ccQuestionList is AskUserQuestion's input as Claude Code writes it.
func ccQuestionList(qs []state.Question) []map[string]any {
	out := []map[string]any{}
	for _, q := range qs {
		opts := []map[string]any{}
		for _, o := range q.Options {
			opt := map[string]any{"label": o.Label, "description": o.Description}
			if o.Preview != "" {
				opt["preview"] = o.Preview
			}
			opts = append(opts, opt)
		}
		out = append(out, map[string]any{"question": q.Question, "header": q.Header, "options": opts, "multiSelect": q.MultiSelect})
	}
	return out
}

// sdkAnnotations reads the host's annotations of the questions asked
// (ask_user_question_unanswered_v1: annotations[question].unanswered is
// skipped, replied_in_chat or dismissed; notes and preview as Claude
// Code's). Any other unanswered value is read as absent.
func sdkAnnotations(qs []state.Question, given map[string]any) map[string]any {
	out := map[string]any{}
	for _, q := range qs {
		m, _ := given[q.Question].(map[string]any)
		if m == nil {
			continue
		}
		an := map[string]any{}
		switch u, _ := m["unanswered"].(string); u {
		case "skipped", "replied_in_chat", "dismissed":
			an["unanswered"] = u
		}
		for _, k := range []string{"notes", "preview"} {
			if v, _ := m[k].(string); v != "" {
				an[k] = v
			}
		}
		if len(an) > 0 {
			out[q.Question] = an
		}
	}
	return out
}

// sdkQuestionAnswers maps the host's answers onto interaction.answer's
// form. A question the host gave no answer to (no key, or an empty
// text) is left out, with or without an annotation saying why, and an
// "allow" without answers answers none (Claude Code 2.1.358, live,
// probes qb, qc, qd and qg of round 7: `"Which shape?"=(no option
// selected) notes: …` for a note alone, "The user did not answer the
// questions." for no answer at all, never a refusal). nil when no
// question was asked.
func sdkQuestionAnswers(qs []state.Question, given map[string]any) map[string]any {
	if len(qs) == 0 {
		return nil
	}
	out := map[string]any{}
	for _, q := range qs {
		s, ok := given[q.Question].(string)
		if ok && s == "" {
			out[q.Question] = []string{} // kept, as the host gave it
			continue
		}
		if !ok {
			continue
		}
		if s == "[No preference]" {
			out[q.Question] = s // the daemon reads it as a skip
			continue
		}
		labels := map[string]bool{}
		for _, o := range q.Options {
			labels[o.Label] = true
		}
		switch {
		case labels[s] && !q.MultiSelect:
			out[q.Question] = s
		case q.MultiSelect && allLabels(strings.Split(s, ", "), labels):
			out[q.Question] = strings.Split(s, ", ")
		default:
			out[q.Question] = map[string]any{"other": s}
		}
	}
	return out
}

func allLabels(parts []string, labels map[string]bool) bool {
	for _, p := range parts {
		if !labels[p] {
			return false
		}
	}
	return len(parts) > 0
}
