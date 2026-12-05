package providers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
)

// NET-23: discovery keeps one listing per session environment, fetched
// with that environment's headers; HTTPOptions take the environment's
// values for a request whose context carries one.
func TestDiscoveryAndOptionsPerEnv(t *testing.T) {
	var mu sync.Mutex
	var keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		keys = append(keys, r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = io.WriteString(w, `{"data":[{"id":"m-`+r.Header.Get("Authorization")[7:]+`"}]}`)
	}))
	defer srv.Close()
	keyOf := func(l netx.Lookup) string { v, _ := l("GW_KEY"); return v }
	d := &Discoverer{URL: srv.URL, Header: http.Header{"Authorization": {"Bearer proc"}}, Timeout: 2 * time.Second,
		FromEnv: func(l netx.Lookup) (string, http.Header) {
			return srv.URL, http.Header{"Authorization": {"Bearer " + keyOf(l)}}
		}}
	envs := netx.NewEnvs(netx.Config{}, func(string) (string, bool) { return "", false }, nil)
	ea, _ := envs.For([]netx.EnvLayer{{Values: map[string]string{"GW_KEY": "a"}}})
	eb, _ := envs.For([]netx.EnvLayer{{Values: map[string]string{"GW_KEY": "b"}}})
	for _, c := range []struct {
		ctx  context.Context
		want string
	}{{context.Background(), "m-proc"}, {netx.WithEnv(context.Background(), ea), "m-a"}, {netx.WithEnv(context.Background(), eb), "m-b"}, {netx.WithEnv(context.Background(), ea), "m-a"}} {
		ms, ok, err := d.Models(c.ctx)
		if !ok || err != nil || len(ms) != 1 || ms[0].ID != c.want {
			t.Fatalf("models %v %v %v, want %s", ms, ok, err, c.want)
		}
	}
	if len(keys) != 3 {
		t.Fatalf("fetches %v, want 3 (one per environment)", keys)
	}

	o := HTTPOptions{HeaderTimeout: time.Minute, FromEnv: func(l netx.Lookup) (EnvConfig, error) {
		return EnvConfig{APIKey: keyOf(l), HeaderTimeout: time.Second}, nil
	}}
	if _, ec, _ := o.ForContext(context.Background()); ec != nil {
		t.Fatal("env config without a session environment")
	}
	got, ec, err := o.ForContext(netx.WithEnv(context.Background(), ea))
	if err != nil || ec == nil || ec.APIKey != "a" || got.HeaderTimeout != time.Second {
		t.Fatalf("ForContext = %+v %+v %v", got, ec, err)
	}
}
