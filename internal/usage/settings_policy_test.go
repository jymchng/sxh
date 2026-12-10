package usage_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/usage"
	"github.com/sxh-io/sxh/pkg/client"
)

// fallbackModel, alwaysThinkingEnabled and modelPicker as Claude Code
// 2.1.337 applies them (CONF-70..72).

func (e *env) sessionSettings(t *testing.T, settings map[string]any) {
	t.Helper()
	ctx := context.Background()
	if _, err := e.c.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Settings: settings}); err != nil {
		t.Fatal(err)
	}
}

func fallbackEvents(t *testing.T, e *env) []map[string]any {
	var out []map[string]any
	for _, raw := range e.events(t, "model.fallback") {
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		out = append(out, m)
	}
	return out
}

func TestFallbackModelSettingChain(t *testing.T) {
	e := start(t, fakeModels)
	e.sessionSettings(t, map[string]any{"fallbackModel": []string{"fake-plain", "sxh-fake-1", "fake/fake-think"}})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{MatchModel: "^sxh-fake-1$", Steps: []fake.ScriptStep{{Error: &fake.ErrorSpec{Kind: "overloaded", Retryable: true}}}, Then: "repeat_last"},
		{MatchModel: "^fake-plain$", Steps: []fake.ScriptStep{{Error: &fake.ErrorSpec{Kind: "bad_request", Message: "model fake-plain not found"}}}, Then: "repeat_last"},
		{MatchModel: "^fake-think$", Steps: []fake.ScriptStep{{Text: []string{"served by {{model}}"}}}},
	}})
	tr := e.runTurn(t, "hello", client.SubmitOptions{})
	got, _ := e.d.App.TurnGet(context.Background(), e.sid, tr.ID)
	if got.Status.String() != "COMPLETED" || got.Result != "served by fake-think" {
		t.Fatalf("turn = %s %q %q", got.Status, got.Result, got.Error)
	}
	fbs := fallbackEvents(t, e)
	if len(fbs) != 2 {
		t.Fatalf("fallback events %v", fbs)
	}
	if fbs[0]["notice"] != "Switched to fake-plain due to high demand for sxh-fake-1" || fbs[0]["fallback_reason"] != "overloaded" {
		t.Fatalf("first switch %v", fbs[0])
	}
	if fbs[1]["notice"] != "Switched to fake-think because fake-plain is not available (model fake-plain not found)" || fbs[1]["fallback_reason"] != "model_not_found" {
		t.Fatalf("second switch %v", fbs[1])
	}
	// The primary itself in the list is skipped; usage goes to the model
	// that answered.
	for _, raw := range e.events(t, "usage.recorded") {
		var u client.UsageRecordedEvent
		_ = json.Unmarshal(raw, &u)
		if u.Model != "fake-think" {
			t.Fatalf("usage = %+v", u)
		}
	}
}

func TestFallbackModelSkipsDeniedModels(t *testing.T) {
	e := start(t, fakeModels)
	e.sessionSettings(t, map[string]any{"fallbackModel": []string{"fake-backup", "default"}, "availableModels": []string{"sxh-fake-1"}})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{MatchModel: "^sxh-fake-1$", Steps: []fake.ScriptStep{{Error: &fake.ErrorSpec{Kind: "overloaded", Retryable: true}}}, Then: "repeat_last"},
		{MatchModel: ".", Steps: []fake.ScriptStep{{Text: []string{"served by {{model}}"}}}},
	}})
	tr := e.runTurn(t, "hello", client.SubmitOptions{})
	if tr.Status != "FAILED" {
		t.Fatalf("turn = %+v (fake-backup is outside availableModels, default is the primary)", tr)
	}
	if n := len(fallbackEvents(t, e)); n != 0 {
		t.Fatalf("fallback events %d", n)
	}
}

func TestAlwaysThinkingEnabled(t *testing.T) {
	e := start(t, fakeModels)
	ctx := context.Background()
	model := "fake-think"
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: &model}); err != nil {
		t.Fatal(err)
	}
	f := e.d.Fake()
	f.SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}}})
	e.runTurn(t, "one", client.SubmitOptions{})
	reqs := f.Requests()
	if r := reqs[len(reqs)-1]; !r.ThinkingAlways || r.Thinking == providers.ThinkingDisabled {
		t.Fatalf("default: thinking %q always %v", r.Thinking, r.ThinkingAlways)
	}
	e.sessionSettings(t, map[string]any{"alwaysThinkingEnabled": false})
	e.runTurn(t, "two", client.SubmitOptions{})
	reqs = f.Requests()
	if r := reqs[len(reqs)-1]; r.Thinking != providers.ThinkingDisabled || r.ThinkingAlways {
		t.Fatalf("off: thinking %q always %v", r.Thinking, r.ThinkingAlways)
	}
	// CONF-179: showThinkingSummaries false (Claude Code's default)
	// keeps reasoning without its summary; true asks for the summary
	// (the Anthropic adapter's display: anthropic/betas.go).
	e.sessionSettings(t, map[string]any{"alwaysThinkingEnabled": true, "showThinkingSummaries": false})
	e.runTurn(t, "three", client.SubmitOptions{})
	reqs = f.Requests()
	if r := reqs[len(reqs)-1]; !r.ThinkingAlways || r.ThinkingSummaries || r.ThinkingDisplay != "" || !r.Interactive {
		t.Fatalf("no summaries: always %v summaries %v display %q interactive %v", r.ThinkingAlways, r.ThinkingSummaries, r.ThinkingDisplay, r.Interactive)
	}
	e.sessionSettings(t, map[string]any{"showThinkingSummaries": true})
	e.runTurn(t, "four", client.SubmitOptions{})
	reqs = f.Requests()
	if r := reqs[len(reqs)-1]; !r.ThinkingSummaries {
		t.Fatalf("summaries: %+v", r.ThinkingSummaries)
	}
}

func TestModelPickerShapesModelList(t *testing.T) {
	e := start(t, fakeModels)
	ctx := context.Background()
	m := usage.FromServices(e.d.App)
	e.sessionSettings(t, map[string]any{"modelPicker": map[string]any{"options": []any{
		map[string]any{"model": "fake-plain", "label": "Plain", "description": "No frills"},
		map[string]any{"model": "fake-backup", "label": "Backup"},
	}}, "availableModels": []string{"sxh-fake-1", "fake-think", "fake-plain"}})
	l, err := m.ModelList(ctx, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, md := range l.Models {
		names = append(names, md.Model+"="+md.Display)
	}
	want := []string{"sxh-fake-1=Fake One", "fake-think=", "fake-plain=Plain"}
	if len(names) != len(want) {
		t.Fatalf("models %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("models %v, want %v", names, want)
		}
	}
	if l.Picker == nil || len(l.Picker.Options) != 1 || l.Picker.Options[0].Resolved != "fake-plain" || l.Models[2].Description != "No frills" {
		t.Fatalf("picker %+v", l.Picker)
	}
	e.sessionSettings(t, map[string]any{"modelPicker": map[string]any{"replaceBuiltInOptions": true, "options": []any{
		map[string]any{"model": "fake-think", "label": "Thinker"},
	}}})
	l, _ = m.ModelList(ctx, e.sid)
	if len(l.Models) != 2 || l.Models[0].Model != "sxh-fake-1" || l.Models[1].Display != "Thinker" || !l.Picker.ReplaceBuiltIn {
		t.Fatalf("replace: %+v", l.Models)
	}
}

// --managed-settings reaches the session's settings through
// session.configure {managed_settings} (CONF-73); a restricted model is
// refused with Claude Code's text and its print-mode line (CONF-74).
func TestManagedSettingsSessionKey(t *testing.T) {
	e := start(t, fakeModels)
	ctx := context.Background()
	if _, err := e.c.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": e.sid,
		"managed_settings": map[string]any{"availableModels": []string{"fake-think"}, "model": "ignored"}}, &out); err != nil {
		t.Fatal(err)
	}
	snap, err := e.d.App.SettingsForSession(ctx, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.Strings("availableModels"); len(got) != 1 || got[0] != "fake-think" {
		t.Fatalf("availableModels %v", got)
	}
	if m, _ := snap.String("model"); m != "" {
		t.Fatalf("model is not restrictive: %q", m)
	}
	model := "fake-plain"
	_, err = e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: &model})
	var re *client.RPCError
	if !errors.As(err, &re) || re.Code != -32602 || re.Message != "Model 'fake-plain' is not available. Your organization restricts model selection." ||
		re.Data != `Model "fake-plain" is restricted by your organization's settings. Using sxh-fake-1 instead.` {
		t.Fatalf("refusal: %#v", err)
	}
}

// CFG-10: model.list reports the session's effective effort and where it
// comes from (setting, per-model setting, session pick, cap).
func TestModelListEffortSource(t *testing.T) {
	e := start(t, fakeModels)
	ctx := context.Background()
	m := usage.FromServices(e.d.App)
	check := func(step, level, source string) {
		t.Helper()
		l, err := m.ModelList(ctx, e.sid)
		if err != nil {
			t.Fatal(err)
		}
		if l.Session == nil || l.Session.EffortLevel != level || l.Session.EffortSource != source {
			t.Fatalf("%s: %+v, want %q from %q", step, l.Session, level, source)
		}
	}
	check("nothing set", "", "")
	e.sessionSettings(t, map[string]any{"effortLevel": "medium"})
	check("effortLevel", "medium", "setting")
	e.sessionSettings(t, map[string]any{"effortLevel": "medium", "modelSettings": map[string]any{"sxh-fake-1": map[string]any{"effortLevel": "low"}}})
	check("per model", "low", "model_setting")
	high := "high"
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Effort: &high}); err != nil {
		t.Fatal(err)
	}
	check("session pick", "high", "session")
	e.sessionSettings(t, map[string]any{"maxEffortLevel": "medium"})
	check("cap", "medium", "cap")
}

// lockedEffortLevel (Claude Code 2.1.340): read from the managed
// settings only; it applies instead of the session's pick, and
// model.list names it as the source ("locked").
func TestLockedEffortLevel(t *testing.T) {
	dir := t.TempDir()
	managed := filepath.Join(dir, "managed-settings.json")
	if err := os.WriteFile(managed, []byte(`{"lockedEffortLevel": "low"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(settings.EnvManagedFile, managed)
	e := start(t, fakeModels)
	ctx := context.Background()
	m := usage.FromServices(e.d.App)
	high := "high"
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("fake-think"), Effort: &high}); err != nil {
		t.Fatal(err)
	}
	// A value in another file is ignored.
	e.sessionSettings(t, map[string]any{"lockedEffortLevel": "medium"})
	l, err := m.ModelList(ctx, e.sid)
	if err != nil || l.Session.EffortLevel != "low" || l.Session.EffortSource != "locked" {
		t.Fatalf("managed lock: %+v %v", l.Session, err)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{MatchModel: ".", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}}}})
	e.runTurn(t, "hello", client.SubmitOptions{})
	reqs := e.d.Fake().Requests()
	if len(reqs) == 0 || reqs[len(reqs)-1].Effort != "low" {
		t.Fatalf("requests %+v", reqs)
	}
}
