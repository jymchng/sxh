package sxhhome

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// STORE-13: a Secret never shows in a formatted string, a log line or a
// JSON document.
func TestSecretNeverPrints(t *testing.T) {
	const value = "sk-test-do-not-print-0123456789"
	s := Secret(value)
	tok := OAuthTokens{AccessToken: s, RefreshToken: s}
	var logged bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logged, nil))
	log.Info("tokens", "secret", s, "tokens", tok, "ptr", &tok)
	slog.New(slog.NewTextHandler(&logged, nil)).Info("tokens", "secret", s, "tokens", tok)
	js, err := json.Marshal(map[string]any{"s": s, "t": tok, "c": Credentials{ClaudeAiOauth: &tok}})
	if err != nil {
		t.Fatal(err)
	}
	forms := []string{
		fmt.Sprint(s), fmt.Sprintf("%s", s), fmt.Sprintf("%v", s), fmt.Sprintf("%+v", s), fmt.Sprintf("%#v", s),
		fmt.Sprintf("%q", s), fmt.Sprintf("%x", s), fmt.Sprintf("%X", s), fmt.Sprintf("%d", s),
		fmt.Sprintf("%v", tok), fmt.Sprintf("%+v", tok), fmt.Sprintf("%#v", tok), fmt.Sprintf("%v", &tok),
		fmt.Sprintf("%+v", Credentials{ClaudeAiOauth: &tok, MCPOAuth: map[string]MCPOAuthEntry{"m": {AccessToken: s, ClientSecret: s}}}),
		fmt.Sprint(fmt.Errorf("failed with %v", s)),
		logged.String(), string(js),
	}
	hexed := fmt.Sprintf("%x", value)
	for _, f := range forms {
		if strings.Contains(f, value) || strings.Contains(strings.ToLower(f), hexed) {
			t.Fatalf("the secret is printed in %q", f)
		}
	}
	if !strings.Contains(string(js), "[redacted]") || s.Reveal() != value {
		t.Fatalf("json = %s", js)
	}
}

// STORE-13: .credentials.json is written with mode 0600 in a 0700
// directory, keeps Claude Code's shape and the keys it does not know,
// and is refused when others can read it.
func TestCredentialsFile(t *testing.T) {
	l := At(filepath.Join(t.TempDir(), "home"))
	c, err := l.ReadCredentials()
	if err != nil || c.ClaudeAiOauth != nil {
		t.Fatalf("missing file: %+v %v", c, err)
	}
	in := &Credentials{
		ClaudeAiOauth: &OAuthTokens{AccessToken: "access-EXAMPLE", RefreshToken: "refresh-EXAMPLE", ExpiresAt: 1790000000000,
			Scopes: []string{"user:inference", "user:profile"}, SubscriptionType: "max", RateLimitTier: "default"},
		MCPOAuth: map[string]MCPOAuthEntry{"srv|abc": {ServerName: "srv", ServerURL: "https://mcp.example.test", AccessToken: "mcp-EXAMPLE", ExpiresAt: 1}},
		Extra:    map[string]json.RawMessage{"futureKey": json.RawMessage(`{"a":1}`)},
	}
	if err := l.WriteCredentials(in); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(l.CredentialsPath())
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", fi, err)
	}
	if di, _ := os.Stat(l.Root); di.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode %v", di.Mode().Perm())
	}
	if filepath.Base(l.CredentialsPath()) != ".credentials.json" {
		t.Fatal(l.CredentialsPath())
	}
	raw, _ := os.ReadFile(l.CredentialsPath())
	var shape map[string]map[string]any
	if err := json.Unmarshal(raw, &shape); err != nil {
		t.Fatal(err)
	}
	o := shape["claudeAiOauth"]
	if o["accessToken"] != "access-EXAMPLE" || o["refreshToken"] != "refresh-EXAMPLE" || o["expiresAt"] != float64(1790000000000) ||
		o["subscriptionType"] != "max" || len(o["scopes"].([]any)) != 2 {
		t.Fatalf("file shape = %s", raw)
	}
	if shape["futureKey"]["a"] != float64(1) || shape["mcpOAuth"]["srv|abc"].(map[string]any)["serverName"] != "srv" {
		t.Fatalf("file shape = %s", raw)
	}
	got, err := l.ReadCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if got.ClaudeAiOauth.AccessToken.Reveal() != "access-EXAMPLE" || got.MCPOAuth["srv|abc"].AccessToken.Reveal() != "mcp-EXAMPLE" || string(got.Extra["futureKey"]) != `{"a":1}` {
		t.Fatalf("round trip lost data")
	}
	// No temporary file is left beside it.
	ents, _ := os.ReadDir(l.Root)
	if len(ents) != 1 {
		t.Fatalf("files beside the credentials: %v", ents)
	}
	// Readable by others: refused, and the error names no content.
	if err := os.Chmod(l.CredentialsPath(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.ReadCredentials(); err == nil || strings.Contains(err.Error(), "EXAMPLE") {
		t.Fatalf("a world-readable credentials file was read: %v", err)
	}
	_ = os.Chmod(l.CredentialsPath(), 0o600)
	// Broken JSON: the error does not quote the file.
	if err := os.WriteFile(l.CredentialsPath(), []byte(`{"claudeAiOauth": "access-EXAMPLE`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := l.ReadCredentials(); err == nil || strings.Contains(err.Error(), "EXAMPLE") {
		t.Fatalf("error quotes the file: %v", err)
	}
	if err := l.RemoveCredentials(); err != nil {
		t.Fatal(err)
	}
	if err := l.RemoveCredentials(); err != nil {
		t.Fatal(err)
	}
}

// STORE-13: the account keys live in the global file under Claude
// Code's names, beside the keys sxh writes, and a sign-out removes them.
func TestAccountKeysOfGlobalFile(t *testing.T) {
	l := At(filepath.Join(t.TempDir(), "home"))
	role := "admin"
	err := l.UpdateGlobal(func(g *Global) error {
		g.NumStartups = 3
		return g.SetAccount(&AccountState{
			UserID: "0000", MachineID: "1111",
			OAuthAccount:             &OAuthAccount{AccountUUID: "acc", EmailAddress: "person@example.test", OrganizationUUID: "org", WorkspaceRole: &role, BillingType: "stripe_subscription"},
			CustomAPIKeyResponses:    &APIKeyResponses{Approved: []string{"abcd"}, Rejected: []string{}},
			CachedGrowthBookFeatures: json.RawMessage(`{"flag":true}`), CachedGrowthBookFeaturesAt: 5,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(l.GlobalFile())
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"numStartups", "userID", "machineID", "oauthAccount", "customApiKeyResponses", "cachedGrowthBookFeatures", "cachedGrowthBookFeaturesAt"} {
		if _, ok := top[k]; !ok {
			t.Errorf("global file lacks %s: %s", k, raw)
		}
	}
	if fi, _ := os.Stat(l.GlobalFile()); fi.Mode().Perm() != 0o600 {
		t.Fatalf("global file mode %v", fi.Mode().Perm())
	}
	g, err := l.ReadGlobal()
	if err != nil {
		t.Fatal(err)
	}
	a, err := g.Account()
	if err != nil || a.OAuthAccount == nil || a.OAuthAccount.EmailAddress != "person@example.test" || *a.OAuthAccount.WorkspaceRole != "admin" ||
		a.UserID != "0000" || string(a.CachedGrowthBookFeatures) != `{"flag":true}` || a.CustomAPIKeyResponses.Approved[0] != "abcd" {
		t.Fatalf("account = %+v (%v)", a, err)
	}
	if err := l.UpdateGlobal(func(g *Global) error { return g.SetAccount(nil) }); err != nil {
		t.Fatal(err)
	}
	g, _ = l.ReadGlobal()
	if a, _ := g.Account(); a.OAuthAccount != nil || a.UserID != "" || g.NumStartups != 3 {
		t.Fatalf("after sign-out: %+v, startups %d", a, g.NumStartups)
	}
}

// STORE-13: the telemetry queue, the statsig cache and the served
// settings have their files, private, in Claude Code's names.
func TestTelemetryStatsigAndServedSettings(t *testing.T) {
	l := At(filepath.Join(t.TempDir(), "home"))
	if err := l.WriteTelemetryBatch("ses_1", "batch-1", []TelemetryEvent{{EventType: "example", EventData: json.RawMessage(`{"n":1}`)}}); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(l.Root, "telemetry", "1p_failed_events.ses_1.batch-1.json")
	if fi, err := os.Stat(want); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("telemetry file: %v %v", fi, err)
	}
	batches, err := l.ReadTelemetryBatches()
	if err != nil || len(batches) != 1 || batches[filepath.Base(want)][0].EventType != "example" {
		t.Fatalf("batches = %v (%v)", batches, err)
	}
	if err := l.RemoveTelemetry(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(l.Root, "telemetry")); !os.IsNotExist(err) {
		t.Fatal("telemetry directory still there")
	}

	if err := l.WriteStatsig("statsig.cached.evaluations.1a2b", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(l.Root, "statsig", "statsig.cached.evaluations.1a2b")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("statsig file: %v %v", fi, err)
	}
	if b, err := l.ReadStatsig("statsig.cached.evaluations.1a2b"); err != nil || string(b) != "{}" {
		t.Fatalf("statsig read: %q %v", b, err)
	}
	for _, bad := range []string{"../x", "statsig.../../x", "other.file", "statsig./etc"} {
		if err := l.WriteStatsig(bad, nil); err == nil {
			t.Errorf("statsig name %q accepted", bad)
		}
	}

	if r, err := l.ReadRemoteSettings(); r != nil || err != nil {
		t.Fatalf("missing remote settings: %v %v", r, err)
	}
	if err := l.WriteRemoteSettings(&RemoteSettings{UUID: "u", Checksum: "c", Settings: json.RawMessage(`{"cleanupPeriodDays":90}`)}); err != nil {
		t.Fatal(err)
	}
	if err := l.WritePolicyLimits(&PolicyLimits{Restrictions: map[string]PolicyRestriction{"allow_remote_sessions": {Allowed: false}}}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"remote-settings.json", "policy-limits.json"} {
		if fi, err := os.Stat(filepath.Join(l.Root, name)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", name, fi, err)
		}
	}
	r, _ := l.ReadRemoteSettings()
	p, _ := l.ReadPolicyLimits()
	if r == nil || r.Checksum != "c" || p == nil || p.Restrictions["allow_remote_sessions"].Allowed {
		t.Fatalf("served settings: %+v %+v", r, p)
	}
}

// STORE-13: the account storage is unwired. No package outside sxhhome
// uses it, and sxhhome imports no network code, so nothing can be sent
// anywhere. Wiring it is a decision: this test has to change with it.
func TestAccountStorageIsUnwired(t *testing.T) {
	unwired := []string{
		"ReadCredentials", "WriteCredentials", "RemoveCredentials", "CredentialsPath", "Credentials", "OAuthTokens", "MCPOAuthEntry",
		"OAuthAccount", "AccountState", "APIKeyResponses", "SetAccount", "Account",
		"TelemetryEvent", "TelemetryPath", "WriteTelemetryBatch", "ReadTelemetryBatches", "RemoveTelemetry",
		"StatsigPath", "WriteStatsig", "ReadStatsig",
		"RemoteSettings", "PolicyLimits", "PolicyRestriction", "WriteRemoteSettings", "ReadRemoteSettings", "WritePolicyLimits", "ReadPolicyLimits",
		"Secret",
	}
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	for _, dir := range []string{"internal", "cmd", "pkg", "tests"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if filepath.Base(path) == "sxhhome" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if !bytes.Contains(src, []byte("internal/sxhhome")) {
				return nil
			}
			for _, name := range unwired {
				for _, use := range []string{"sxhhome." + name + "(", "sxhhome." + name + "{", "sxhhome." + name + ")", "sxhhome." + name + " ", "sxhhome." + name + "\n",
					"." + name + "(", "*sxhhome." + name} {
					if name == "Account" && use == "."+name+"(" {
						continue // too common a method name to match on its own
					}
					if strings.HasPrefix(use, ".") && !isHomeMethod(name) {
						continue
					}
					if bytes.Contains(src, []byte(use)) {
						t.Errorf("%s uses the unwired account storage (%s)", path, strings.TrimSpace(use))
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// The package itself imports nothing that talks to a network.
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range pkgs {
		for name, f := range pkg.Files {
			for _, imp := range f.Imports {
				p := strings.Trim(imp.Path.Value, `"`)
				if p == "net" || strings.HasPrefix(p, "net/") || strings.Contains(p, "netx") || strings.Contains(p, "/providers") || strings.Contains(p, "grpc") {
					t.Errorf("%s imports %s", name, p)
				}
			}
		}
	}
}

// isHomeMethod reports whether an unwired name is a method of Layout,
// specific enough to look for as ".Name(".
func isHomeMethod(name string) bool {
	switch name {
	case "ReadCredentials", "WriteCredentials", "RemoveCredentials", "CredentialsPath", "SetAccount",
		"TelemetryPath", "WriteTelemetryBatch", "ReadTelemetryBatches", "RemoveTelemetry",
		"StatsigPath", "WriteStatsig", "ReadStatsig",
		"WriteRemoteSettings", "ReadRemoteSettings", "WritePolicyLimits", "ReadPolicyLimits":
		return true
	}
	return false
}
