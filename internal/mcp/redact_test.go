package mcp

import "testing"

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
