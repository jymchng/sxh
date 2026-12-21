package netx

import "testing"

// Claude Code 2.1.337's wording of a header value its runtime refuses
// ($Oo, bUi, kUi; docs/cc-parity/knowledge/09-settings-and-configuration.md).
func TestHeaderValueProblem(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"sk-ok", ""},
		{"  sk-ok\n", ""}, // trimmed, as fetch Headers do
		{"sk-a\nb", "it contains a line break at character 5 (6 characters on 2 lines)"},
		{" ab\r\ncd ", "it contains a line break at character 4 (8 characters on 2 lines)"},
		{"ab\x00c", "it contains a NUL byte at character 3 (4 characters)"},
		{"key\u201c", "it contains a typographic quote (U+201C) at character 4 (4 characters)"},
		{"\U0001F600x\u4e2d", "it contains a non-ASCII character at character 1 (3 characters)"},
		{"ab\u200bc", "it contains a zero-width character (U+200B) at character 3 (4 characters)"},
		{"a\x01b", "it contains a character the HTTP runtime does not accept (3 characters)"},
		{"caf\u00e9", ""}, // U+00E9 is a byte the runtime sends
	} {
		if got := HeaderValueProblem(c.in); got != c.want {
			t.Errorf("HeaderValueProblem(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	e := &HeaderValueError{Header: "X-Api-Key", Source: "ANTHROPIC_API_KEY", Msg: "Invalid X-Api-Key header value from ANTHROPIC_API_KEY: x."}
	if got := e.Text(); got != "Invalid API key · Fix external API key · Invalid X-Api-Key header value from ANTHROPIC_API_KEY: x." {
		t.Fatal(got)
	}
	for _, c := range []struct {
		e    HeaderValueError
		want string
	}{
		{HeaderValueError{Header: "Authorization", Source: "ANTHROPIC_AUTH_TOKEN"}, "Invalid auth token · Fix external auth token · "},
		{HeaderValueError{Header: "other", Source: "ANTHROPIC_CUSTOM_HEADERS", Custom: true}, "Invalid ANTHROPIC_CUSTOM_HEADERS · Fix the environment variable · "},
		{HeaderValueError{Header: "other", Source: "GW_TEAM"}, "Invalid request header from the environment · Fix the environment variable · "},
		{HeaderValueError{Header: "other", Source: "sxh"}, "API Error · "},
	} {
		if got := c.e.Text(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.e, got, c.want)
		}
	}
}
