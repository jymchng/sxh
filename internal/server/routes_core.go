package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/version"
)

func init() {
	RegisterRoutes("core", coreRoutes)
	// session.delete removes the subagent descendants too (deleted_ids).
	RegisterFeatures("session_delete_tree")
	// session.update with a name records metadata name_source "user";
	// session.overview entries carry it (HUB-22).
	RegisterFeatures("session_name_source")
	// session.create {name_source: "user"}: a name given at creation
	// (sxh --name) is recorded as the user's.
	RegisterFeatures("session_create_name_source")
	// session.list {facts: true}: each session carries first_prompt and
	// size_bytes, what the /resume picker shows and filters on.
	RegisterFeatures("session_list_facts")
	RegisterFeatures("session_create_cleared_from")
	// session.create {no_persistence: true}: a session its client deletes
	// when it leaves; no transcript, not in session.list.
	RegisterFeatures("session_no_persistence")
	RegisterFeatures("session_detach_reason", "detach_on_disconnect")
	// session.detach {reason, session_end: true}: the SessionEnd hooks
	// run when no client stays attached; {session_end_errors}.
	RegisterFeatures("session_detach_end_hooks")
	RegisterFeatures("session_attach_load_mods")
	// session.configure keys for Claude Code's --system-prompt,
	// --append-system-prompt and --tools (docs/protocol/turns.md).
	RegisterFeatures("system_prompt_flags", "session_tools", "session_tools_list", "session_betas", "thinking_display", "ignore_persisted_trust", "deny_prompts_setting", "plan_mode_flags", "subagent_system_prompt", "exclude_dynamic_sections", "session_entrypoint", "structured_output", "session_agents", "system_prompt_snapshot", "project_config_flags", "brief_mode", "advisor", "proactivity_level", "session_pr_links", "cli_permission_rules", "approval_updated_input", "permission_amend", "permission_local_grants", "thinking_toggle", "ultracode_toggle", "workflow_keyword_ignore", "plan_bypass_available", "sandbox_ask", "sandbox_violations", "sandbox_blocked_sites", "subagent_handback")
	// The model-facing tools have Claude Code 2.1.337's names, schemas and
	// texts (tools.list, tool events, approvals); the Agent tool's
	// subagent_type "fork" copies the conversation (TOOL-88, TOOL-90).
	RegisterFeatures("claude_code_tools", "agent_fork", "session_merge_metadata")
}

// coreRoutes declares the Phase-0 protocol surface. New areas add their
// own routes_<area>.go module instead of editing this file.
func coreRoutes(s *Server) []RouteSpec {
	app := s.app
	ctl, adm := attachment.Controller, attachment.Admin

	routes := []RouteSpec{
		{Method: methods.RuntimeAuth, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			ci := connFrom(ctx)
			if ci == nil {
				return nil, jsonrpc.InvalidParams("runtime.auth requires a connection")
			}
			var p struct {
				Token string `json:"token"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			role, ok := s.auth.RoleFor(p.Token)
			if !ok {
				return nil, jsonrpc.Unauthorized("unknown token")
			}
			ci.SetRole(role)
			ci.setPrincipalToken(p.Token)
			return map[string]any{"role": string(ci.Role())}, nil
		}},

		// --- sessions ---
		{Method: methods.SessionCreate, Transport: ctl, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Name           string `json:"name"`
				WorkspacePath  string `json:"workspace_path"`
				IdempotencyKey string `json:"idempotency_key"`
				// Env is the launch environment (approver transport
				// role; docs/protocol/shell.md).
				Env map[string]string `json:"env"`
				// Profile and Settings are the session's flag scope
				// (approver transport role; docs/protocol/profiles.md).
				Profile  string          `json:"profile"`
				Settings json.RawMessage `json:"settings"`
				// ManagedSettings is the inline managed (policy-tier)
				// settings, "--managed-settings" (approver transport
				// role; docs/protocol/settings.md).
				ManagedSettings json.RawMessage `json:"managed_settings"`
				// Untrusted "allow": the client cannot ask the user (a
				// non-interactive run), so a workspace nobody decided
				// about is accepted and stays untrusted
				// (docs/protocol/permissions.md, Enforcement).
				Untrusted string `json:"untrusted"`
				// Interactive: a person sits at the client. The session
				// then starts in the auto permission mode when nothing
				// chose a mode (docs/protocol/permissions.md, Auto mode).
				Interactive bool `json:"interactive"`
				// NameSource "user": the name is the user's own (sxh
				// --name), recorded as session.update records a rename
				// (feature session_create_name_source).
				NameSource string `json:"name_source"`
				// ClearedFrom is the session /clear replaces: its mods
				// stay loaded and move to the new session, after
				// session.end with reason "clear" (feature
				// session_create_cleared_from; docs/protocol/mods.md).
				ClearedFrom string `json:"cleared_from"`
				// NoPersistence: the session is not saved (Claude Code's
				// --no-session-persistence and
				// CLAUDE_CODE_SKIP_PROMPT_HISTORY; feature
				// session_no_persistence).
				NoPersistence bool `json:"no_persistence"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			if p.NameSource != "" && p.NameSource != session.NameSourceUser {
				return nil, jsonrpc.InvalidParams(`name_source must be "user"`)
			}
			if p.Name == "" || p.WorkspacePath == "" {
				return nil, jsonrpc.InvalidParams("name and workspace_path are required")
			}
			allow, rerr := allowUntrusted(ctx, p.Untrusted)
			if rerr != nil {
				return nil, rerr
			}
			envCfg, err := app.LaunchEnvConfig(ctx, p.Env)
			if err != nil {
				return nil, appErr(err)
			}
			flagCfg, err := app.FlagScopeConfig(ctx, p.WorkspacePath, p.Profile, p.Settings)
			if err != nil {
				return nil, settingsErr(err)
			}
			managedCfg, err := app.ManagedScopeConfig(ctx, p.ManagedSettings)
			if err != nil {
				return nil, settingsErr(err)
			}
			for k, v := range managedCfg {
				if flagCfg == nil {
					flagCfg = map[string]string{}
				}
				flagCfg[k] = v
			}
			for k, v := range flagCfg {
				if envCfg == nil {
					envCfg = map[string]string{}
				}
				envCfg[k] = v
			}
			if p.ClearedFrom != "" {
				envCfg = app.ClearedConfig(ctx, p.ClearedFrom, envCfg)
			}
			if delete(envCfg, application.ConfigNoPersistence); p.NoPersistence {
				if envCfg == nil {
					envCfg = map[string]string{}
				}
				envCfg[application.ConfigNoPersistence] = "true"
			}
			sess, err := app.SessionCreateWith(ctx, application.CreateOptions{
				Name: p.Name, WorkspacePath: p.WorkspacePath, IdempotencyKey: p.IdempotencyKey, Config: envCfg,
				AllowUntrusted: allow, Interactive: p.Interactive, NameSource: p.NameSource,
			})
			if err != nil {
				return nil, appErr(err)
			}
			if p.ClearedFrom != "" {
				app.SessionCleared(ctx, p.ClearedFrom, sess.ID)
				app.ClearedMove(ctx, p.ClearedFrom, sess.ID)
			}
			return dto.FromSession(sess), nil
		}},
		{Method: methods.SessionList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Status          string `json:"status"`
				Limit           int    `json:"limit"`
				Kind            string `json:"kind"`
				ParentSessionID string `json:"parent_session_id"`
				WorkspacePath   string `json:"workspace_path"`
				// Facts: each session also carries first_prompt and
				// size_bytes (feature session_list_facts).
				Facts bool `json:"facts"`
			}
			if len(params) > 0 {
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, jsonrpc.InvalidParams(err.Error())
				}
			}
			f := application.SessionFilter{Limit: p.Limit, Kind: p.Kind, ParentSessionID: p.ParentSessionID, WorkspacePath: p.WorkspacePath}
			if p.Status != "" {
				if _, err := session.ParseStatus(p.Status); err != nil {
					return nil, jsonrpc.InvalidParams(err.Error())
				}
				f.Statuses = []string{strings.ToUpper(p.Status)}
			}
			if p.Kind != "" {
				if _, err := session.ParseKind(p.Kind); err != nil {
					return nil, jsonrpc.InvalidParams(err.Error())
				}
			}
			list, err := app.SessionListFiltered(ctx, f)
			if err != nil {
				return nil, appErr(err)
			}
			// A session that is not saved is not offered to resume.
			list = slices.DeleteFunc(slices.Clone(list), func(sess *session.Session) bool {
				return sess.Config[application.ConfigNoPersistence] == "true"
			})
			if p.Facts {
				return map[string]any{"sessions": sessionsWithFacts(ctx, app, list)}, nil
			}
			out := make([]*dto.Session, 0, len(list))
			for _, sess := range list {
				out = append(out, dto.FromSession(sess))
			}
			return map[string]any{"sessions": out}, nil
		}},
		{Method: methods.SessionGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			p, perr := sessionParams(params)
			if perr != nil {
				return nil, perr
			}
			sess, err := app.SessionGet(ctx, p.SessionID)
			if err != nil {
				return nil, appErr(err)
			}
			out := dto.FromSession(sess)
			out.SocketPath = s.socks.Path(sess.ID)
			out.ModelNotice = app.ModelRestriction(sess)
			return out, nil
		}},
		{Method: methods.SessionUpdate, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string            `json:"session_id"`
				Name      string            `json:"name"`
				Metadata  map[string]string `json:"metadata"`
				// MergeMetadata sets single client metadata keys and
				// keeps the others (feature session_merge_metadata).
				MergeMetadata map[string]string `json:"merge_metadata"`
				Pause         *bool             `json:"pause"`
				// Unique (feature session_name_unique): a name another
				// live session holds gets a suffix, as Claude Code's
				// /rename.
				Unique bool `json:"unique"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			var sess *session.Session
			var err error
			switch {
			case p.Pause != nil:
				sess, err = app.SessionPause(ctx, p.SessionID, !*p.Pause)
			case len(p.MergeMetadata) > 0:
				sess, err = app.SessionMergeMetadata(ctx, p.SessionID, p.MergeMetadata)
			case p.Unique && p.Name != "" && p.Metadata == nil:
				live := map[string]bool{}
				for _, id := range s.hub.Clients() {
					live[id] = true
				}
				sess, err = app.SessionRenameUnique(ctx, p.SessionID, p.Name, func(id string) bool { return live[id] })
			default:
				sess, err = app.SessionUpdate(ctx, p.SessionID, p.Name, p.Metadata)
			}
			if err != nil {
				return nil, appErr(err)
			}
			return dto.FromSession(sess), nil
		}},
		{Method: methods.SessionConfigure, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			// Every field other than session_id is a configuration key;
			// any key with a registered validator is accepted (the five
			// core keys plus area keys). Strings are taken as is, null
			// means "not given", other JSON values are passed to the
			// validators as compact JSON text.
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(params, &raw); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			var sessionID string
			_ = json.Unmarshal(raw["session_id"], &sessionID)
			// confirm_model_switch is not a key: the user confirmed a
			// switch a PreModelSwitch hook asked about.
			var opts application.ConfigureOptions
			if v, ok := raw["confirm_model_switch"]; ok {
				if err := json.Unmarshal(v, &opts.ConfirmModelSwitch); err != nil {
					return nil, jsonrpc.InvalidParams("confirm_model_switch: " + err.Error())
				}
			}
			// typed_model is not a key either: a user typed the model's
			// name after /model.
			if v, ok := raw["typed_model"]; ok {
				if err := json.Unmarshal(v, &opts.TypedModel); err != nil {
					return nil, jsonrpc.InvalidParams("typed_model: " + err.Error())
				}
			}
			known := app.ConfigKeys()
			changes := map[string]string{}
			for key, v := range raw {
				if key == "session_id" || key == "confirm_model_switch" || key == "typed_model" || len(v) == 0 || string(v) == "null" {
					continue
				}
				if !slices.Contains(known, key) {
					return nil, jsonrpc.InvalidParams(fmt.Sprintf("unknown configuration key %q (accepted: %s)", key, strings.Join(known, ", ")))
				}
				var s string
				if err := json.Unmarshal(v, &s); err == nil {
					changes[key] = s
					continue
				}
				var buf bytes.Buffer
				if err := json.Compact(&buf, v); err != nil {
					return nil, jsonrpc.InvalidParams(err.Error())
				}
				changes[key] = buf.String()
			}
			if len(changes) == 0 {
				return nil, jsonrpc.InvalidParams("no configuration field given")
			}
			sess, err := app.SessionConfigureWith(ctx, sessionID, changes, clientOf(ctx), opts)
			if err != nil {
				return nil, appErr(err)
			}
			out := dto.FromSession(sess)
			out.ModelNotice = app.ModelRestriction(sess)
			return out, nil
		}},
		{Method: methods.SessionArchive, Role: adm, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			p, perr := sessionParams(params)
			if perr != nil {
				return nil, perr
			}
			var r struct {
				Reason string `json:"reason"`
			}
			_ = json.Unmarshal(params, &r)
			sess, err := app.SessionArchiveFor(ctx, p.SessionID, r.Reason)
			if err != nil {
				return nil, appErr(err)
			}
			s.socks.Close(p.SessionID)
			return dto.FromSession(sess), nil
		}},
		{Method: methods.SessionDelete, Role: adm, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			p, perr := sessionParams(params)
			if perr != nil {
				return nil, perr
			}
			// The session and its subagent descendants (feature
			// session_delete_tree, docs/protocol.md).
			ids, err := app.SessionDeleteTree(ctx, p.SessionID, clientOf(ctx))
			if err != nil {
				return nil, appErr(err)
			}
			s.socks.Close(append([]string{p.SessionID}, ids...)...)
			return map[string]any{"deleted": true, "deleted_ids": ids}, nil
		}},
		{Method: methods.SessionAttach, NoAttachment: true, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				ClientID  string `json:"client_id"`
				Role      string `json:"role"`
				LoadMods  bool   `json:"load_mods"`
				// Accept lists the optional frame forms the connection
				// takes: "compact_delta" (PERF-WIRE-14).
				Accept []string `json:"accept"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			if p.Role == "" {
				p.Role = string(attachment.Observer)
			}
			ci := connFrom(ctx)
			if ci != nil {
				ci.acceptCompact(p.Accept)
			}
			if ci != nil && p.ClientID == "" {
				p.ClientID = ci.ClientID()
			}
			if p.ClientID == "" {
				return nil, jsonrpc.InvalidParams("client_id is required")
			}
			// Adopt the explicit protocol identity for the lifetime of the
			// connection so later calls authorize against it.
			if ci != nil && !ci.adopt(p.ClientID) && ci.ClientID() != p.ClientID {
				return nil, jsonrpc.Conflict("connection already bound to client " + ci.ClientID())
			}
			att, err := app.SessionAttach(ctx, p.SessionID, p.ClientID, p.Role, transportRole(ci))
			if err != nil {
				return nil, appErr(err)
			}
			if p.LoadMods && p.Role != string(attachment.Observer) {
				app.ModsLoad(ctx, p.SessionID) // feature session_attach_load_mods
			}
			if s.socks == nil {
				return dto.FromAttachment(att), nil
			}
			// The session socket (feature session_sockets): its path and
			// the token its first line presents.
			out := map[string]any{}
			raw, _ := json.Marshal(dto.FromAttachment(att))
			_ = json.Unmarshal(raw, &out)
			s.attachSocket(ctx, p.SessionID, out)
			return out, nil
		}},
		{Method: methods.SessionDetach, NoAttachment: true, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				ClientID  string `json:"client_id"`
				Reason    string `json:"reason"`
				// SessionEnd: the client's process ends; the session's
				// SessionEnd hooks run (feature session_detach_end_hooks).
				SessionEnd bool `json:"session_end"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			if p.Reason != "" && p.Reason != "prompt_input_exit" && p.Reason != "other" {
				return nil, jsonrpc.InvalidParams(`reason must be "prompt_input_exit" or "other"`)
			}
			ci := connFrom(ctx)
			if ci != nil && p.ClientID == "" {
				p.ClientID = ci.ClientID()
			}
			ok, err := app.SessionDetach(ctx, p.SessionID, p.ClientID)
			if err != nil {
				return nil, appErr(err)
			}
			out := map[string]any{"detached": ok}
			if p.Reason != "" {
				app.ModsClientExit(ctx, p.SessionID, p.Reason)
				if p.SessionEnd {
					if errs := app.SessionEndHooks(ctx, p.SessionID, p.Reason); len(errs) > 0 {
						out["session_end_errors"] = errs
					}
				}
			}
			return out, nil
		}},

		// --- turns ---
		// turn.submit answers once the turn has started, and the start
		// has its own, longer bound: the UserPromptSubmit hooks
		// (application.TurnStartHookTimeout) and, in a print run, the
		// MCP servers still connecting (30 s each by default). With the
		// 30 s of other requests a print run whose server never listed
		// its tools got "timeout" for a turn that then ran.
		{Method: methods.TurnSubmit, Role: ctl, Session: SessionParam, Timeout: TurnSubmitTimeout, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				// Input is a string, or (feature input_blocks) an array
				// of text blocks: strings or {type: "text", text}.
				Input          turnInput `json:"input"`
				IdempotencyKey string    `json:"idempotency_key"`
				Queue          bool      `json:"queue"`
				// Effort overrides the session effort for this turn only
				// (turn metadata "effort"; docs/protocol/models.md).
				Effort string `json:"effort"`
				// Delivery "turn_end" keeps a queued prompt out of mid-turn
				// delivery (docs/protocol/turns.md "Mid-turn delivery").
				Delivery string `json:"delivery"`
				// Command makes this a command turn (feature
				// command_invocation, command_turn.go): input is the
				// line the user typed.
				Command *commandParam `json:"command"`
				// WorkflowKeywordIgnored: the user dismissed the prompt's
				// "ultracode" keyword (alt+w); no workflow reminder is
				// added (feature workflow_keyword_ignore).
				WorkflowKeywordIgnored bool `json:"workflow_keyword_ignored"`
				// IDESelection is the connected editor's selection the
				// client shows with the prompt (feature ide_selection,
				// docs/protocol/ide.md).
				IDESelection *application.IDESelection `json:"ide_selection"`
				// UnknownCommand: the prompt starts with a slash command
				// the client has no command for (feature
				// unknown_command, docs/protocol/turns.md).
				UnknownCommand *application.UnknownCommand `json:"unknown_command"`
				// MaxTurns ends the turn in place of the model request
				// after that many responses (print mode's --max-turns;
				// feature turn_max_turns, docs/protocol/turns.md).
				MaxTurns float64 `json:"max_turns"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			if p.Command != nil && strings.TrimSpace(p.Input.text) == "" && len(p.Input.blocks) == 0 {
				p.Input.text = p.Command.line()
			}
			if strings.TrimSpace(p.Input.text) == "" && len(p.Input.blocks) == 0 && len(p.Input.images) == 0 {
				return nil, jsonrpc.InvalidParams("input is required")
			}
			images, ierr := resolveInputImages(p.SessionID, p.Input.images)
			if ierr != nil {
				return nil, ierr
			}
			if len(p.Input.blocks) > 0 && p.Command != nil {
				return nil, jsonrpc.InvalidParams("a command turn takes a string input")
			}
			var meta map[string]string
			if p.Effort != "" {
				if !slices.Contains(app.EffortLevels(), p.Effort) {
					return nil, jsonrpc.InvalidParams(fmt.Sprintf("unknown effort %q (accepted: %s)", p.Effort, strings.Join(app.EffortLevels(), "|")))
				}
				meta = map[string]string{"effort": p.Effort}
			}
			if !application.ValidDelivery(p.Delivery) {
				return nil, jsonrpc.InvalidParams(fmt.Sprintf("unknown delivery %q (accepted: mid_turn|turn_end)", p.Delivery))
			}
			if p.IDESelection != nil && p.IDESelection.FilePath != "" {
				if meta == nil {
					meta = map[string]string{}
				}
				raw, _ := json.Marshal(p.IDESelection)
				meta[application.MetaIDESelection] = string(raw)
			}
			if p.UnknownCommand != nil {
				if !p.UnknownCommand.Valid() {
					return nil, jsonrpc.InvalidParams("unknown_command needs a command name without spaces or angle brackets and at most 4096 available commands")
				}
				if meta == nil {
					meta = map[string]string{}
				}
				raw, _ := json.Marshal(p.UnknownCommand)
				meta[application.MetaUnknownCommand] = string(raw)
			}
			if p.WorkflowKeywordIgnored {
				if meta == nil {
					meta = map[string]string{}
				}
				meta["workflow_keyword_ignored"] = "true"
			}
			if p.MaxTurns != 0 {
				if !application.ValidMaxTurns(p.MaxTurns) {
					return nil, jsonrpc.InvalidParams("max_turns must be a finite number")
				}
				if meta == nil {
					meta = map[string]string{}
				}
				meta[application.MetaMaxTurns] = application.FormatMaxTurns(p.MaxTurns)
			}
			if p.Delivery == application.DeliveryTurnEnd || p.Delivery == application.DeliveryMidTurn && p.Command != nil {
				// turn_end keeps a prompt for the turn's end; mid_turn on a
				// command turn sends it now (feature send_now_held).
				if meta == nil {
					meta = map[string]string{}
				}
				meta[application.MetaDelivery] = p.Delivery
			}
			if ci := connFrom(ctx); ci != nil && ci.ClientID() != "" && otherClientAttached(ctx, app, p.SessionID, ci.ClientID()) {
				// The prompt's item names the client that sent it, for
				// the other clients of the session. A prompt sent with
				// nobody else there has no name: a later client (a
				// resume, `sxh attach` to a background session) shows
				// it as the session's own, as Claude Code does.
				if meta == nil {
					meta = map[string]string{}
				}
				meta[application.MetaSubmittedBy] = ci.ClientID()
			}
			tr, err := app.TurnSubmitWith(ctx, application.SubmitOptions{
				SessionID: p.SessionID, Input: p.Input.text, Blocks: p.Input.blocks, IdempotencyKey: p.IdempotencyKey,
				Queue: p.Queue, Source: application.SourceUser, Meta: meta, Command: p.Command.invocation(),
				Images: images,
			})
			if err != nil {
				return nil, appErr(err)
			}
			return dto.FromTurn(tr), nil
		}},
		{Method: methods.TurnCancel, Role: ctl, Session: SessionFromTurn, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				TurnID    string `json:"turn_id"`
				// RestorePrompt: the client puts the prompt back into
				// its input (feature cancel_drops_prompt).
				RestorePrompt bool `json:"restore_prompt"`
				// Stop: the user stopped the session from an agents view
				// (Claude Code's Ctrl+X on a working row): it reads
				// "stopped" afterwards, where a plain cancel (Esc) leaves
				// it in the state it had (feature overview_working).
				Stop bool `json:"stop"`
				// PutBack: a queued turn the turn took mid-turn, whose
				// prompt goes back to the queue (feature cancel_put_back).
				PutBack string `json:"put_back"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			if p.SessionID == "" {
				sid, rerr := SessionFromTurn(ctx, s, params)
				if rerr != nil {
					return nil, rerr
				}
				p.SessionID = sid
			}
			if p.Stop {
				if err := app.MarkTurnStopped(ctx, p.SessionID, p.TurnID); err != nil {
					return nil, appErr(err)
				}
				// A stop ends what the session runs besides its turn too:
				// background agents, shells, monitors, wake-ups (Claude
				// Code's Ctrl+X ends the worker; feature overview_stop_work).
				if ag := app.Agents(); ag != nil {
					if err := ag.StopSessionWork(ctx, p.SessionID); err != nil {
						return nil, appErr(err)
					}
				}
			}
			// A client's cancel is the user's interrupt: the session's
			// pending wake-ups are cancelled with the turn.
			tr, err := app.TurnInterruptWith(ctx, p.SessionID, p.TurnID, application.CancelOptions{RestorePrompt: p.RestorePrompt, By: ClientIDFrom(ctx), PutBack: p.PutBack})
			if err != nil {
				return nil, appErr(err)
			}
			return dto.FromTurn(tr), nil
		}},
		{Method: methods.TurnGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				TurnID    string `json:"turn_id"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			tr, err := app.TurnGet(ctx, p.SessionID, p.TurnID)
			if err != nil {
				return nil, appErr(err)
			}
			return dto.FromTurn(tr), nil
		}},
		{Method: methods.TurnList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			p, perr := sessionParams(params)
			if perr != nil {
				return nil, perr
			}
			list, err := app.TurnList(ctx, p.SessionID, p.Limit)
			if err != nil {
				return nil, jsonrpc.InternalError(err.Error())
			}
			return map[string]any{"turns": dto.FromTurns(list)}, nil
		}},
		{Method: methods.TurnQueueList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			p, perr := sessionParams(params)
			if perr != nil {
				return nil, perr
			}
			list, err := app.TurnQueueList(ctx, p.SessionID)
			if err != nil {
				return nil, appErr(err)
			}
			return map[string]any{"turns": dto.FromTurns(list)}, nil
		}},
		{Method: methods.TurnQueueRemove, Role: ctl, Session: SessionFromTurn, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				TurnID string `json:"turn_id"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			if p.TurnID == "" {
				return nil, jsonrpc.InvalidParams("turn_id is required")
			}
			tr, err := app.TurnQueueRemove(ctx, p.TurnID)
			if err != nil {
				return nil, appErr(err)
			}
			return dto.FromTurn(tr), nil
		}},

		// --- conversation ---
		{Method: methods.ConversationList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID      string `json:"session_id"`
				AfterSeq       int64  `json:"after_seq"`
				Limit          int    `json:"limit"`
				IncludeRewound bool   `json:"include_rewound"`
				// BeforeSeq pages backwards (feature
				// conversation_list_before): the limit items before it,
				// with their turns and approvals.
				BeforeSeq int64 `json:"before_seq"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			if p.BeforeSeq > 0 {
				if p.AfterSeq > 0 {
					return nil, jsonrpc.InvalidParams("after_seq and before_seq are exclusive")
				}
				if p.SessionID == "" {
					return nil, jsonrpc.InvalidParams("session_id is required")
				}
				return s.conversationListBefore(ctx, p.SessionID, p.BeforeSeq, p.Limit, p.IncludeRewound)
			}
			return conversationItems(ctx, app, p.SessionID, p.AfterSeq, p.Limit, p.IncludeRewound)
		}},
		{Method: methods.ConversationGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ItemID string `json:"item_id"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			it, err := app.ConversationGet(ctx, p.ItemID)
			if err != nil {
				return nil, appErr(err)
			}
			return dto.FromItem(it), nil
		}},
		{Method: methods.ConversationHistory, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID      string `json:"session_id"`
				IncludeRewound bool   `json:"include_rewound"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			return conversationItems(ctx, app, p.SessionID, 0, 0, p.IncludeRewound)
		}},

		// --- events ---
		{Method: methods.EventsSubscribe, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string   `json:"session_id"`
				Cursor    int64    `json:"cursor"`
				Buffer    int      `json:"buffer"`
				Accept    []string `json:"accept"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			ci := connFrom(ctx)
			if ci != nil {
				ci.acceptCompact(p.Accept)
			}
			if ci == nil {
				// HTTP transport: no live push; return the current page and
				// cursor so clients can poll events.replay (documented).
				envs, latest, err := s.replayPage(ctx, p.SessionID, p.Cursor, 256)
				if err != nil {
					return nil, err
				}
				return map[string]any{"subscription_id": uint64(0), "events": envs, "cursor": latest}, nil
			}
			subID, cursor, err := s.subscribe(ctx, ci, p.SessionID, p.Cursor, p.Buffer, p.Accept...)
			if err != nil {
				return nil, appErr(err)
			}
			return map[string]any{"subscription_id": subID, "cursor": cursor}, nil
		}},
		{Method: methods.EventsUnsubscribe, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SubscriptionID uint64 `json:"subscription_id"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			ci := connFrom(ctx)
			if ci == nil {
				return nil, jsonrpc.InvalidParams("subscriptions require a streaming transport")
			}
			if !ci.unsubscribe(p.SubscriptionID) {
				return nil, jsonrpc.NotFound("unknown subscription")
			}
			return map[string]any{"unsubscribed": true}, nil
		}},
		{Method: methods.EventsReplay, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string   `json:"session_id"`
				After     int64    `json:"after"`
				Limit     int      `json:"limit"`
				Types     []string `json:"types"`
				// Records asks for the inline records of the events
				// (event_records_inline), as live frames carry them.
				Records bool `json:"records"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			envs, latest, rerr := s.replayPage(ctx, p.SessionID, p.After, p.Limit, p.Types...)
			if rerr != nil {
				return nil, rerr
			}
			// events.replay returns raw envelopes (client-side gap detection
			// relies on the sequence field).
			list := make([]events.Envelope, 0, len(envs))
			for _, f := range envs {
				env := f.Envelope
				if p.Records {
					env = s.withRecord(ctx, env)
				}
				list = append(list, env)
			}
			return map[string]any{"events": list, "cursor": latest}, nil
		}},
		{Method: methods.EventsLatest, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			p, perr := sessionParams(params)
			if perr != nil {
				return nil, perr
			}
			seq, exists, err := app.EventsLatest(ctx, p.SessionID)
			if err != nil {
				return nil, jsonrpc.InternalError(err.Error())
			}
			return map[string]any{"sequence": seq, "exists": exists}, nil
		}},

		// permission.list/get/approve/deny: routes_permissions.go.

		// --- workers ---
		{Method: methods.WorkerList, Handler: func(ctx context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
			list, err := app.WorkersList(ctx)
			if err != nil {
				return nil, jsonrpc.InternalError(err.Error())
			}
			return map[string]any{"workers": dto.FromWorkers(list)}, nil
		}},
		{Method: methods.WorkerGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				WorkerID string `json:"worker_id"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			w, err := app.WorkerGet(ctx, p.WorkerID)
			if err != nil {
				return nil, appErr(err)
			}
			return dto.FromWorker(w), nil
		}},
		// worker.cancel stops a turn's execution: it needs the same
		// controller attachment as turn.cancel (previously unauthenticated
		// at the attachment level).
		{Method: methods.WorkerCancel, Role: ctl, Session: SessionFromExecution, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ExecutionID string `json:"execution_id"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			ok, err := app.ExecutionCancel(ctx, p.ExecutionID)
			if err != nil {
				return nil, jsonrpc.InternalError(err.Error())
			}
			return map[string]any{"cancelled": ok}, nil
		}},

		// --- tools ---
		{Method: methods.ToolsList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			_ = json.Unmarshal(params, &p)
			if p.SessionID != "" {
				return map[string]any{"tools": dto.FromToolDefs(app.SessionToolsListing(ctx, p.SessionID))}, nil
			}
			return map[string]any{"tools": dto.FromToolDefs(app.ToolsDefinitions())}, nil
		}},
		{Method: methods.ToolsGet, Handler: func(_ context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			d, ok := app.ToolDefinition(p.Name)
			if !ok {
				return nil, jsonrpc.NotFound("unknown tool " + p.Name)
			}
			return dto.FromToolDef(d), nil
		}},

		// --- runtime ---
		{Method: methods.RuntimeHealth, Handler: func(ctx context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
			h, err := app.RuntimeHealth(ctx)
			if err != nil {
				return nil, jsonrpc.InternalError(err.Error())
			}
			return h, nil
		}},
		{Method: methods.RuntimeStatus, Handler: func(ctx context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
			st, err := app.RuntimeStatus(ctx)
			if err != nil {
				return nil, jsonrpc.InternalError(err.Error())
			}
			return st, nil
		}},
		// runtime.shutdown flags the daemon; the daemon main loop observes
		// Services.ShutdownRequested and runs the graceful stop (B17).
		{Method: methods.RuntimeShutdown, Transport: adm, Handler: func(ctx context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
			app.Shutdown()
			return map[string]any{"shutting_down": true}, nil
		}},
		{Method: methods.RuntimeCapabilities, Handler: func(_ context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
			return map[string]any{
				"protocol_version": methods.ProtocolVersion,
				"version":          version.String(),
				"methods":          s.reg.Names(),
				"transports":       s.transports(),
				"roles":            []string{"observer", "controller", "approver", "admin"},
				"permission_modes": app.PermissionModes(),
				"effort_levels":    app.EffortLevels(),
				"features":         s.features(),
				"runtime":          runtimeInfo(s.cfg),
				"sandbox":          app.SandboxCapability(), // availability and missing dependencies (docs/protocol/sandbox.md)
			}, nil
		}},
	}
	return routes
}

// clientOf names the requesting client for audit fields.
func clientOf(ctx context.Context) string {
	if ci := connFrom(ctx); ci != nil {
		return ci.ClientID()
	}
	return "approver"
}

// sessionParams decodes {session_id, limit?} params.
func sessionParams(params json.RawMessage) (*struct {
	SessionID string `json:"session_id"`
	Limit     int    `json:"limit"`
}, *jsonrpc.Error) {
	var p struct {
		SessionID string `json:"session_id"`
		Limit     int    `json:"limit"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, jsonrpc.InvalidParams(err.Error())
	}
	if p.SessionID == "" {
		return nil, jsonrpc.InvalidParams("session_id is required")
	}
	return &p, nil
}

// appErr maps application errors onto protocol errors.
func appErr(err error) *jsonrpc.Error {
	var coded *application.CodedError
	if errors.As(err, &coded) {
		return &jsonrpc.Error{Code: coded.Code, Message: coded.Message, Data: coded.Data}
	}
	switch {
	case errors.Is(err, application.ErrNotFound):
		return jsonrpc.NotFound(err.Error())
	case errors.Is(err, application.ErrConflict):
		return jsonrpc.Conflict(err.Error())
	case errors.Is(err, application.ErrInvalidConfig):
		return jsonrpc.InvalidParams(err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return jsonrpc.Timeout(err.Error())
	case errors.Is(err, context.Canceled):
		return jsonrpc.InternalError(err.Error())
	default:
		return jsonrpc.InternalError(err.Error())
	}
}

// transportRole resolves the connection's transport role.
func transportRole(ci *ConnInfo) attachment.Role {
	if ci == nil {
		return attachment.Observer
	}
	return ci.Role()
}

// conversationItems lists items for conversation.list/history. Items
// hidden by session.rewind are left out unless includeRewound; then they
// carry "rewound": true.
func conversationItems(ctx context.Context, app *application.Services, sessionID string, afterSeq int64, limit int, includeRewound bool) (any, *jsonrpc.Error) {
	rows, err := app.ConversationListWith(ctx, sessionID, afterSeq, limit, includeRewound)
	if err != nil {
		return nil, jsonrpc.InternalError(err.Error())
	}
	return map[string]any{"items": historyItems(rows)}, nil
}

// historyItem is an item of conversation.list and conversation.history.
type historyItem struct {
	*dto.Item
	Rewound bool `json:"rewound,omitempty"`
}

// historyItems renders items in the conversation.list form.
func historyItems(rows []*sqlite.HistoryItem) []historyItem {
	out := make([]historyItem, 0, len(rows))
	for _, r := range rows {
		it := r.Item
		out = append(out, historyItem{Item: dto.FromItem(&it), Rewound: r.RewoundAt != nil})
	}
	return out
}

// cancel_drops_prompt: turn.cancel {restore_prompt} takes a user's turn
// that produced nothing out of the conversation (session.rewound with
// reason "cancelled_before_output").
func init() {
	RegisterFeatures(application.FeatureCancelDropsPrompt, application.FeatureStopRecords, application.FeatureApprovalNotes,
		application.FeatureCancelPutBack, application.FeatureModelRequesting, application.FeatureModelRequestingTook, application.FeatureQueueJoinedNamed,
		event.FeatureKeyHelperFailed, application.FeatureTurnMaxTurns)
}

// otherClientAttached reports whether a client other than clientID is
// attached to the session.
func otherClientAttached(ctx context.Context, app *application.Services, sessionID, clientID string) bool {
	atts, err := app.SessionAttachments(ctx, sessionID)
	if err != nil {
		return true
	}
	for _, a := range atts {
		if a.ClientID != clientID {
			return true
		}
	}
	return false
}

// sessionFacts is a session.list entry with the facts of
// session.list {facts: true} (feature session_list_facts): what Claude
// Code's /resume picker reads from a transcript's head and its file.
type sessionFacts struct {
	*dto.Session
	// HasPrompt: the session has a user message. Without one there is
	// nothing to resume in it.
	HasPrompt bool `json:"has_prompt"`
	// FirstPrompt is the text of the first user message, cut to a few
	// hundred characters.
	FirstPrompt string `json:"first_prompt,omitempty"`
	// SizeBytes is the size of the session's transcript file (absent
	// when the daemon keeps none).
	SizeBytes *int64 `json:"size_bytes,omitempty"`
	// GitBranch is the branch the session's transcript last names
	// (absent outside a repository).
	GitBranch string `json:"git_branch,omitempty"`
}

// transcriptSizer is the home store's part of the facts.
type transcriptSizer interface {
	TranscriptSize(ctx context.Context, sessionID string) (int64, bool)
	TranscriptBranch(ctx context.Context, sessionID string) string
}

func sessionsWithFacts(ctx context.Context, app *application.Services, list []*session.Session) []sessionFacts {
	sizer, _ := app.Module("homestore").(transcriptSizer)
	out := make([]sessionFacts, 0, len(list))
	for _, sess := range list {
		f := sessionFacts{Session: dto.FromSession(sess)}
		if text, ok := app.SessionFirstPrompt(ctx, sess.ID); ok {
			f.FirstPrompt, f.HasPrompt = text, true
		}
		if sizer != nil {
			if n, ok := sizer.TranscriptSize(ctx, sess.ID); ok {
				f.SizeBytes = &n
				f.GitBranch = sizer.TranscriptBranch(ctx, sess.ID)
			}
		}
		out = append(out, f)
	}
	return out
}

// TurnSubmitTimeout bounds turn.submit: the application's bound of a
// turn's start (ten seconds and the turn-start hooks) and a margin.
// Clients wait a little longer (daemonlink.SubmitTimeout).
var TurnSubmitTimeout = application.TurnStartHookTimeout + 20*time.Second
