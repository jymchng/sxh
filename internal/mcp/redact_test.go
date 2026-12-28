package mcp

import (
	"strings"
	"testing"
)

// TestSensitiveKey: the names Claude Code 2.1.346 redacts in `mcp get`
// and `mcp add` (live probe, knowledge 08-mcp) and the ones it shows.
func TestSensitiveKey(t *testing.T) {
	for _, k := range []string{"Authorization", "X-Api-Key", "API_TOKEN", "MY_SECRET", "PASSWORD", "SESSION_ID", "CREDENTIALS", "PASSWD", "APIKEY",
		"Cookie", "Proxy-Authorization", "X-Credential", "Private-Token"} {
		if !SensitiveKey(k) {
			t.Errorf("%s is shown", k)
		}
	}
	for _, k := range []string{"X-Plain", "KEY", "AUTH", "PRIVATE", "DB_URL", "X-Auth", "X-Session", "X-Pass", "User-Agent"} {
		if SensitiveKey(k) {
			t.Errorf("%s is redacted", k)
		}
	}
	o := RedactObject(Object{{Key: "Authorization", Value: []byte(`"Bearer x"`)}, {Key: "X-Plain", Value: []byte(`"hello"`)}})
	if got, _ := o.MarshalJSON(); string(got) != `{"Authorization":"[REDACTED]","X-Plain":"hello"}` {
		t.Errorf("object = %s", got)
	}
}

// OWN-122: a server's URL can hold a key in its query or its userinfo,
// and Go's errors print the URL: the error is stored, logged and told
// to the model without them.
func TestRedactURLs(t *testing.T) {
	for in, want := range map[string]string{
		`Post "https://user:pass@mcp.example/sse?api_key=SECRET1&x=2": dial tcp: connection refused`: `Post "https://[REDACTED]@mcp.example/sse?api_key=[REDACTED]&x=[REDACTED]": dial tcp: connection refused`,
		`Get "http://127.0.0.1:9/mcp": connection refused`:                                           `Get "http://127.0.0.1:9/mcp": connection refused`,
		`see https://h.example/p?token=abc.`:                                                         `see https://h.example/p?token=[REDACTED].`,
		`wss://tok@h.example/x#frag`:                                                                 `wss://[REDACTED]@h.example/x#[REDACTED]`,
		`fork/exec /nonexistent/server: no such file or directory`:                                   `fork/exec /nonexistent/server: no such file or directory`,
		`bad http://%zz@h/?k=SECRET2`:                                                                `bad http://[REDACTED]`,
	} {
		got := RedactURLs(in)
		if got != want {
			t.Errorf("RedactURLs(%q) = %q, want %q", in, got, want)
		}
		for _, secret := range []string{"SECRET1", "SECRET2", "pass", "abc", "tok@", "frag"} {
			if strings.Contains(got, secret) {
				t.Errorf("%q still holds %q", got, secret)
			}
		}
	}
}
