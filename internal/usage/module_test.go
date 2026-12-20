package usage_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

func boolp(b bool) *bool      { return &b }
func f64p(f float64) *float64 { return &f }
func pricing(in, out float64) *config.ModelPricing {
	return &config.ModelPricing{InputPerMTok: in, OutputPerMTok: out, CacheReadPerMTok: f64p(in / 10)}
}

// fakeModels configures the fake provider with a priced default model
// (alias "fast"), an effort-capable unpriced model, and a fallback.
func fakeModels(c *config.Config) {
	p := c.Providers.Registry["fake"]
	p.Models = []config.ModelConfig{
		{ID: "sxh-fake-1", Display: "Fake One", Aliases: []string{"fast"}, ContextWindow: 200000, MaxOutput: 8192,
			SupportsEffort: boolp(true), Pricing: pricing(3, 15)},
		{ID: "fake-think", SupportsEffort: boolp(true), SupportsThinking: boolp(true)},
		{ID: "fake-plain"},
		{ID: "fake-backup", Pricing: &config.ModelPricing{InputPerMTok: 1, OutputPerMTok: 5, Multiplier: f64p(0.8)}},
	}
	p.FallbackModel = "fake-backup"
	p.EffortMap = map[string]string{"xhigh": "high"}
	c.Providers.Registry["fake"] = p
}

type env struct {
	d    *daemontest.Daemon
	c    *client.Client
	sid  string
	wait time.Duration // runTurn deadline (default 15s)
}

func start(t *testing.T, configure func(*config.Config)) *env {
	t.Helper()
	d := daemontest.Start(t, daemontest.Options{Configure: configure})
	c := d.Client(t)
	ctx := context.Background()
	created, err := c.SessionCreate(ctx, "u", filepath.Join(d.Dir, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := c.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	return &env{d: d, c: c, sid: sid}
}

func rpcCode(err error) int {
	var re *client.RPCError
	if errors.As(err, &re) {
		return re.Code
	}
	return 0
}

// runTurn submits and waits for the turn to finish, returning it.
func (e *env) runTurn(t *testing.T, input string, opts client.SubmitOptions) *client.Turn {
	t.Helper()
	ctx := context.Background()
	tr, err := e.c.TurnSubmitWith(ctx, e.sid, input, opts)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	wait := e.wait
	if wait == 0 {
		wait = 15 * time.Second
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		got, err := e.d.App.TurnGet(ctx, e.sid, tr.ID)
		if err == nil && got.Status.Terminal() {
			var out client.Turn
			b, _ := json.Marshal(map[string]any{"id": got.ID, "status": got.Status.String(), "error": got.Error, "result": got.Result})
			_ = json.Unmarshal(b, &out)
			return &out
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("turn %s did not finish", tr.ID)
	return nil
}

// events replays the session's durable events of one type.
func (e *env) events(t *testing.T, typ string) []json.RawMessage {
	t.Helper()
	envs, err := e.d.App.EventsReplay(context.Background(), e.sid, 0, 0, []string{typ})
	if err != nil {
		t.Fatal(err)
	}
	out := make([]json.RawMessage, 0, len(envs))
	for _, env := range envs {
		out = append(out, env.Payload)
	}
	return out
}

func TestModelListFromConfig(t *testing.T) {
	e := start(t, fakeModels)
	ctx := context.Background()
	l, err := e.c.ModelList(ctx, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	if l.Default != (client.ModelRef{Provider: "fake", Model: "sxh-fake-1"}) {
		t.Fatalf("default = %+v", l.Default)
	}
	if strings.Join(l.EffortLevels, ",") != "low,medium,high,xhigh,max" {
		t.Fatalf("effort levels = %v", l.EffortLevels)
	}
	if len(l.Models) != 4 {
		t.Fatalf("models = %+v", l.Models)
	}
	m, ok := l.Find("fake", "fast")
	if !ok || m.Model != "sxh-fake-1" || !m.Default || !m.Priced || m.ContextWindow != 200000 ||
		m.Pricing == nil || m.Pricing.CacheReadPerMTok != 0.3 || m.Pricing.CacheWritePerMTok != 3 || m.Source != "config" ||
		len(m.EffortLevels) != 5 {
		t.Fatalf("sxh-fake-1 = %+v (pricing %+v)", m, m.Pricing)
	}
	if b, _ := l.Find("fake", "fake-backup"); b.Pricing == nil || b.Pricing.Multiplier == nil || *b.Pricing.Multiplier != 0.8 ||
		m.Pricing.Multiplier != nil {
		t.Fatalf("pricing multiplier: backup %+v, default %+v", b.Pricing, m.Pricing)
	}
	if p, _ := l.Find("fake", "fake-plain"); p.SupportsEffort || p.Priced || p.EffortLevels != nil || p.Default {
		t.Fatalf("fake-plain = %+v", p)
	}
	if len(l.Providers) != 1 || !l.Providers[0].Authoritative || l.Providers[0].FallbackModel == nil ||
		*l.Providers[0].FallbackModel != (client.ModelRef{Provider: "fake", Model: "fake-backup"}) {
		t.Fatalf("providers = %+v", l.Providers)
	}
	if s := l.Session; s == nil || s.Model != "sxh-fake-1" || !s.EffortApplies || !s.Priced || s.ContextWindow != 200000 {
		t.Fatalf("session = %+v", l.Session)
	}

	// An alias is reported with its canonical id; no session = no field.
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("fast"), Effort: client.String("high")}); err != nil {
		t.Fatal(err)
	}
	l, _ = e.c.ModelList(ctx, e.sid)
	if s := l.Session; s.Model != "sxh-fake-1" || s.Configured != "fast" || s.Effort != "high" {
		t.Fatalf("session after alias = %+v", s)
	}
	if l, _ = e.c.ModelList(ctx, ""); l.Session != nil {
		t.Fatalf("session without session_id: %+v", l.Session)
	}
	if _, err := e.c.ModelList(ctx, "ses_missing"); !client.IsNotFound(err) {
		t.Fatalf("unknown session: %v", err)
	}
}

func TestModelListSingleModelFallback(t *testing.T) {
	e := start(t, nil)
	l, err := e.c.ModelList(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Models) != 1 || l.Models[0].Model != "sxh-fake-1" || l.Models[0].Source != "default" ||
		!l.Models[0].Default || l.Models[0].Priced {
		t.Fatalf("models = %+v", l.Models)
	}
	if l.Providers[0].Authoritative {
		t.Fatal("a single default model is not an authoritative list")
	}
	// Non-authoritative: any model name is accepted.
	if _, err := e.c.SessionConfigure(context.Background(), e.sid, client.ConfigureOptions{Model: client.String("anything-goes")}); err != nil {
		t.Fatalf("configure: %v", err)
	}
}

// gateway mimics an OpenAI-compatible /v1/models (LiteLLM shape).
func gateway(t *testing.T, hits *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		*hits++
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			w.WriteHeader(401)
			return
		}
		_, _ = io.WriteString(w, `{"data":[
			{"id":"gpt-6-luna","max_input_tokens":400000,"max_output_tokens":128000},
			{"id":"gpt-6-mini","max_input_tokens":200000},
			{"id":"embed-1"}]}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestModelListFromDiscovery(t *testing.T) {
	hits := 0
	srv := gateway(t, &hits)
	t.Setenv("SXH_TEST_GW_KEY", "sk-test")
	e := start(t, func(c *config.Config) {
		c.Providers.Registry["gw"] = config.ProviderConfig{
			Type: "openai", Model: "gpt-6-luna", BaseURL: srv.URL + "/v1", APIKeyEnv: "SXH_TEST_GW_KEY",
			DiscoverModels: true,
			Models:         []config.ModelConfig{{ID: "gpt-6-luna", Display: "Luna", Pricing: pricing(1.25, 10)}},
		}
	})
	ctx := context.Background()
	l, err := e.c.ModelList(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var gw []client.Model
	for _, m := range l.Models {
		if m.Provider == "gw" {
			gw = append(gw, m)
		}
	}
	if len(gw) != 3 {
		t.Fatalf("gw models = %+v", gw)
	}
	for _, p := range l.Providers {
		if want := map[string]string{"gw": srv.URL + "/v1", "fake": ""}[p.Name]; p.BaseURL != want {
			t.Fatalf("provider %s base_url = %q, want %q", p.Name, p.BaseURL, want)
		}
	}
	// Configured first (discovery completes the unset figures), then the
	// discovered ones by id.
	if gw[0].Model != "gpt-6-luna" || gw[0].Source != "config" || gw[0].Display != "Luna" ||
		gw[0].ContextWindow != 400000 || gw[0].MaxOutput != 128000 || !gw[0].Priced || !gw[0].SupportsEffort {
		t.Fatalf("luna = %+v", gw[0])
	}
	if gw[1].Model != "embed-1" || gw[2].Model != "gpt-6-mini" || gw[2].Source != "discovery" ||
		gw[2].ContextWindow != 200000 || gw[2].Priced {
		t.Fatalf("discovered = %+v", gw[1:])
	}
	// Cached: a second listing does not refetch.
	if _, err := e.c.ModelList(ctx, ""); err != nil || hits != 1 {
		t.Fatalf("hits = %d (%v)", hits, err)
	}
	// Discovery makes the list authoritative for configure.
	_, err = e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Provider: client.String("gw"), Model: client.String("gpt-6-mini")})
	if err != nil {
		t.Fatalf("configure discovered model: %v", err)
	}
	_, err = e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("gpt-9")})
	if rpcCode(err) != -32602 || !strings.Contains(err.Error(), "gpt-6-mini") {
		t.Fatalf("unknown discovered model: %v", err)
	}
}

func TestConfigureValidation(t *testing.T) {
	e := start(t, func(c *config.Config) {
		fakeModels(c)
		c.Providers.Registry["other"] = config.ProviderConfig{Type: "fake", Model: "other-1",
			Models: []config.ModelConfig{{ID: "other-1"}}}
	})
	ctx := context.Background()
	cases := []struct {
		name string
		opts client.ConfigureOptions
		want string // substring of the error; "" = accepted
	}{
		{"known model", client.ConfigureOptions{Model: client.String("fake-think")}, ""},
		{"alias", client.ConfigureOptions{Model: client.String("fast")}, ""},
		{"unknown model", client.ConfigureOptions{Model: client.String("gpt-4")}, `unknown model "gpt-4"`},
		{"unknown provider", client.ConfigureOptions{Provider: client.String("nope")}, `unknown provider "nope"`},
		{"provider keeps incompatible model", client.ConfigureOptions{Provider: client.String("other")}, "set model together with provider"},
		{"provider with model", client.ConfigureOptions{Provider: client.String("other"), Model: client.String("other-1")}, ""},
		{"model of the other provider", client.ConfigureOptions{Model: client.String("other-1")}, ""},
		// A model only another provider lists selects that provider.
		{"model from first provider while on other", client.ConfigureOptions{Model: client.String("fake-think")}, ""},
		{"provider/model reference", client.ConfigureOptions{Model: client.String("other/other-1")}, ""},
		{"unknown model of a named provider", client.ConfigureOptions{Model: client.String("other/nope")}, `unknown model "nope"`},
		{"clear both", client.ConfigureOptions{Provider: client.String(""), Model: client.String("")}, ""},
		{"effort", client.ConfigureOptions{Effort: client.String("xhigh")}, ""},
		{"bad effort", client.ConfigureOptions{Effort: client.String("ludicrous")}, `unknown effort "ludicrous"`},
	}
	for _, tc := range cases {
		_, err := e.c.SessionConfigure(ctx, e.sid, tc.opts)
		if tc.want == "" {
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			continue
		}
		if rpcCode(err) != -32602 || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want -32602 containing %q", tc.name, err, tc.want)
		}
	}

	// Observers can list but not configure.
	obs := e.d.Client(t)
	if _, err := obs.SessionAttach(ctx, e.sid, "observer"); err != nil {
		t.Fatal(err)
	}
	if _, err := obs.ModelList(ctx, e.sid); err != nil {
		t.Fatalf("observer model.list: %v", err)
	}
	if _, err := obs.SessionUsage(ctx, e.sid, false); err != nil {
		t.Fatalf("observer session.usage: %v", err)
	}
	if _, err := obs.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("fake-think")}); rpcCode(err) != -32004 {
		t.Fatalf("observer configure: %v", err)
	}
	if _, err := obs.TurnSubmitWith(ctx, e.sid, "hi", client.SubmitOptions{Effort: "max"}); rpcCode(err) != -32004 {
		t.Fatalf("observer submit: %v", err)
	}
	// turn.submit rejects an unknown effort.
	if _, err := e.c.TurnSubmitWith(ctx, e.sid, "hi", client.SubmitOptions{Effort: "turbo"}); rpcCode(err) != -32602 {
		t.Fatalf("bad turn effort: %v", err)
	}
}

func TestEffortAndAliasReachTheProvider(t *testing.T) {
	e := start(t, fakeModels)
	ctx := context.Background()
	f := e.d.Fake()

	last := func() (model, effort string) {
		t.Helper()
		reqs := f.Requests()
		if len(reqs) == 0 {
			t.Fatal("no provider request")
		}
		r := reqs[len(reqs)-1]
		return r.Model, r.Effort
	}
	check := func(name, wantModel, wantEffort string) {
		t.Helper()
		if m, ef := last(); m != wantModel || ef != wantEffort {
			t.Fatalf("%s: request model=%q effort=%q, want %q %q", name, m, ef, wantModel, wantEffort)
		}
	}

	e.runTurn(t, "no effort", client.SubmitOptions{})
	check("unset", "sxh-fake-1", "")

	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("fast"), Effort: client.String("medium")}); err != nil {
		t.Fatal(err)
	}
	e.runTurn(t, "session effort", client.SubmitOptions{})
	check("session effort, alias resolved", "sxh-fake-1", "medium")

	tr := e.runTurn(t, "ultrathink", client.SubmitOptions{Effort: "max"})
	check("per-turn override", "sxh-fake-1", "max")
	got, _ := e.d.App.TurnGet(ctx, e.sid, tr.ID)
	if got.Metadata["effort"] != "max" {
		t.Fatalf("turn metadata = %v", got.Metadata)
	}

	e.runTurn(t, "back to session", client.SubmitOptions{})
	check("override is per turn", "sxh-fake-1", "medium")

	e.runTurn(t, "mapped", client.SubmitOptions{Effort: "xhigh"})
	check("effort_map", "sxh-fake-1", "high")

	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("fake-plain")}); err != nil {
		t.Fatal(err)
	}
	e.runTurn(t, "plain", client.SubmitOptions{Effort: "max"})
	check("model without effort", "fake-plain", "")
}

func TestConfigureAppliesFromNextModelCall(t *testing.T) {
	e := start(t, fakeModels)
	ctx := context.Background()
	f := e.d.Fake()
	f.SetScript(&fake.Script{Rules: []fake.Rule{{Match: "switch", Steps: []fake.ScriptStep{
		{Hold: "g", ToolCalls: []fake.ToolCall{{Name: "Read", Args: json.RawMessage(`{"file_path":"."}`)}}},
		{Text: []string{"done on {{model}}"}},
	}}}})
	tr, err := e.c.TurnSubmitWith(ctx, e.sid, "switch", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := f.WaitHeld(wctx, "g"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("fake-think"), Effort: client.String("low")}); err != nil {
		t.Fatal(err)
	}
	f.Release("g")
	for i := 0; i < 1000; i++ {
		got, _ := e.d.App.TurnGet(ctx, e.sid, tr.ID)
		if got.Status.Terminal() {
			if got.Result != "done on fake-think" {
				t.Fatalf("result = %q (%s)", got.Result, got.Error)
			}
			reqs := f.Requests()
			if r := reqs[len(reqs)-1]; r.Model != "fake-think" || r.Effort != "low" {
				t.Fatalf("second call = %q %q", r.Model, r.Effort)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("turn did not finish")
}

func TestUsageRecordedCostAndSessionTotals(t *testing.T) {
	e := start(t, fakeModels)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Match: "priced", Steps: []fake.ScriptStep{{Text: []string{"ok"}, Usage: &fake.UsageSpec{Input: 1000, Output: 200, CacheRead: 10000}}}},
		{Match: "plain", Steps: []fake.ScriptStep{{Text: []string{"ok"}, Usage: &fake.UsageSpec{Input: 50, Output: 5}}}},
	}})

	e.runTurn(t, "priced one", client.SubmitOptions{})
	e.runTurn(t, "priced two", client.SubmitOptions{})
	evs := e.events(t, "usage.recorded")
	if len(evs) != 2 {
		t.Fatalf("usage.recorded = %d", len(evs))
	}
	var u client.UsageRecordedEvent
	if err := json.Unmarshal(evs[1], &u); err != nil {
		t.Fatal(err)
	}
	// 1000*3 + 200*15 + 10000*0.3 = 9000 micro-USD per call.
	if !u.Priced || u.CostMicroUSD == nil || *u.CostMicroUSD != 9000 || u.Model != "sxh-fake-1" || u.Provider != "fake" {
		t.Fatalf("event = %+v", u)
	}
	st := u.SessionTotals
	if st.Requests != 2 || st.Input != 2000 || st.Output != 400 || st.CacheRead != 20000 || !st.Priced ||
		st.CostMicroUSD == nil || *st.CostMicroUSD != 18000 {
		t.Fatalf("session totals = %+v", st)
	}

	// An unpriced model: no cost, totals no longer fully priced.
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("fake-plain")}); err != nil {
		t.Fatal(err)
	}
	e.runTurn(t, "plain", client.SubmitOptions{})
	evs = e.events(t, "usage.recorded")
	u = client.UsageRecordedEvent{}
	_ = json.Unmarshal(evs[2], &u)
	if u.Priced || u.CostMicroUSD != nil || u.Model != "fake-plain" {
		t.Fatalf("unpriced event = %+v", u)
	}
	if st := u.SessionTotals; st.Requests != 3 || st.Priced || st.UnpricedRequests != 1 || *st.CostMicroUSD != 18000 {
		t.Fatalf("totals after unpriced = %+v", st)
	}

	su, err := e.c.SessionUsage(ctx, e.sid, false)
	if err != nil {
		t.Fatal(err)
	}
	if su.Totals.Requests != 3 || su.Totals.Input != 2050 || len(su.ByModel) != 2 || len(su.ByTurn) != 3 ||
		su.WallMS <= 0 || su.APIMS != su.Totals.APIMS {
		t.Fatalf("session.usage = %+v", su)
	}
	if su.ByModel[0].Model != "fake-plain" || su.ByModel[0].Priced || su.ByModel[1].Model != "sxh-fake-1" || !su.ByModel[1].Priced {
		t.Fatalf("by_model = %+v", su.ByModel)
	}
	if su.LinesAdded != nil {
		t.Fatal("no edits: lines must be omitted")
	}

	ru, err := e.c.RuntimeUsage(ctx, "1h")
	if err != nil || ru.Totals.Requests != 3 || ru.Sessions != 1 || ru.Since == nil {
		t.Fatalf("runtime.usage = %+v (%v)", ru, err)
	}
	if _, err := e.c.RuntimeUsage(ctx, "yesterday"); rpcCode(err) != -32602 {
		t.Fatalf("bad since: %v", err)
	}
	if _, err := e.c.SessionUsage(ctx, "ses_missing", false); !client.IsNotFound(err) {
		t.Fatalf("missing session: %v", err)
	}

	// Durable: the ledger survives a restart.
	e.d.Restart(t)
	c2 := e.d.Client(t)
	su2, err := c2.SessionUsage(ctx, e.sid, false)
	if err != nil || su2.Totals.Requests != 3 || *su2.Totals.CostMicroUSD != 18000 {
		t.Fatalf("after restart = %+v (%v)", su2, err)
	}

	// Usage rows go with their session.
	if _, err := c2.Attach(ctx, e.sid, "admin"); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"session.archive", "session.delete"} {
		if err := c2.Do(ctx, m, map[string]any{"session_id": e.sid}, nil); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
	}
	ru, err = c2.RuntimeUsage(ctx, "")
	if err != nil || ru.Totals.Requests != 0 || ru.Sessions != 0 {
		t.Fatalf("runtime.usage after delete = %+v (%v)", ru, err)
	}
}

func TestFallbackModelOnOverload(t *testing.T) {
	e := start(t, fakeModels)
	ctx := context.Background()
	f := e.d.Fake()
	f.SetScript(&fake.Script{Rules: []fake.Rule{
		{MatchModel: "^sxh-fake-1$", Steps: []fake.ScriptStep{{Error: &fake.ErrorSpec{Kind: "overloaded", Retryable: true}}}, Then: "repeat_last"},
		{MatchModel: "^fake-backup$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{Name: "Read", Args: json.RawMessage(`{"file_path":"."}`)}}, Usage: &fake.UsageSpec{Input: 10, Output: 1}},
			{Text: []string{"served by {{model}}"}, Usage: &fake.UsageSpec{Input: 20, Output: 2}},
		}},
	}})
	tr := e.runTurn(t, "hello", client.SubmitOptions{})
	got, _ := e.d.App.TurnGet(ctx, e.sid, tr.ID)
	if got.Status.String() != "COMPLETED" || got.Result != "served by fake-backup" {
		t.Fatalf("turn = %s %q %q", got.Status, got.Result, got.Error)
	}
	fbs := e.events(t, "model.fallback")
	if len(fbs) != 1 {
		t.Fatalf("model.fallback events = %d", len(fbs))
	}
	var fb client.ModelFallbackEvent
	_ = json.Unmarshal(fbs[0], &fb)
	if fb.From != (client.ModelRef{Provider: "fake", Model: "sxh-fake-1"}) || fb.To != (client.ModelRef{Provider: "fake", Model: "fake-backup"}) ||
		fb.ErrorKind != "overloaded" || fb.TurnID != tr.ID || fb.Iteration != 1 {
		t.Fatalf("fallback = %+v", fb)
	}
	// The primary was tried three times (Claude Code 2.1.339 falls back
	// after the third 529); the second iteration went straight to
	// the fallback.
	var primary, backup int
	for _, r := range f.Requests() {
		switch r.Model {
		case "sxh-fake-1":
			primary++
		case "fake-backup":
			backup++
		}
	}
	if primary != 3 || backup != 2 {
		t.Fatalf("requests primary=%d backup=%d", primary, backup)
	}
	// Usage is attributed to the model that answered, and priced as it.
	for _, raw := range e.events(t, "usage.recorded") {
		var u client.UsageRecordedEvent
		_ = json.Unmarshal(raw, &u)
		if u.Model != "fake-backup" || !u.Priced {
			t.Fatalf("usage = %+v", u)
		}
	}

	// The next turn tries the primary again (still overloaded: falls back
	// again and says so again).
	e.runTurn(t, "again", client.SubmitOptions{})
	if n := len(e.events(t, "model.fallback")); n != 2 {
		t.Fatalf("second turn fallback events = %d", n)
	}
}

func TestOverloadWithoutFallbackFailsTurn(t *testing.T) {
	e := start(t, nil)
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{
		Steps: []fake.ScriptStep{{Error: &fake.ErrorSpec{Kind: "overloaded", Retryable: true}}}, Then: "repeat_last",
	}})
	tr := e.runTurn(t, "hello", client.SubmitOptions{})
	if tr.Status != "FAILED" || !strings.Contains(tr.Error, "overloaded") {
		t.Fatalf("turn = %+v", tr)
	}
	if n := len(e.events(t, "model.fallback")); n != 0 {
		t.Fatalf("no fallback configured, got %d events", n)
	}
}

func TestLineCountsFromEdits(t *testing.T) {
	// Write tools ask by default; this test is about line accounting, so
	// allow edits explicitly.
	e := start(t, func(c *config.Config) {
		c.Permissions.Rules = append(c.Permissions.Rules, config.RuleConfig{Tools: []string{"Write", "Edit"}, Effect: "allow"})
	})
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Match: "edit", Steps: []fake.ScriptStep{
		{ToolCalls: []fake.ToolCall{{Name: "Write", Args: json.RawMessage(`{"path":"a.txt","content":"one\ntwo\nthree\n"}`)}}},
		{ToolCalls: []fake.ToolCall{{Name: "Edit", Args: json.RawMessage(`{"path":"a.txt","old_string":"two\n","new_string":"2\nzwei\n"}`)}}},
		{ToolCalls: []fake.ToolCall{{Name: "Edit", Args: json.RawMessage(`{"path":"a.txt","old_string":"missing","new_string":"x"}`)}}},
		{Text: []string{"edited"}},
	}}}})
	tr := e.runTurn(t, "edit", client.SubmitOptions{})
	if tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	su, err := e.c.SessionUsage(ctx, e.sid, false)
	if err != nil {
		t.Fatal(err)
	}
	// Edit: +2 -1; Write: unknown (partial); the failed edit is
	// not counted.
	if su.LinesAdded == nil || *su.LinesAdded != 2 || *su.LinesRemoved != 1 || !su.LinesPartial {
		t.Fatalf("lines = %v %v partial=%v", su.LinesAdded, su.LinesRemoved, su.LinesPartial)
	}
}

func TestSessionUsageIncludesChildren(t *testing.T) {
	e := start(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{
		{Text: []string{"ok"}, Usage: &fake.UsageSpec{Input: 7, Output: 3}},
	}, Then: "repeat_last"}})
	e.runTurn(t, "parent", client.SubmitOptions{})

	child, err := e.d.App.SessionCreateWith(ctx, application.CreateOptions{
		Name: "child", WorkspacePath: filepath.Join(e.d.Dir, "ws"),
		Lineage: session.Lineage{Kind: session.KindSubagent, ParentSessionID: e.sid},
	})
	if err != nil {
		t.Fatal(err)
	}
	ce := &env{d: e.d, c: e.c, sid: child.ID}
	if _, err := e.c.SessionAttach(ctx, child.ID, "controller"); err != nil {
		t.Fatal(err)
	}
	ce.runTurn(t, "child", client.SubmitOptions{})

	own, err := e.c.SessionUsage(ctx, e.sid, false)
	if err != nil || own.Totals.Requests != 1 || own.Children != nil {
		t.Fatalf("own = %+v (%v)", own, err)
	}
	all, err := e.c.SessionUsage(ctx, e.sid, true)
	if err != nil || all.Totals.Requests != 2 || all.Totals.Input != 14 || len(all.Children) != 1 ||
		all.Children[0] != child.ID || !all.IncludeChildren || all.WallMS != own.WallMS {
		t.Fatalf("with children = %+v (%v)", all, err)
	}
}

// Claude Code 2.1.351 (parity harness, 2026-12-17): each by_model row
// states the model's default output limit (default_max_tokens, feature
// usage_default_max_tokens), which print mode reports as modelUsage
// maxOutputTokens: Claude Code's table for Claude models, else the
// assumed 32000.
func TestSessionUsageDefaultMaxTokens(t *testing.T) {
	e := start(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{
		{Text: []string{"ok"}, Usage: &fake.UsageSpec{Input: 7, Output: 3}},
	}, Then: "repeat_last"}})
	e.runTurn(t, "hello", client.SubmitOptions{})
	su, err := e.c.SessionUsage(ctx, e.sid, false)
	if err != nil || len(su.ByModel) != 1 {
		t.Fatalf("usage = %+v (%v)", su, err)
	}
	if got, want := su.ByModel[0].DefaultMaxTokens, providers.ModelOutputLimit(su.ByModel[0].Model, 0).Default; got != want || got == 0 {
		t.Fatalf("default_max_tokens of %s = %d, want %d", su.ByModel[0].Model, got, want)
	}
}

// session.usage {until_turn} (feature usage_until_turn): the report as
// of the end of a turn leaves out the session's later turns. Claude Code
// 2.1.351's first print-mode result of a run counts the calls made
// until then, also when the next turn (a background agent's
// notification turn) has already run (parity harness agent.stream-json).
func TestSessionUsageUntilTurn(t *testing.T) {
	e := start(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{
		{Text: []string{"ok"}, Usage: &fake.UsageSpec{Input: 7, Output: 3}},
	}, Then: "repeat_last"}})
	first := e.runTurn(t, "one", client.SubmitOptions{}).ID
	second := e.runTurn(t, "two", client.SubmitOptions{}).ID
	usage := func(until string) client.SessionUsage {
		var su client.SessionUsage
		if err := e.c.Do(ctx, "session.usage", map[string]any{"session_id": e.sid, "include_children": true, "until_turn": until}, &su); err != nil {
			t.Fatal(err)
		}
		return su
	}
	all := usage("")
	if all.Totals.Requests != 2 || all.Totals.Input != 14 || len(all.ByTurn) != 2 {
		t.Fatalf("whole session = %+v", all)
	}
	cut := usage(first)
	if cut.Totals.Requests != 1 || cut.Totals.Input != 7 || len(cut.ByTurn) != 1 || cut.ByTurn[0].TurnID != first ||
		len(cut.ByModel) != 1 || cut.ByModel[0].Requests != 1 || cut.ByModel[0].Output != 3 {
		t.Fatalf("until the first turn = %+v", cut)
	}
	if got := usage(second); got.Totals.Requests != 2 || len(got.ByTurn) != 2 {
		t.Fatalf("until the second turn = %+v", got)
	}
	// A turn without calls, or an unknown id, cuts nothing.
	if got := usage("turn_unknown"); got.Totals.Requests != 2 {
		t.Fatalf("unknown turn = %+v", got)
	}
}

func TestCapabilitiesAdvertised(t *testing.T) {
	e := start(t, nil)
	var caps struct {
		Features []string `json:"features"`
	}
	if err := e.c.Do(context.Background(), "runtime.capabilities", map[string]any{}, &caps); err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, f := range caps.Features {
		have[f] = true
	}
	for _, f := range []string{"model_list", "model_switch", "effort", "usage", "cost", "model_fallback", "model_refresh", "model_ref", "usage_default_max_tokens", "usage_until_turn"} {
		if !have[f] {
			t.Fatalf("feature %s missing from %v", f, caps.Features)
		}
	}
}

// TestRuntimeStatsOverSocket (SESS-24): runtime.usage {stats, timezone}
// over the Unix socket after one turn.
func TestRuntimeStatsOverSocket(t *testing.T) {
	e := start(t, fakeModels)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Match: "hello", Steps: []fake.ScriptStep{{Text: []string{"ok"}, Usage: &fake.UsageSpec{Input: 100, Output: 20}}}},
	}})
	e.runTurn(t, "hello", client.SubmitOptions{})
	res, err := e.c.RuntimeStats(ctx, "7d", "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	st := res.Stats
	if st == nil || st.Timezone != "Asia/Kolkata" || len(st.Days) != 1 || st.ActiveDays != 1 || st.RangeDays != 8 ||
		st.Sessions != 1 || st.CurrentStreak != 1 || st.LongestStreak != 1 || st.PeakHour == nil || st.FavoriteModel == nil ||
		st.Days[0].Requests != res.Totals.Requests || len(st.Hours) != 24 {
		t.Fatalf("stats: %+v", st)
	}
	today := time.Now().In(func() *time.Location { l, _ := time.LoadLocation("Asia/Kolkata"); return l }()).Format("2006-01-02")
	if st.Days[0].Date != today {
		t.Fatalf("day %s, want %s", st.Days[0].Date, today)
	}
	if plain, err := e.c.RuntimeUsage(ctx, ""); err != nil || plain.Stats != nil {
		t.Fatalf("stats without asking: %+v %v", plain, err)
	}
	if _, err := e.c.RuntimeStats(ctx, "", "Mars/Olympus"); rpcCode(err) != -32602 {
		t.Fatalf("bad timezone: %v", err)
	}
}
