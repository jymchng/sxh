package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sxh-io/sxh/internal/config"

	"github.com/sxh-io/sxh/pkg/client"
)

// bashOutputMaxChars of the session's settings sizes what a Bash command
// sends inline: above it the output is saved and the model gets the
// <persisted-output> preview; Claude Code clamps the value to 4000-128000
// (CONF-90).
func TestBashOutputMaxCharsSetting(t *testing.T) {
	e := startE1(t, nil)
	// 2000 lines of seq are 8893 characters: inline by default.
	if out := e.run("seq 1 2000"); strings.Contains(out, "<persisted-output>") {
		t.Fatalf("default limit saved %d characters", len(out))
	}
	// 10 clamps to 4000.
	ctx := context.Background()
	if _, err := e.c.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Settings: map[string]any{"bashOutputMaxChars": 10}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionAttach(ctx, e.sid, "controller"); err != nil {
		t.Fatal(err)
	}
	if out := e.run("seq 1 900"); strings.Contains(out, "<persisted-output>") {
		t.Fatalf("3591 characters were saved under a limit clamped to 4000: %.120q", out)
	}
	if out := e.run("seq 1 2000"); !strings.HasPrefix(out, "\n<persisted-output>\nOutput too large (") {
		t.Fatalf("8893 characters were not saved under a limit of 4000: %.120q", out)
	}
}

// skipWebFetchPreflight of the session's settings turns off the domain
// safety check before web_fetch, as the daemon's web.fetch.skip_preflight
// does (CONF-90).
func TestSkipWebFetchPreflightSetting(t *testing.T) {
	var hits atomic.Int32
	check := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"can_fetch":false}`))
	}))
	defer check.Close()
	e := startE1(t, func(c *config.Config) {
		c.Permissions.Rules = append(c.Permissions.Rules, config.RuleConfig{Tools: []string{"web_fetch"}, Effect: "allow"})
		c.Web.Fetch.PreflightURL = check.URL + "/?domain="
	})
	fetch := func(host string) string {
		return e.shellTool("web_fetch", map[string]any{"url": "https://" + host + "/", "prompt": "summarize"})
	}
	if fetch("one.invalid"); hits.Load() != 1 {
		t.Fatalf("preflight requests without the setting: %d", hits.Load())
	}
	ctx := context.Background()
	if _, err := e.c.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Settings: map[string]any{"skipWebFetchPreflight": true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionAttach(ctx, e.sid, "controller"); err != nil {
		t.Fatal(err)
	}
	if fetch("two.invalid"); hits.Load() != 1 {
		t.Fatalf("preflight requests with skipWebFetchPreflight: %d", hits.Load())
	}
}
