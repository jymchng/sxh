package usage_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/pkg/client"
)

// stepGateway is a Messages API that refuses some models: refuse
// answers a request (status, error type, message; status 0 = answer),
// every other request gets a text naming its model. It records the
// models asked for.
type stepGateway struct {
	mu     sync.Mutex
	models []string
	stream []bool
	refuse func(model string) (int, string, string)
}

func (g *stepGateway) asked() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return strings.Join(g.models, " ")
}

func (g *stepGateway) start(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/v1/messages") {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		g.mu.Lock()
		g.models = append(g.models, body.Model)
		g.stream = append(g.stream, body.Stream)
		g.mu.Unlock()
		if status, typ, msg := g.refuse(body.Model); status != 0 {
			w.Header().Set("content-type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]string{"type": typ, "message": msg}})
			return
		}
		w.Header().Set("content-type", "text/event-stream")
		for _, ev := range []string{
			`{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":3,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"served by ` + body.Model + `"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":4}}`,
			`{"type":"message_stop"}`,
		} {
			var e struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal([]byte(ev), &e)
			_, _ = io.WriteString(w, "event: "+e.Type+"\ndata: "+ev+"\n\n")
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func stepEnv(t *testing.T, g *stepGateway) *env {
	t.Helper()
	for _, k := range []string{"ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_FABLE_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL",
		"SXH_ANTHROPIC_DEFAULT_OPUS_MODEL", "SXH_ANTHROPIC_DEFAULT_SONNET_MODEL", "SXH_ANTHROPIC_DEFAULT_FABLE_MODEL", "SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL",
		"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_MODEL", "SXH_ANTHROPIC_MODEL", "SXH_ANTHROPIC_DEFAULT_MODEL"} {
		t.Setenv(k, "")
	}
	t.Setenv("SXH_TEST_STEP_KEY", "sk-test")
	srv := g.start(t)
	return start(t, func(c *config.Config) {
		c.Providers.Registry["claude"] = config.ProviderConfig{Type: "anthropic", Model: "claude-haiku-4-5",
			BaseURL: srv.URL, APIKeyEnv: "SXH_TEST_STEP_KEY"}
	})
}

func (e *env) model(t *testing.T, name string) {
	t.Helper()
	if _, err := e.c.SessionConfigure(context.Background(), e.sid, client.ConfigureOptions{Provider: client.String("claude"), Model: client.String(name)}); err != nil {
		t.Fatalf("configure %s: %v", name, err)
	}
}

func refuseNewest(status int, typ, msg string) func(string) (int, string, string) {
	return func(model string) (int, string, string) {
		switch model {
		case "claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-2", "claude-haiku-5-5":
			return status, typ, msg
		}
		return 0, "", ""
	}
}

// Claude Code 2.1.352 (D352-23): a family alias whose newest model the
// endpoint refuses moves to the family's previous model for the rest
// of the turn (probes of 2.1.353, 2026-12-20: claude-opus-5-5 404 →
// claude-opus-5, system/model_fallback trigger model_not_found,
// "Switched to Opus 5 because Opus 5.5 is not available"); the next
// turn tries the newest again.
func TestFamilyAliasStepsDown(t *testing.T) {
	for _, c := range []struct{ alias, want string }{
		{"opus", "claude-opus-5-6 claude-opus-5-5"},
		{"best", "claude-opus-5-6 claude-opus-5-5"},
		{"opus[1m]", "claude-opus-5-6 claude-opus-5-5"},
		{"sonnet", "claude-sonnet-5-6 claude-sonnet-5-5"},
		{"opusplan", "claude-sonnet-5-6 claude-sonnet-5-5"},
		{"fable", "claude-fable-5-2 claude-fable-5-1"},
	} {
		t.Run(c.alias, func(t *testing.T) {
			g := &stepGateway{refuse: refuseNewest(404, "not_found_error", "model: x")}
			e := stepEnv(t, g)
			e.model(t, c.alias)
			tr := e.runTurn(t, "hello", client.SubmitOptions{})
			to := c.want[strings.LastIndex(c.want, " ")+1:]
			from := c.want[:strings.Index(c.want, " ")]
			if tr.Status != "COMPLETED" || tr.Result != "served by "+to {
				t.Fatalf("turn = %s %q %q (asked %s)", tr.Status, tr.Result, tr.Error, g.asked())
			}
			if g.asked() != c.want {
				t.Fatalf("asked %q, want %q", g.asked(), c.want)
			}
			fbs := fallbackEvents(t, e)
			if len(fbs) != 1 || fbs[0]["fallback_reason"] != "model_not_found" ||
				fbs[0]["notice"] != "Switched to "+to+" because "+from+" is not available" {
				t.Fatalf("fallback events %v", fbs)
			}
			// The next turn tries the newest model first.
			e.runTurn(t, "again", client.SubmitOptions{})
			if g.asked() != c.want+" "+c.want {
				t.Fatalf("second turn asked %q", g.asked())
			}
		})
	}
}

// No step: haiku has no previous model, a model named by its id is the
// user's choice, and so is a family ANTHROPIC_DEFAULT_<FAMILY>_MODEL
// pins (Claude Code 2.1.353: the request, the same request again without
// streaming after the 404, then the model's error; capture
// model-step-down "404 404:nostream").
func TestNoStepDown(t *testing.T) {
	for _, c := range []struct{ name, model, pin string }{
		{"haiku", "haiku", ""},
		{"id", "claude-opus-5-6", ""},
		{"pinned", "opus", "claude-opus-5-6"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := &stepGateway{refuse: refuseNewest(404, "not_found_error", "model: x")}
			e := stepEnv(t, g)
			if c.pin != "" {
				t.Setenv("ANTHROPIC_DEFAULT_OPUS_MODEL", c.pin)
			}
			e.model(t, c.model)
			tr := e.runTurn(t, "hello", client.SubmitOptions{})
			g.mu.Lock()
			models, stream := append([]string(nil), g.models...), append([]bool(nil), g.stream...)
			g.mu.Unlock()
			if tr.Status == "COMPLETED" || len(models) != 2 || models[0] != models[1] || !stream[0] || stream[1] {
				t.Fatalf("turn = %s %q, asked %q, stream %v", tr.Status, tr.Result, models, stream)
			}
			if fbs := fallbackEvents(t, e); len(fbs) != 0 {
				t.Fatalf("fallback events %v", fbs)
			}
		})
	}
}

// A 403 and a 400 the blind heals do not mend step down as a last
// resort (Claude Code 2.1.353: trigger last_resort, "Switched to Opus 5
// because Opus 5.5 returned an error that could not be retried (403
// nope)"; the 400 after its four requests); a credit balance 400 and a
// 401 do not.
func TestStepDownLastResort(t *testing.T) {
	for _, c := range []struct {
		name          string
		status        int
		typ, msg      string
		first, notice string
	}{
		{"403", 403, "permission_error", "nope", "claude-opus-5-6",
			"Switched to claude-opus-5-5 because claude-opus-5-6 returned an error that could not be retried (403 nope)"},
		{"400", 400, "invalid_request_error", "messages: text content blocks must be non-empty",
			"claude-opus-5-6 claude-opus-5-6 claude-opus-5-6 claude-opus-5-6",
			"Switched to claude-opus-5-5 because claude-opus-5-6 returned an error that could not be retried (400 messages: text content blocks must be non-empty)"},
		{"credit", 400, "invalid_request_error", "Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits.", "claude-opus-5-6", ""},
		{"401", 401, "authentication_error", "invalid x-api-key", "claude-opus-5-6", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := &stepGateway{refuse: refuseNewest(c.status, c.typ, c.msg)}
			e := stepEnv(t, g)
			e.model(t, "opus")
			tr := e.runTurn(t, "hello", client.SubmitOptions{})
			fbs := fallbackEvents(t, e)
			if c.notice == "" {
				if tr.Status == "COMPLETED" || g.asked() != c.first || len(fbs) != 0 {
					t.Fatalf("turn = %s, asked %q, events %v", tr.Status, g.asked(), fbs)
				}
				return
			}
			if tr.Status != "COMPLETED" || tr.Result != "served by claude-opus-5-5" || g.asked() != c.first+" claude-opus-5-5" {
				t.Fatalf("turn = %s %q %q, asked %q", tr.Status, tr.Result, tr.Error, g.asked())
			}
			if len(fbs) != 1 || fbs[0]["fallback_reason"] != "last_resort" || fbs[0]["notice"] != c.notice {
				t.Fatalf("fallback events %v", fbs)
			}
		})
	}
}

// With a fallback model the fallback is the step (Claude Code 2.1.353:
// default with --fallback-model sonnet goes from claude-opus-5-5 to
// claude-sonnet-5-5); a 400 no heal mends switches to it as a last
// resort, a 403 does not; a fallback that names the model itself
// leaves the step down.
func TestStepDownAndFallbackModel(t *testing.T) {
	only := func(status int, typ, msg string) func(string) (int, string, string) {
		return func(model string) (int, string, string) {
			if model == "claude-opus-5-6" {
				return status, typ, msg
			}
			return 0, "", ""
		}
	}
	for _, c := range []struct {
		name     string
		fallback string
		refuse   func(string) (int, string, string)
		asked    string
		reason   string
	}{
		{"404", "sonnet", only(404, "not_found_error", "model: x"), "claude-opus-5-6 claude-sonnet-5-6", "model_not_found"},
		{"400", "sonnet", only(400, "invalid_request_error", "messages: text content blocks must be non-empty"),
			"claude-opus-5-6 claude-opus-5-6 claude-opus-5-6 claude-opus-5-6 claude-sonnet-5-6", "last_resort"},
		{"403", "sonnet", only(403, "permission_error", "nope"), "claude-opus-5-6", ""},
		{"same", "opus", only(404, "not_found_error", "model: x"), "claude-opus-5-6 claude-opus-5-5", "model_not_found"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := &stepGateway{refuse: c.refuse}
			e := stepEnv(t, g)
			e.model(t, "opus")
			e.sessionSettings(t, map[string]any{"fallbackModel": []string{c.fallback}})
			tr := e.runTurn(t, "hello", client.SubmitOptions{})
			if g.asked() != c.asked {
				t.Fatalf("asked %q, want %q (turn %s %q)", g.asked(), c.asked, tr.Status, tr.Error)
			}
			fbs := fallbackEvents(t, e)
			if c.reason == "" {
				if tr.Status == "COMPLETED" || len(fbs) != 0 {
					t.Fatalf("turn = %s, events %v", tr.Status, fbs)
				}
				return
			}
			if tr.Status != "COMPLETED" || len(fbs) != 1 || fbs[0]["fallback_reason"] != c.reason {
				t.Fatalf("turn = %s %q, events %v", tr.Status, tr.Error, fbs)
			}
		})
	}
}

// Claude Code 2.1.353 (probes of 2026-12-21, capture
// cc-2.1.353/model-step-down, "after an answered turn"): a last-resort
// step down is remembered for the session: the later turns go to the
// previous model without asking the newest again, and each has the
// notice. sxh asked the newest model again every turn.
func TestStepDownLastResortIsRemembered(t *testing.T) {
	g := &stepGateway{refuse: refuseNewest(403, "permission_error", "nope")}
	e := stepEnv(t, g)
	e.model(t, "opus")
	for i, want := range []string{"claude-opus-5-6 claude-opus-5-5", "claude-opus-5-6 claude-opus-5-5 claude-opus-5-5"} {
		tr := e.runTurn(t, "hello", client.SubmitOptions{})
		if tr.Status != "COMPLETED" || tr.Result != "served by claude-opus-5-5" || g.asked() != want {
			t.Fatalf("turn %d = %s %q, asked %q, want %q", i+1, tr.Status, tr.Result, g.asked(), want)
		}
	}
	fbs := fallbackEvents(t, e)
	notice := "Switched to claude-opus-5-5 because claude-opus-5-6 returned an error that could not be retried (403 nope)"
	if len(fbs) != 2 || fbs[1]["fallback_reason"] != "last_resort" || fbs[1]["notice"] != notice || fbs[0]["notice"] != notice {
		t.Fatalf("fallback events %v", fbs)
	}
}

// Once the newest model answered in the session, an error that cannot
// be retried is the turn's error and not a reason to step down (Claude
// Code 2.1.353: a 403 after an answered turn made one request and
// failed with "API Error: 403 nope"; an unrecognized 400 made its four
// requests and failed). A 404 still steps down. sxh stepped down for
// all three.
func TestNoLastResortStepDownAfterAnAnswer(t *testing.T) {
	var mu sync.Mutex
	status, typ, msg := 0, "", ""
	set := func(s int, ty, m string) {
		mu.Lock()
		status, typ, msg = s, ty, m
		mu.Unlock()
	}
	g := &stepGateway{refuse: func(model string) (int, string, string) {
		mu.Lock()
		defer mu.Unlock()
		if model != "claude-opus-5-6" {
			return 0, "", ""
		}
		return status, typ, msg
	}}
	e := stepEnv(t, g)
	e.model(t, "opus")
	if tr := e.runTurn(t, "one", client.SubmitOptions{}); tr.Result != "served by claude-opus-5-6" {
		t.Fatalf("turn 1 = %s %q", tr.Status, tr.Result)
	}
	asked := "claude-opus-5-6"
	set(403, "permission_error", "nope")
	asked += " claude-opus-5-6"
	if tr := e.runTurn(t, "two", client.SubmitOptions{}); tr.Status == "COMPLETED" || g.asked() != asked {
		t.Fatalf("after a 403: turn = %s %q, asked %q, want %q", tr.Status, tr.Result, g.asked(), asked)
	}
	set(400, "invalid_request_error", "messages: something is wrong")
	asked += strings.Repeat(" claude-opus-5-6", 4)
	if tr := e.runTurn(t, "three", client.SubmitOptions{}); tr.Status == "COMPLETED" || g.asked() != asked {
		t.Fatalf("after a 400: turn = %s %q, asked %q, want %q", tr.Status, tr.Result, g.asked(), asked)
	}
	if fbs := fallbackEvents(t, e); len(fbs) != 0 {
		t.Fatalf("fallback events %v", fbs)
	}
	set(404, "not_found_error", "model: claude-opus-5-6")
	asked += " claude-opus-5-6 claude-opus-5-5"
	if tr := e.runTurn(t, "four", client.SubmitOptions{}); tr.Result != "served by claude-opus-5-5" || g.asked() != asked {
		t.Fatalf("after a 404: turn = %s %q, asked %q, want %q", tr.Status, tr.Result, g.asked(), asked)
	}
	if fbs := fallbackEvents(t, e); len(fbs) != 1 || fbs[0]["fallback_reason"] != "model_not_found" {
		t.Fatalf("fallback events %v", fbs)
	}
}

// OWN-105: steps under availableModels and deniedModels (Claude Code
// 2.1.354): a step's model must be allowed, except that the default
// model, exempt from the list, may go to the one it replaced; an alias
// in fallbackModel stands for its family's newest allowed model.
func TestStepDownUnderModelSettings(t *testing.T) {
	for _, c := range []struct {
		name, model string
		settings    map[string]any
		want        string
	}{
		{"not allowed", "sonnet", map[string]any{"availableModels": []string{"claude-haiku-4-5", "claude-sonnet-5-6"}}, "claude-sonnet-5-6 claude-sonnet-5-6"},
		{"allowed", "sonnet", map[string]any{"availableModels": []string{"claude-haiku-4-5", "sonnet"}}, "claude-sonnet-5-6 claude-sonnet-5-5"},
		{"fallback alias", "sonnet", map[string]any{"availableModels": []string{"claude-sonnet-5-6", "claude-opus-4-8"}, "fallbackModel": []string{"haiku", "opus"}}, "claude-sonnet-5-6 claude-opus-4-8"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := &stepGateway{refuse: refuseNewest(404, "not_found_error", "model: x")}
			e := stepEnv(t, g)
			e.sessionSettings(t, c.settings)
			e.model(t, c.model)
			e.runTurn(t, "hello", client.SubmitOptions{})
			if g.asked() != c.want {
				t.Fatalf("asked %q, want %q", g.asked(), c.want)
			}
		})
	}
}

// /fast under availableModels: refused when the list names neither the
// fast model nor a session model with fast output, also when that is
// the exempt default (Claude Code's model_not_allowed).
func TestFastModeUnderModelSettings(t *testing.T) {
	g := &stepGateway{refuse: func(string) (int, string, string) { return 0, "", "" }}
	for list, ok := range map[string]bool{"claude-haiku-4-5": false, "opus": true, "claude-opus-5-5": true} {
		e := stepEnv(t, g)
		e.model(t, "claude-haiku-4-5")
		e.sessionSettings(t, map[string]any{"availableModels": []string{"claude-haiku-4-5", list}})
		res := e.fast(t, "on")
		if res.Changed != ok || !ok && res.Text != "Fast mode unavailable: Opus 5.5 is not in your organization's allowed models" {
			t.Errorf("list %s: %+v", list, res)
		}
	}
}

// model.list's default row is the one the settings give, and
// session.configure and session.get say when another model runs than the
// one named (feature model_notice).
func TestModelListAndNoticeUnderModelSettings(t *testing.T) {
	g := &stepGateway{refuse: func(string) (int, string, string) { return 0, "", "" }}
	e := stepEnv(t, g)
	ctx := context.Background()
	e.sessionSettings(t, map[string]any{"availableModels": []string{"claude-sonnet-4-6"}, "enforceAvailableModels": true})
	e.model(t, "sonnet")
	var got struct {
		ModelNotice string `json:"model_notice"`
	}
	if err := e.c.Do(ctx, "session.get", map[string]any{"session_id": e.sid}, &got); err != nil {
		t.Fatal(err)
	}
	if got.ModelNotice != `Model "sonnet" is restricted by your organization's settings. Using claude-sonnet-4-6 instead.` {
		t.Fatalf("notice %q", got.ModelNotice)
	}
	var list struct {
		Providers []struct {
			Name    string `json:"name"`
			Default string `json:"default_model"`
		} `json:"providers"`
		Session struct {
			Model string `json:"model"`
		} `json:"session"`
	}
	if err := e.c.Do(ctx, "model.list", map[string]any{"session_id": e.sid}, &list); err != nil {
		t.Fatal(err)
	}
	if list.Session.Model != "claude-sonnet-4-6" {
		t.Fatalf("list %+v", list)
	}
	e.runTurn(t, "hello", client.SubmitOptions{})
	if g.asked() != "claude-sonnet-4-6" {
		t.Fatalf("asked %q", g.asked())
	}
}
