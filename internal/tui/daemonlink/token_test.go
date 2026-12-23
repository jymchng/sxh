package daemonlink

import (
	"context"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// With auth.tokens set, the daemon's own machine works through
// SXH_AUTH_TOKEN: the socket client presents it, in the TUI and -p
// (Dial), in the SDK (DialUnix), and again after a reconnect. Without it
// the connection stays an observer. An unknown token is no error.
func TestLinkPresentsAuthToken(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Auth.Tokens = map[string]string{"tok-admin": "admin"}
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	create := func(do func(context.Context, string, any, any) error) error {
		return do(ctx, "session.create", map[string]any{"name": "s", "workspace_path": t.TempDir()}, nil)
	}
	for tok, ok := range map[string]bool{"": false, "wrong": false, "tok-admin": true} {
		c, err := client.DialUnix(ctx, d.Socket, client.Options{Token: tok})
		if err != nil {
			t.Fatalf("DialUnix with token %q: %v", tok, err)
		}
		if err := create(c.Do); (err == nil) != ok {
			t.Errorf("SDK, token %q: session.create = %v, want allowed %v", tok, err, ok)
		}
		c.Close()

		t.Setenv("SXH_AUTH_TOKEN", tok)
		l, err := Dial(ctx, Options{Socket: d.Socket, ClientID: "t" + tok})
		if err != nil {
			t.Fatalf("Dial with token %q: %v", tok, err)
		}
		lc, err := l.conn()
		if err != nil {
			t.Fatal(err)
		}
		if err := create(lc.Do); (err == nil) != ok {
			t.Errorf("link, token %q: session.create = %v, want allowed %v", tok, err, ok)
		}
		l.Close()
	}
}
