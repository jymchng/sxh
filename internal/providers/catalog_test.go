package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func modelsServer(t *testing.T, hits *atomic.Int64, body string, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer k" {
			t.Errorf("Authorization = %q", got)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

const gatewayModels = `{"data":[
 {"id":"gpt-6-luna","object":"model","max_input_tokens":922000,"max_output_tokens":128000},
 {"id":"small","context_length":8000},
 {"id":"claude-x","display_name":"Claude X","max_input_tokens":1000000,"max_tokens":64000},
 {"id":"gpt-6-luna"}],"object":"list"}`

func TestDiscovererParsesAndCaches(t *testing.T) {
	var hits atomic.Int64
	srv := modelsServer(t, &hits, gatewayModels, 200)
	d := &Discoverer{URL: srv.URL + "/v1/models", Header: http.Header{"Authorization": {"Bearer k"}}}
	ms, ok, err := d.Models(context.Background())
	if err != nil || !ok {
		t.Fatalf("Models: ok=%v err=%v", ok, err)
	}
	if len(ms) != 3 {
		t.Fatalf("got %d models, want 3 (duplicates dropped): %+v", len(ms), ms)
	}
	by := map[string]DiscoveredModel{}
	for _, m := range ms {
		by[m.ID] = m
	}
	if m := by["gpt-6-luna"]; m.ContextWindow != 922000 || m.MaxOutput != 128000 {
		t.Errorf("gpt-6-luna = %+v", m)
	}
	if m := by["small"]; m.ContextWindow != 8000 || m.MaxOutput != 0 {
		t.Errorf("small = %+v", m)
	}
	if m := by["claude-x"]; m.Display != "Claude X" || m.MaxOutput != 64000 {
		t.Errorf("claude-x = %+v", m)
	}
	for i := 0; i < 5; i++ {
		if _, ok, _ := d.Models(context.Background()); !ok {
			t.Fatal("cached listing lost")
		}
	}
	if hits.Load() != 1 {
		t.Errorf("endpoint hit %d times, want 1 (cached)", hits.Load())
	}
}

func TestDiscovererFailureIsBoundedAndBackedOff(t *testing.T) {
	var hits atomic.Int64
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(block)
	d := &Discoverer{URL: srv.URL + "/v1/models", Timeout: 50 * time.Millisecond}
	start := time.Now()
	_, ok, err := d.Models(context.Background())
	if ok || err == nil {
		t.Fatalf("want failure, got ok=%v err=%v", ok, err)
	}
	if el := time.Since(start); el > 2*time.Second {
		t.Fatalf("fetch not bounded by the timeout: %v", el)
	}
	// Within ErrorTTL the failure is served from cache: the second call
	// must not reach the endpoint. (Under load the 50ms client timeout can
	// fire before the handler runs, so the first call may count 0 hits.)
	if _, ok, err := d.Models(context.Background()); ok || err == nil {
		t.Fatalf("want cached failure")
	}
	if n := hits.Load(); n > 1 {
		t.Errorf("endpoint hit %d times, want at most 1 (no refetch)", n)
	}
}

func TestDiscovererServesStaleWhileRefreshing(t *testing.T) {
	var hits atomic.Int64
	srv := modelsServer(t, &hits, gatewayModels, 200)
	now := time.Unix(1000, 0)
	d := &Discoverer{URL: srv.URL + "/v1/models", Header: http.Header{"Authorization": {"Bearer k"}}, TTL: time.Minute}
	d.now = func() time.Time { return now }
	if _, ok, _ := d.Models(context.Background()); !ok {
		t.Fatal("first fetch failed")
	}
	d.mu.Lock()
	now = now.Add(2 * time.Minute)
	d.mu.Unlock()
	if ms, ok, _ := d.Models(context.Background()); !ok || len(ms) != 3 {
		t.Fatal("stale listing not served")
	}
	deadline := time.Now().Add(2 * time.Second)
	for hits.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if hits.Load() != 2 {
		t.Fatalf("background refresh did not run (hits=%d)", hits.Load())
	}
}

func TestDiscovererHTTPError(t *testing.T) {
	var hits atomic.Int64
	srv := modelsServer(t, &hits, `{"error":"nope"}`, 500)
	d := &Discoverer{URL: srv.URL + "/v1/models", Header: http.Header{"Authorization": {"Bearer k"}}}
	if _, ok, err := d.Models(context.Background()); ok || err == nil || !strings.Contains(err.Error(), "http 500") {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}

func testCatalog(d *Discoverer) *Catalog {
	return NewCatalog("gw",
		ProviderSpec{
			Name: "gw", Type: "openai", DefaultModel: "gpt-6-luna", Discoverer: d, FallbackModel: "mini",
			Models: []ModelInfo{
				{ID: "gpt-6-luna", Display: "Luna", SupportsEffort: true, Aliases: []string{"luna"},
					Pricing: &Pricing{InputPerMTok: 2, OutputPerMTok: 8, CacheReadPerMTok: 0.5}},
				{ID: "gpt-6-mini", Aliases: []string{"mini"}, ContextWindow: 1000},
			},
		},
		ProviderSpec{Name: "fake", Type: "fake", DefaultModel: "fake-model"},
	)
}

func TestCatalogConfigOnly(t *testing.T) {
	c := testCatalog(nil)
	ctx := context.Background()
	if p, m := c.Default(); p != "gw" || m != "gpt-6-luna" {
		t.Fatalf("Default = %s/%s", p, m)
	}
	ms, auth := c.Models(ctx, "gw")
	if !auth || len(ms) != 2 || ms[0].ID != "gpt-6-luna" || ms[0].Source != SourceConfig || ms[0].Provider != "gw" {
		t.Fatalf("Models(gw) = %+v auth=%v", ms, auth)
	}
	// The fake provider only has its single default model: not authoritative.
	ms, auth = c.Models(ctx, "fake")
	if auth || len(ms) != 1 || ms[0].ID != "fake-model" || ms[0].Source != SourceDefault || ms[0].Priced() {
		t.Fatalf("Models(fake) = %+v auth=%v", ms, auth)
	}
	if got := len(c.List(ctx)); got != 3 {
		t.Fatalf("List = %d models", got)
	}

	info, known, _ := c.Resolve(ctx, "gw", "luna")
	if !known || info.ID != "gpt-6-luna" || !info.Priced() {
		t.Fatalf("alias resolve = %+v known=%v", info, known)
	}
	info, known, _ = c.Resolve(ctx, "gw", "")
	if !known || info.ID != "gpt-6-luna" {
		t.Fatalf("default resolve = %+v", info)
	}
	if _, known, auth := c.Resolve(ctx, "gw", "nope"); known || !auth {
		t.Fatalf("unknown model: known=%v auth=%v", known, auth)
	}

	if err := c.Validate(ctx, "gw", "mini"); err != nil {
		t.Errorf("alias should validate: %v", err)
	}
	if err := c.Validate(ctx, "", "gpt-6-mini"); err != nil {
		t.Errorf("default provider should validate: %v", err)
	}
	if err := c.Validate(ctx, "gw", "nope"); err == nil || !strings.Contains(err.Error(), "gpt-6-luna") {
		t.Errorf("unknown model error should list models: %v", err)
	}
	if err := c.Validate(ctx, "zzz", ""); err == nil || !strings.Contains(err.Error(), "unknown provider") {
		t.Errorf("unknown provider: %v", err)
	}
	if err := c.Validate(ctx, "fake", "anything-goes"); err != nil {
		t.Errorf("non-authoritative provider must accept unlisted models: %v", err)
	}
	if err := c.Validate(ctx, "fake", "bad\nname"); err == nil {
		t.Errorf("control characters must be rejected")
	}

	fp, fm, ok := c.Fallback(ctx, "gw")
	if !ok || fp != "gw" || fm.ID != "gpt-6-mini" {
		t.Fatalf("Fallback = %s %+v %v", fp, fm, ok)
	}
	if _, _, ok := c.Fallback(ctx, "fake"); ok {
		t.Fatal("fake has no fallback")
	}
}

func TestCatalogMergesDiscovery(t *testing.T) {
	var hits atomic.Int64
	srv := modelsServer(t, &hits, gatewayModels, 200)
	d := &Discoverer{URL: srv.URL + "/v1/models", Header: http.Header{"Authorization": {"Bearer k"}}}
	c := testCatalog(d)
	ctx := context.Background()
	ms, auth := c.Models(ctx, "gw")
	if !auth {
		t.Fatal("discovery makes the list authoritative")
	}
	by := map[string]ModelInfo{}
	for _, m := range ms {
		by[m.ID] = m
	}
	if len(ms) != 4 {
		t.Fatalf("want 4 models (2 config + 2 discovered), got %d: %+v", len(ms), ms)
	}
	luna := by["gpt-6-luna"]
	if luna.Source != SourceConfig || luna.ContextWindow != 922000 || luna.MaxOutput != 128000 || luna.Display != "Luna" {
		t.Errorf("config entry not completed from discovery: %+v", luna)
	}
	if mini := by["gpt-6-mini"]; mini.ContextWindow != 1000 {
		t.Errorf("configured value must win: %+v", mini)
	}
	if cx := by["claude-x"]; cx.Source != SourceDiscovery || cx.Display != "Claude X" || cx.Priced() {
		t.Errorf("discovered entry: %+v", cx)
	}
	if err := c.Validate(ctx, "gw", "small"); err != nil {
		t.Errorf("discovered model should validate: %v", err)
	}
	if err := c.Validate(ctx, "gw", "nope"); err == nil {
		t.Errorf("unknown model must be rejected")
	}
}

func TestCatalogDiscoveryFailureFallsBackToConfig(t *testing.T) {
	var hits atomic.Int64
	srv := modelsServer(t, &hits, `oops`, 502)
	d := &Discoverer{URL: srv.URL + "/v1/models", Header: http.Header{"Authorization": {"Bearer k"}}}
	c := NewCatalog("gw", ProviderSpec{Name: "gw", Type: "openai", DefaultModel: "m1", Discoverer: d})
	ms, auth := c.Models(context.Background(), "gw")
	if auth || len(ms) != 1 || ms[0].ID != "m1" {
		t.Fatalf("Models = %+v auth=%v", ms, auth)
	}
}

func TestSplitRef(t *testing.T) {
	c := testCatalog(nil)
	for _, tc := range []struct{ in, p, m string }{
		{"gw/gpt-6-luna", "gw", "gpt-6-luna"},
		{"openai/gpt-5", "", "openai/gpt-5"}, // not a provider: gateway route id
		{"gw/openai/gpt-5", "gw", "openai/gpt-5"},
		{"plain", "", "plain"},
	} {
		if p, m := c.SplitRef(tc.in); p != tc.p || m != tc.m {
			t.Errorf("SplitRef(%q) = %q,%q", tc.in, p, m)
		}
	}
}

func TestPricingCost(t *testing.T) {
	p := Pricing{InputPerMTok: 3, OutputPerMTok: 15, CacheReadPerMTok: 0.3, CacheWritePerMTok: 3.75}
	// 3000 + 3000 + 3000 + 1500 micro-USD
	if got := p.CostMicroUSD(1000, 200, 10000, 400); got != 10500 {
		t.Fatalf("cost = %d, want 10500", got)
	}
	if got := (Pricing{}).CostMicroUSD(1000, 200, 10000, 400); got != 0 {
		t.Fatalf("free model cost = %d", got)
	}
}

func TestEffortAndCapabilities(t *testing.T) {
	for _, e := range EffortLevels() {
		if !ValidEffort(e) {
			t.Errorf("%s should be valid", e)
		}
	}
	for _, e := range []string{"", "ultra", "HIGH"} {
		if ValidEffort(e) {
			t.Errorf("%q should be invalid", e)
		}
	}
	for _, tc := range []struct {
		typ, id string
		effort  bool
		mode    string
	}{
		{"anthropic", "claude-opus-5-5", true, ThinkingAdaptive},
		{"anthropic", "claude-haiku-4-5", true, ThinkingBudget},
		{"anthropic", "claude-3-5-sonnet-20241022", false, ThinkingNone},
		{"anthropic", "us.anthropic.claude-3-5-sonnet-20241022-v2:0", false, ThinkingNone},
		{"anthropic", "x-opus", true, ThinkingAdaptive},
		{"anthropic", "x-opus[1m]", true, ThinkingAdaptive},
		{"openai", "gpt-6-luna", true, ThinkingNone},
		{"openai", "openai/o3-mini", true, ThinkingNone},
		{"openai", "gpt-4o", false, ThinkingNone},
		{"fake", "fake-model", false, ThinkingNone},
	} {
		effort, _, mode := GuessCapabilities(tc.typ, tc.id)
		if effort != tc.effort || mode != tc.mode {
			t.Errorf("GuessCapabilities(%s,%s) = %v,%s", tc.typ, tc.id, effort, mode)
		}
	}
}

// scripted is a provider whose calls fail according to a script.
type scripted struct {
	name   string
	calls  []Request
	errs   []error // per call: create-time error (nil = succeed)
	stream []error // per call: mid-stream error (nil = clean)
}

func (s *scripted) Name() string     { return s.name }
func (s *scripted) Models() []string { return nil }
func (s *scripted) CreateResponse(_ context.Context, req Request) (Stream, error) {
	i := len(s.calls)
	s.calls = append(s.calls, req)
	if i < len(s.errs) && s.errs[i] != nil {
		return nil, s.errs[i]
	}
	var mid error
	if i < len(s.stream) {
		mid = s.stream[i]
	}
	return &scriptedStream{mid: mid, model: req.Model}, nil
}

type scriptedStream struct {
	mid   error
	model string
	n     int
}

func (s *scriptedStream) Next(context.Context) (StreamEvent, error) {
	s.n++
	switch {
	case s.n == 1 && s.mid != nil:
		return StreamEvent{Kind: EventError, Err: s.mid}, s.mid
	case s.n == 1:
		return StreamEvent{Kind: EventMessageComplete, Message: &Message{Role: RoleAssistant, Blocks: []ContentBlock{TextBlock{Text: s.model}}}}, nil
	}
	return StreamEvent{}, ErrStreamClosed
}
func (s *scriptedStream) Close() error { return nil }

func drain(t *testing.T, st Stream) (string, error) {
	t.Helper()
	text := ""
	for {
		ev, err := st.Next(context.Background())
		if errors.Is(err, ErrStreamClosed) {
			return text, nil
		}
		if err != nil {
			return text, err
		}
		if ev.Kind == EventMessageComplete {
			text = ev.Message.Text()
		}
	}
}

func TestWithFallbackSwitchesAfterRepeatedOverload(t *testing.T) {
	over := Classify("p", 529, nil)
	if !IsOverloaded(over) || !over.Retryable {
		t.Fatalf("529 must classify as retryable overload: %+v", over)
	}
	if !IsOverloaded(Classify("p", 503, nil)) || IsOverloaded(Classify("p", 500, nil)) || IsOverloaded(Classify("p", 429, nil)) {
		t.Fatal("overload classification")
	}
	primary := &scripted{name: "p", errs: []error{over, over, over}}
	fb := &scripted{name: "f"}
	switched := 0
	w := &WithFallback{
		Primary: primary, Fallback: fb, State: &FallbackState{}, After: 2,
		Rewrite:  func(r *Request) { r.Model = "small" },
		OnSwitch: func(error) { switched++ },
	}
	ctx := context.Background()
	// Attempt 1: primary overloaded, error surfaces for the retry loop.
	if _, err := w.CreateResponse(ctx, Request{Model: "big"}); !IsOverloaded(err) {
		t.Fatalf("attempt 1: %v", err)
	}
	// Attempt 2: second overload trips the fallback within the same call.
	st, err := w.CreateResponse(ctx, Request{Model: "big"})
	if err != nil {
		t.Fatalf("attempt 2: %v", err)
	}
	if text, err := drain(t, st); err != nil || text != "small" {
		t.Fatalf("fallback answer = %q, %v", text, err)
	}
	if switched != 1 || !w.State.Active() {
		t.Fatalf("switched=%d active=%v", switched, w.State.Active())
	}
	// Later calls of the turn go straight to the fallback.
	if _, err := w.CreateResponse(ctx, Request{Model: "big"}); err != nil {
		t.Fatal(err)
	}
	if len(primary.calls) != 2 || len(fb.calls) != 2 || fb.calls[1].Model != "small" || switched != 1 {
		t.Fatalf("primary=%d fallback=%d switched=%d", len(primary.calls), len(fb.calls), switched)
	}
}

func TestWithFallbackCountsStreamOverloadsAndIgnoresOtherErrors(t *testing.T) {
	over := &Error{Provider: "p", Kind: ErrOverloaded, Retryable: true, Msg: "overloaded_error"}
	rate := Classify("p", 429, nil)
	primary := &scripted{name: "p", errs: []error{rate, nil, nil}, stream: []error{nil, over, over}}
	fb := &scripted{name: "f"}
	w := &WithFallback{Primary: primary, Fallback: fb, State: &FallbackState{}, After: 2, Rewrite: func(r *Request) { r.Model = "small" }}
	ctx := context.Background()
	if _, err := w.CreateResponse(ctx, Request{Model: "big"}); err == nil || IsOverloaded(err) {
		t.Fatalf("rate limit must pass through: %v", err)
	}
	st, err := w.CreateResponse(ctx, Request{Model: "big"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drain(t, st); !IsOverloaded(err) {
		t.Fatalf("stream 0: %v", err)
	}
	// The second overload, before anything streamed, hands the call
	// over to the fallback in the same attempt.
	st, err = w.CreateResponse(ctx, Request{Model: "big"})
	if err != nil {
		t.Fatal(err)
	}
	if text, err := drain(t, st); err != nil || text != "small" {
		t.Fatalf("stream 1: %q %v", text, err)
	}
	if !w.State.Active() {
		t.Fatal("two stream overloads must activate the fallback")
	}
	st, err = w.CreateResponse(ctx, Request{Model: "big"})
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := drain(t, st); text != "small" {
		t.Fatalf("answer = %q", text)
	}
}

// A model that is not available hands over at once (Claude Code's
// model_not_found), with Claude Code's reason. A 404 that does not name
// the model is not one: Claude Code 2.1.353 sends it again without
// streaming first (probe ms2/ns404).
func TestWithFallbackUnavailableModel(t *testing.T) {
	nf := Classify("p", 404, nil)
	if FallbackReason(nf) != "" {
		t.Fatalf("a bare 404: reason %q", FallbackReason(nf))
	}
	nf.Msg = `{"type":"error","error":{"type":"not_found_error","message":"model: big"}}`
	if FallbackReason(nf) != FallbackNotFound || FallbackReason(Classify("p", 529, nil)) != FallbackOverloaded ||
		FallbackReason(Classify("p", 500, nil)) != FallbackServerError || FallbackReason(Classify("p", 429, nil)) != "" {
		t.Fatal("reasons")
	}
	primary := &scripted{name: "p", errs: []error{nf}}
	fb := &scripted{name: "f"}
	w := &WithFallback{Primary: primary, Fallback: fb, State: &FallbackState{}, Rewrite: func(r *Request) { r.Model = "small" }}
	st, err := w.CreateResponse(context.Background(), Request{Model: "big"})
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := drain(t, st); text != "small" || !w.State.Active() {
		t.Fatalf("answer = %q", text)
	}
}

func TestWithFallbackSuccessResetsCount(t *testing.T) {
	over := Classify("p", 529, nil)
	primary := &scripted{name: "p", errs: []error{over, nil, over, nil}}
	fb := &scripted{name: "f"}
	w := &WithFallback{Primary: primary, Fallback: fb, State: &FallbackState{}}
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		st, err := w.CreateResponse(ctx, Request{Model: "big"})
		if err != nil {
			continue
		}
		if _, err := drain(t, st); err != nil {
			t.Fatal(err)
		}
	}
	if w.State.Active() || len(fb.calls) != 0 {
		t.Fatal("non-consecutive overloads must not trigger the fallback")
	}
}

// EFFORT-02: a level a model does not take is downgraded to "high"
// (Claude Code's yzn, WGe, iMt), and the model lists only its levels.
func TestEffortDowngradePerModel(t *testing.T) {
	for _, c := range []struct{ model, level, want string }{
		{"claude-opus-4-8", "max", "max"},
		{"claude-opus-4-8", "xhigh", "xhigh"},
		{"claude-opus-4-6", "xhigh", "high"},
		{"claude-sonnet-4-6-20260101", "xhigh", "high"},
		{"claude-opus-4-6", "max", "max"},
		{"claude-opus-4-5", "max", "high"},
		{"anthropic/claude-opus-4-5", "xhigh", "high"},
		{"claude-haiku-4-5", "max", "high"},
		{"claude-3-7-sonnet-latest", "max", "high"},
		{"claude-opus-4-5", "medium", "medium"},
		{"gpt-6-luna", "max", "max"},
	} {
		if got := DowngradeEffort(c.model, c.level); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.model, c.level, got, c.want)
		}
	}
	levels := ModelInfo{ID: "claude-sonnet-4-6", SupportsEffort: true}.EffortLevels()
	if strings.Join(levels, ",") != "low,medium,high,max" {
		t.Errorf("sonnet 4.6 levels: %v", levels)
	}
	if EffortRank("xhigh") != 3 || EffortRank("auto") != -1 {
		t.Errorf("EffortRank")
	}
}

// Claude Code 2.1.339 sends the fallback request after the third 529.
func TestDefaultFallbackAfterThird529(t *testing.T) {
	if (&WithFallback{}).after() != 3 {
		t.Fatalf("default threshold = %d, want 3", (&WithFallback{}).after())
	}
}
