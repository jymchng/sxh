package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/settings"
)

// session.open (PERF-BOOT-10, docs/protocol.md "session.open"): a
// launch's chain of requests in one. The client sends the requests it
// would have sent one after the other (steps: create or resume, attach,
// launch environment, Code Mode, snapshot, settings) and the reads its
// first screen makes (reads); the server runs each through Handle, the
// same route with the same authorization and the same answer as when it
// is sent alone, so nothing is computed differently. Steps run in order
// and stop at the first error (or at a step whose answer matches its
// stop_if: a question the client must ask first). Reads run after the
// steps, at once (PERF-BOOT-12), each answered by a session.open.read
// notification as soon as it is done, so a slow read never holds back
// the answer or the first frame (PERF-BOOT-13). Only read-lane routes may
// be reads.

// FeatureSessionOpen advertises session.open.
const FeatureSessionOpen = "session_open"

func init() {
	RegisterRoutes("open", openRoutes)
	RegisterFeatures(FeatureSessionOpen)
}

// SessionPlaceholder in a step's or read's params stands for the
// session of the open: params.session_id, or the session a step
// created (session.create, session.fork, session.create_worktree).
const SessionPlaceholder = "$session"

// maxOpenCalls bounds the steps and the reads of one session.open.
const maxOpenCalls = 64

// openCall is one step or read of a session.open.
type openCall struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
	// View "values" answers settings.get with the values only: each
	// entry without its catalogue text (description, type, enum,
	// status, note) (PERF-BOOT-06).
	View string `json:"view,omitempty"`
	// StopIf ends the steps after this one when every member it names
	// has that value in the step's answer (Code Mode's "opt_in": the
	// client asks first and opens again with the answer).
	StopIf map[string]any `json:"stop_if,omitempty"`
	// Optional: an error of this step does not end the steps (a
	// start-up read that changes something, so it is no read: the
	// client takes its answer, error or not).
	Optional bool `json:"optional,omitempty"`
}

// openStepResult is the answer of one step.
type openStepResult struct {
	Method string         `json:"method"`
	Result any            `json:"result,omitempty"`
	Error  *jsonrpc.Error `json:"error,omitempty"`
}

// openRead is the session.open.read notification of one read.
type openRead struct {
	OpenID string         `json:"open_id"`
	Index  int            `json:"index"`
	Method string         `json:"method"`
	Result any            `json:"result,omitempty"`
	Error  *jsonrpc.Error `json:"error,omitempty"`
}

func openRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.SessionOpen, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				OpenID    string     `json:"open_id"`
				SessionID string     `json:"session_id"`
				Steps     []openCall `json:"steps"`
				Reads     []openCall `json:"reads"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if len(p.Steps) > maxOpenCalls || len(p.Reads) > maxOpenCalls {
				return nil, jsonrpc.InvalidParams(fmt.Sprintf("at most %d steps and %d reads", maxOpenCalls, maxOpenCalls))
			}
			if len(p.Reads) > 0 && p.OpenID == "" {
				return nil, jsonrpc.InvalidParams("open_id is required with reads")
			}
			ci := connFrom(ctx)
			if len(p.Reads) > 0 && ci == nil {
				return nil, jsonrpc.InvalidParams("reads need a streaming connection (their answers are notifications)")
			}
			for i, c := range append(append([]openCall(nil), p.Steps...), p.Reads...) {
				if c.Method == "" || c.Method == methods.SessionOpen {
					return nil, jsonrpc.InvalidParams(fmt.Sprintf("call %d: a method other than session.open is required", i))
				}
			}
			for i, c := range p.Reads {
				spec, ok := s.specs[c.Method]
				if ok && spec.Lane() != LaneRead {
					return nil, jsonrpc.InvalidParams(fmt.Sprintf("read %d: %s is not a read", i, c.Method))
				}
			}
			sid := p.SessionID
			steps := make([]openStepResult, 0, len(p.Steps))
			stopped := false
			for _, c := range p.Steps {
				res, rerr := s.openCall(ctx, ci, c, sid)
				steps = append(steps, openStepResult{Method: c.Method, Result: res, Error: rerr})
				if rerr != nil {
					if c.Optional {
						continue
					}
					stopped = true
					break
				}
				if sid == "" {
					sid = createdSession(c.Method, res)
				}
				if stopIf(c.StopIf, res) {
					stopped = true
					break
				}
			}
			out := map[string]any{"session_id": sid, "steps": steps}
			if stopped {
				out["stopped"] = true
			}
			if len(p.Reads) > 0 && !stopped {
				s.openReads(ctx, ci, p.OpenID, p.Reads, sid)
				out["reads"] = len(p.Reads)
			}
			return out, nil
		}},
	}
}

// openCall runs one step or read through Handle.
func (s *Server) openCall(ctx context.Context, ci *ConnInfo, c openCall, sid string) (any, *jsonrpc.Error) {
	params, err := withSession(c.Params, sid)
	if err != nil {
		return nil, jsonrpc.InvalidParams(c.Method + ": " + err.Error())
	}
	resp := s.Handle(ctx, ci, &jsonrpc.Request{JSONRPC: jsonrpc.Version, ID: json.RawMessage("0"), Method: c.Method, Params: params})
	if resp == nil {
		return nil, nil
	}
	if resp.Error != nil {
		return nil, resp.Error
	}
	if c.View == "values" && c.Method == methods.SettingsGet {
		if v, ok := resp.Result.(*dto.SettingsView); ok {
			return settingsValues(v), nil
		}
	}
	return resp.Result, nil
}

// openReads runs the reads at once, after the steps, on the
// connection's context (the open's answer does not wait for them), and
// sends each answer as a session.open.read notification. Like the read
// lane, at most MaxReadsPerConn run at a time.
func (s *Server) openReads(ctx context.Context, ci *ConnInfo, openID string, reads []openCall, sid string) {
	rctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := func() bool { return false }
	if ci.ctx != nil {
		stop = context.AfterFunc(ci.ctx, cancel)
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, MaxReadsPerConn)
	for i, c := range reads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			res, rerr := s.openCall(rctx, ci, c, sid)
			raw, err := jsonrpc.NewNotification(methods.NotifySessionOpenRead, openRead{OpenID: openID, Index: i, Method: c.Method, Result: res, Error: rerr})
			if err != nil {
				raw, _ = jsonrpc.NewNotification(methods.NotifySessionOpenRead, openRead{OpenID: openID, Index: i, Method: c.Method,
					Error: jsonrpc.InternalError("encode " + c.Method + ": " + err.Error())})
			}
			// Not droppable: the client waits for every read it asked.
			ci.Send(raw, events.KindDurable)
		}()
	}
	go func() {
		wg.Wait()
		stop()
		cancel()
	}()
}

// withSession replaces SessionPlaceholder values at the top level of
// params with sid.
func withSession(params json.RawMessage, sid string) (json.RawMessage, error) {
	if len(params) == 0 {
		return json.RawMessage("{}"), nil
	}
	if !bytes.Contains(params, []byte(SessionPlaceholder)) {
		return params, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(params, &m); err != nil {
		return nil, err
	}
	quoted := strconv.Quote(SessionPlaceholder)
	for k, v := range m {
		if string(v) == quoted {
			if sid == "" {
				return nil, fmt.Errorf("%s names no session yet", SessionPlaceholder)
			}
			m[k], _ = json.Marshal(sid)
		}
	}
	return json.Marshal(m)
}

// createdSession is the session a step created, "" for other steps.
func createdSession(method string, res any) string {
	switch method {
	case methods.SessionCreate, methods.SessionFork, methods.SessionCreateWorktree:
	default:
		return ""
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return ""
	}
	var r struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &r)
	return r.ID
}

// stopIf reports whether every member of cond has its value in res.
func stopIf(cond map[string]any, res any) bool {
	if len(cond) == 0 || res == nil {
		return false
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return false
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	for k, want := range cond {
		if fmt.Sprint(m[k]) != fmt.Sprint(want) {
			return false
		}
	}
	return true
}

// settingsValuesEntry is a settings.get entry without its catalogue.
type settingsValuesEntry struct {
	Key      string         `json:"key"`
	Set      bool           `json:"set,omitempty"`
	Value    any            `json:"value,omitempty"`
	Scope    string         `json:"scope,omitempty"`
	ByScope  map[string]any `json:"by_scope,omitempty"`
	Redacted bool           `json:"redacted,omitempty"`
}

// settingsValuesView is settings.get's answer with values only
// (PERF-BOOT-06): every member but the entries' catalogue text.
type settingsValuesView struct {
	View             string                     `json:"view"`
	SessionID        string                     `json:"session_id,omitempty"`
	WorkspacePath    string                     `json:"workspace_path"`
	Trusted          bool                       `json:"trusted"`
	Profile          string                     `json:"profile"`
	Sources          []string                   `json:"sources"`
	Precedence       []string                   `json:"precedence"`
	Scopes           []dto.SettingsScope        `json:"scopes"`
	Settings         []settingsValuesEntry      `json:"settings"`
	Diagnostics      []settings.Diagnostic      `json:"diagnostics"`
	ValidationErrors []settings.ValidationError `json:"validation_errors"`
	ToolAliases      map[string][]string        `json:"tool_aliases"`
}

func settingsValues(v *dto.SettingsView) *settingsValuesView {
	out := &settingsValuesView{View: "values", SessionID: v.SessionID, WorkspacePath: v.WorkspacePath, Trusted: v.Trusted,
		Profile: v.Profile, Sources: v.Sources, Precedence: v.Precedence, Scopes: v.Scopes,
		Settings: make([]settingsValuesEntry, 0, len(v.Settings)), Diagnostics: v.Diagnostics,
		ValidationErrors: v.ValidationErrors, ToolAliases: v.ToolAliases}
	for _, e := range v.Settings {
		ve := settingsValuesEntry{Key: e.Key, Set: e.Set, Scope: e.Scope, Redacted: e.Redacted}
		if e.Set {
			ve.Value = e.Value
		}
		if len(e.ByScope) > 0 {
			ve.ByScope = e.ByScope
		}
		out.Settings = append(out.Settings, ve)
	}
	return out
}
