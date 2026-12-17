package providers

import (
	"net/url"
	"testing"
	"time"
)

// D347-66: on a custom base URL the wait for a first response ends with
// the stream idle timeout (5 minutes, raised by
// CLAUDE_STREAM_IDLE_TIMEOUT_MS) unless a header timeout was configured.
func TestFirstResponseWait(t *testing.T) {
	gw, _ := url.Parse("http://localhost:4000/v1/messages")
	fp, _ := url.Parse("https://api.anthropic.com/v1/messages")
	def := HTTPOptions{HeaderTimeout: DefaultHeaderTimeout, IdleTimeout: DefaultIdleTimeout}
	cases := []struct {
		name      string
		o         HTTPOptions
		u         *url.URL
		headerSet bool
		want      time.Duration
		idle      bool
	}{
		{"gateway default", def, gw, false, 5 * time.Minute, true},
		{"first party", def, fp, false, DefaultHeaderTimeout, false},
		{"API_TIMEOUT_MS set", def, gw, true, DefaultHeaderTimeout, false},
		{"raised idle", HTTPOptions{HeaderTimeout: DefaultHeaderTimeout, IdleTimeout: 15 * time.Minute}, gw, false, 15 * time.Minute, true},
		{"provider timeout", HTTPOptions{HeaderTimeout: 2 * time.Minute, IdleTimeout: DefaultIdleTimeout}, gw, false, 2 * time.Minute, false},
		{"idle off", HTTPOptions{HeaderTimeout: DefaultHeaderTimeout}, gw, false, DefaultHeaderTimeout, false},
	}
	for _, c := range cases {
		got, idle := FirstResponseWait(c.o, c.u, c.headerSet)
		if got != c.want || idle != c.idle {
			t.Errorf("%s: got %v %v, want %v %v", c.name, got, idle, c.want, c.idle)
		}
	}
}
