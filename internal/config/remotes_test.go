package config

import (
	"strings"
	"testing"
)

// REMOTE-02: remotes configuration rules.
func TestRemotesValidate(t *testing.T) {
	ok := Remote{URL: "ws://127.0.0.1:7601/ws", TokenEnv: "TOK", Workspace: "/src/p"}
	for _, c := range []struct {
		name string
		r    Remote
		want string // "" = valid
	}{
		{"loopback ws", ok, ""},
		{"http becomes ws", Remote{URL: "http://localhost:7601", Workspace: "/p"}, ""},
		{"wss anywhere", Remote{URL: "wss://build.example.com/ws", TokenHelper: "pass show sxh", Workspace: "/p"}, ""},
		{"clear text off loopback", Remote{URL: "ws://build.example.com/ws", Workspace: "/p"}, "clear text"},
		{"insecure allowed", Remote{URL: "ws://10.0.0.2:7601/ws", Workspace: "/p", InsecureTransport: true}, ""},
		{"bad scheme", Remote{URL: "ftp://h/", Workspace: "/p"}, "scheme"},
		{"credentials in url", Remote{URL: "wss://u:p@h/ws", Workspace: "/p"}, "credentials"},
		{"both tokens", Remote{URL: "wss://h/ws", TokenEnv: "A", TokenHelper: "b", Workspace: "/p"}, "not both"},
		{"relative workspace", Remote{URL: "wss://h/ws", Workspace: "p"}, "absolute"},
		{"bad git remote", Remote{URL: "wss://h/ws", Workspace: "/p", GitRemote: "-x"}, "git remote"},
	} {
		err := Remotes{Registry: map[string]Remote{"r": c.r}}.validate()
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if err := (Remotes{Default: "x", Registry: map[string]Remote{"r": ok}}).validate(); err == nil {
		t.Error("unknown default accepted")
	}
	u, _ := Remote{URL: "https://h.example.com"}.WebSocketURL()
	if u != "wss://h.example.com/ws" {
		t.Errorf("url %q", u)
	}
	if n, _, ok := (Remotes{Registry: map[string]Remote{"a": ok, "b": ok}}).Pick(); ok {
		t.Errorf("picked %q among two without a default", n)
	}
	if n, _, ok := (Remotes{Registry: map[string]Remote{"a": ok}}).Pick(); !ok || n != "a" {
		t.Errorf("only remote not picked")
	}
	if (Remote{}).GitRemoteName() != "origin" {
		t.Error("git remote default")
	}
}
