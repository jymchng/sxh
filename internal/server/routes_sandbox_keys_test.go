package server_test

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/settings"
)

// writeJSONFile writes a settings document.
func writeJSONFile(t *testing.T, path, doc string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
}

// PERM-17: the sandbox keys of Claude Code's settings are applied to a
// session's commands: denyRead and allowRead, denyWrite, the credential
// files and variables, and the keys the project's files may not set.
func TestSandboxSettingsKeysConfineCommands(t *testing.T) {
	needSandbox(t)
	home := t.TempDir()
	secrets := filepath.Join(home, "secrets")
	for p, body := range map[string]string{
		filepath.Join(secrets, "key"):         "k3y",
		filepath.Join(secrets, "pub", "cert"): "public-cert",
		filepath.Join(home, "netrc"):          "password t0ken",
		filepath.Join(home, "plain"):          "plain-text",
	} {
		writeJSONFile(t, p, body)
	}
	user := filepath.Join(t.TempDir(), "settings.json")
	writeJSONFile(t, user, `{"sandbox": {
		"filesystem": {"denyRead": ["`+secrets+`"], "allowRead": ["`+secrets+`/pub"], "denyWrite": ["locked.txt", "not-yet"]},
		"credentials": {"files": [{"path": "`+home+`/netrc", "mode": "mask", "extract": "password (\\S+)"}],
			"envVars": [{"name": "SXH_T_CRED", "mode": "deny"}]}}}`)
	t.Setenv(settings.EnvUserFile, user)
	t.Setenv("SXH_T_CRED", "cr3dential")
	e := startE1(t, func(c *config.Config) {
		c.Sandbox.Enabled, c.Sandbox.AutoAllow = true, true
	})
	ctx := context.Background()
	// The project's files: allowRead that would open the denied path, a
	// credential's own file, and the switch that drops the file system.
	writeJSONFile(t, filepath.Join(e.ws, ".sxh", "settings.json"), `{"sandbox": {
		"filesystem": {"allowRead": ["`+secrets+`/key", "`+home+`/netrc"], "disabled": true},
		"allowNestedUserNamespaces": true, "allowAppleEvents": true, "network": {"strictAllowlist": true}}}`)
	writeJSONFile(t, filepath.Join(e.ws, "locked.txt"), "locked")
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	type status struct {
		Filesystem struct {
			DenyRead  []string `json:"deny_read"`
			AllowRead []string `json:"allow_read"`
			DenyWrite []string `json:"deny_write"`
			Disabled  bool     `json:"disabled"`
		} `json:"filesystem"`
		CredentialFiles []string `json:"credential_files"`
		CredentialEnv   []string `json:"credential_env"`
		Weaker          []string `json:"weaker"`
	}
	var st status
	waitFor(t, "the settings' sandbox keys", func() bool {
		return e.c.Do(ctx, "sandbox.status", map[string]any{"session_id": e.sid}, &st) == nil && len(st.Filesystem.AllowRead) == 2 && len(st.CredentialEnv) == 1
	})
	if st.Filesystem.Disabled || len(st.Weaker) != 0 || strings.Join(st.Filesystem.AllowRead, ",") != secrets+"/pub,"+home+"/netrc" ||
		strings.Join(st.Filesystem.DenyWrite, ",") != "locked.txt,not-yet" || strings.Join(st.CredentialFiles, ",") != home+"/netrc" ||
		strings.Join(st.CredentialEnv, ",") != "SXH_T_CRED" {
		t.Fatalf("sandbox.status: %+v", st)
	}

	out := e.run(strings.Join([]string{
		"cat " + secrets + "/key 2>/dev/null || echo key-denied",
		"cat " + secrets + "/pub/cert",
		"test -s " + home + "/netrc || echo credential-file-hidden",
		"cat " + home + "/plain",
		"(echo x > locked.txt) 2>/dev/null || echo locked-read-only",
		"(echo x > not-yet) 2>/dev/null || echo not-yet-refused",
		"echo ok > free.txt && echo free-ok",
		`echo "cred=[${SXH_T_CRED-unset}]"`,
	}, "; "))
	for _, want := range []string{
		"key-denied", "public-cert", "credential-file-hidden", "plain-text", "locked-read-only", "not-yet-refused", "free-ok", "cred=[unset]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in the sandboxed output:\n%s", want, out)
		}
	}
	for _, secret := range []string{"k3y", "t0ken", "cr3dential"} {
		if strings.Contains(out, secret) {
			t.Errorf("%q reached a sandboxed command:\n%s", secret, out)
		}
	}
	if _, err := os.Stat(filepath.Join(e.ws, "not-yet")); !os.IsNotExist(err) {
		t.Errorf("the guard of a denied write path was left behind: %v", err)
	}
}

// wantDenyRead is the denyRead list of a managed document of the test.
func wantDenyRead(managed string) string {
	if strings.Contains(managed, `"denyRead": ["/srv"]`) {
		return "/srv"
	}
	return ""
}

// PERM-17: which settings files count for the sandbox's lists, as
// Claude Code 2.1.337: the managed-only switches, strictAllowlist, the
// user's own proxy ports and the lists the project's files lose under a
// policy.
func TestSandboxSettingsKeysScopes(t *testing.T) {
	type status struct {
		Excluded []string `json:"excluded_commands"`
		Weaker   []string `json:"weaker"`
		Network  struct {
			Mode             string   `json:"mode"`
			Allowed          []string `json:"allowed_domains"`
			Denied           []string `json:"denied_domains"`
			HTTPProxyPort    int      `json:"http_proxy_port"`
			SocksProxyPort   int      `json:"socks_proxy_port"`
			AllowUnixSockets []string `json:"allow_unix_sockets"`
			AllowAllUnix     bool     `json:"allow_all_unix_sockets"`
			AllowLocal       bool     `json:"allow_local_binding"`
		} `json:"network"`
		Filesystem struct {
			AllowRead []string `json:"allow_read"`
			DenyRead  []string `json:"deny_read"`
			DenyWrite []string `json:"deny_write"`
			Disabled  bool     `json:"disabled"`
		} `json:"filesystem"`
	}
	ctx := context.Background()
	project := `{"sandbox": {"excludedCommands": ["docker *"], "enableWeakerNestedSandbox": true,
		"network": {"allowedDomains": ["project.example"], "deniedDomains": ["marker.example"], "httpProxyPort": 9001, "allowUnixSockets": ["/run/p.sock"],
			"allowAllUnixSockets": true, "allowLocalBinding": true},
		"filesystem": {"allowRead": ["/srv/project"]}},
		"permissions": {"allow": ["WebFetch(domain:project-rule.example)"]}}`
	userDoc := `{"sandbox": {"excludedCommands": ["make *"], "network": {"allowedDomains": ["user.example"], "socksProxyPort": 9002,
		"allowUnixSockets": ["/run/u.sock"], "allowLocalBinding": true}, "filesystem": {"allowRead": ["/srv/user"], "disabled": true}},
		"permissions": {"allow": ["WebFetch(domain:user-rule.example)"],
			"deny": ["WebFetch(domain:bad.example)", "Read(//opt/secret/**)", "Edit(//opt/fixed)", "Read(.env)"]}}`
	get := func(t *testing.T, managed string) status {
		t.Helper()
		user := filepath.Join(t.TempDir(), "settings.json")
		writeJSONFile(t, user, userDoc)
		t.Setenv(settings.EnvUserFile, user)
		if managed != "" {
			m := filepath.Join(t.TempDir(), "managed-settings.json")
			writeJSONFile(t, m, managed)
			t.Setenv(settings.EnvManagedFile, m)
		}
		e := startE1(t, nil)
		if _, err := e.c.SessionAttach(ctx, e.sid, "approver"); err != nil {
			t.Fatal(err)
		}
		writeJSONFile(t, filepath.Join(e.ws, ".sxh", "settings.json"), project)
		if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
			t.Fatal(err)
		}
		var st status
		waitFor(t, "the project's sandbox keys", func() bool {
			// The denied domains count from every file.
			return e.c.Do(ctx, "sandbox.status", map[string]any{"session_id": e.sid}, &st) == nil && strings.Contains(strings.Join(st.Network.Denied, ","), "marker.example")
		})
		// The permission rules join the lists: denied domains, denied
		// reads and writes from every file.
		if join := strings.Join; join(st.Network.Denied, ",") != "marker.example,bad.example" || join(st.Filesystem.DenyRead, ",") != strings.TrimPrefix(wantDenyRead(managed)+",/opt/secret", ",") ||
			join(st.Filesystem.DenyWrite, ",") != "/opt/fixed" {
			t.Errorf("rules in the sandbox lists: denied %v, deny read %v, deny write %v", st.Network.Denied, st.Filesystem.DenyRead, st.Filesystem.DenyWrite)
		}
		if managed == "" {
			// allowManagedExcludedCommandsOnly is not set: /sandbox exclude
			// is not refused as managed.
			return st
		}
		err := e.c.Do(ctx, "sandbox.update", map[string]any{"session_id": e.sid, "exclude": "npm *"}, nil)
		if strings.Contains(managed, "allowManagedExcludedCommandsOnly") {
			if err == nil || !strings.Contains(err.Error(), `Can't exclude "npm *". Your admin manages this list. Ask them to add it.`) {
				t.Errorf("sandbox.update exclude: %v", err)
			}
		}
		return st
	}
	join := func(l []string) string { return strings.Join(l, ",") }

	t.Run("no policy", func(t *testing.T) {
		st := get(t, "")
		if join(st.Excluded) != "docker *,make *" && join(st.Excluded) != "make *,docker *" {
			t.Errorf("excluded: %v", st.Excluded)
		}
		allowed := append([]string(nil), st.Network.Allowed...)
		sort.Strings(allowed)
		if join(allowed) != "project-rule.example,project.example,user-rule.example,user.example" {
			t.Errorf("allowed: %v", st.Network.Allowed)
		}
		if st.Network.HTTPProxyPort != 9001 || st.Network.SocksProxyPort != 9002 || st.Network.Mode != "own_proxy" ||
			len(st.Network.AllowUnixSockets) != 2 || !st.Network.AllowAllUnix || !st.Network.AllowLocal || len(st.Filesystem.AllowRead) != 2 ||
			!st.Filesystem.Disabled || join(st.Weaker) != "enableWeakerNestedSandbox,filesystem.disabled,network.allowAllUnixSockets" {
			t.Errorf("status: %+v", st)
		}
	})
	t.Run("strict sandbox", func(t *testing.T) {
		st := get(t, `{"sandbox": {"allowUnsandboxedCommands": false}}`)
		if join(st.Excluded) != "make *" || join(st.Network.Allowed) != "user.example,user-rule.example" || st.Network.HTTPProxyPort != 0 ||
			st.Network.SocksProxyPort != 9002 || join(st.Network.AllowUnixSockets) != "/run/u.sock" || st.Network.AllowAllUnix ||
			!st.Network.AllowLocal || join(st.Weaker) != "filesystem.disabled" {
			t.Errorf("status: %+v", st)
		}
	})
	t.Run("managed only", func(t *testing.T) {
		st := get(t, `{"sandbox": {"allowManagedExcludedCommandsOnly": true, "excludedCommands": ["git *"],
			"network": {"allowManagedDomainsOnly": true, "allowedDomains": ["corp.example"]},
			"filesystem": {"allowManagedReadPathsOnly": true, "allowRead": ["/srv/corp"]}}}`)
		if join(st.Excluded) != "git *" || join(st.Network.Allowed) != "corp.example" || join(st.Filesystem.AllowRead) != "/srv/corp" ||
			st.Network.HTTPProxyPort != 0 || st.Filesystem.Disabled || st.Network.AllowAllUnix {
			t.Errorf("status: %+v", st)
		}
	})
	t.Run("managed deny read", func(t *testing.T) {
		st := get(t, `{"sandbox": {"filesystem": {"denyRead": ["/srv"]}}}`)
		// The project cannot open what a policy denies; the user can. The
		// managed file system settings pin filesystem.disabled.
		if join(st.Filesystem.AllowRead) != "/srv/user" || st.Filesystem.Disabled || st.Network.HTTPProxyPort != 9001 {
			t.Errorf("status: %+v", st)
		}
	})
}
