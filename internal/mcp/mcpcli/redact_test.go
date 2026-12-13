package mcpcli

import (
	"strings"
	"testing"
)

// TestGetAndAddRedactSecrets (D346-36; Claude Code 2.1.346): "sxh mcp
// add" and "sxh mcp get" print [REDACTED] for the header and
// environment values whose names look like secrets; other values are
// shown.
func TestGetAndAddRedactSecrets(t *testing.T) {
	te := newTestEnv(t)
	out, _, code := te.run("add", "-t", "http", "web", "https://example.invalid/mcp", "-H", "Authorization: Bearer abc123secret", "-H", "X-Region: eu")
	if code != 0 || strings.Contains(out, "abc123secret") ||
		!strings.Contains(out, "Headers: {\n  \"Authorization\": \"[REDACTED]\",\n  \"X-Region\": \"eu\"\n}\n") {
		t.Fatalf("add: %d\n%s", code, out)
	}
	out, _, _ = te.run("get", "web")
	if strings.Contains(out, "abc123secret") || !strings.Contains(out, "    Authorization: [REDACTED]\n") || !strings.Contains(out, "    X-Region: eu\n") {
		t.Fatalf("get web:\n%s", out)
	}
	te.run("add", "loc", "-e", "API_KEY=sk-live-0001", "REGION=eu", "--", "sxh-no-such-program")
	out, _, _ = te.run("get", "loc")
	if strings.Contains(out, "sk-live-0001") || !strings.Contains(out, "    API_KEY=[REDACTED]\n") || !strings.Contains(out, "    REGION=eu\n") {
		t.Fatalf("get loc:\n%s", out)
	}
}
