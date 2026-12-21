package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/credstore"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

const cliTestKey = "sk-test-cli-key-4444"

// keysHome isolates the test and configures provider gw (GW_KEY) with
// the file store.
func keysHome(t *testing.T) {
	t.Helper()
	xdg := isolate(t)
	t.Setenv("SXH_SOCKET_PATH", filepath.Join(t.TempDir(), "none.sock"))
	t.Setenv(credstore.EnvStore, "file")
	// Not inside a session (the test may run under one).
	for _, k := range []string{"SXH_SESSION_ID", "SXHCODE", "CLAUDECODE"} {
		t.Setenv(k, "")
	}
	t.Setenv("GW_KEY", "")
	dir := filepath.Join(xdg, "sxh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"providers": {"gw": {"type": "openai", "model": "m", "baseUrl": "http://127.0.0.1:9/v1", "apiKeyEnv": "GW_KEY"}}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// pipeWith returns a file whose reading gives s (a non-terminal stdin).
func pipeWith(t *testing.T, s string) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.WriteString(s)
	_ = w.Close()
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// AUTH-01: sxh auth set reads the key from standard input, stores it
// (file fallback: 0600), never prints it; status reports it; remove
// deletes it.
func TestAuthSetStatusRemove(t *testing.T) {
	keysHome(t)
	ctx := context.Background()
	var out bytes.Buffer
	if err := authSet(ctx, &out, "gw", pipeWith(t, cliTestKey+"\n")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Stored the API key for gw in "+credstore.FilePath()) || strings.Contains(out.String(), cliTestKey) {
		t.Fatalf("set output:\n%s", out.String())
	}
	if st, err := os.Stat(credstore.FilePath()); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("credentials file: %v %v", st, err)
	}

	out.Reset()
	cfg, _ := config.LoadRuntime("", nil)
	if err := authStatus(ctx, &out, nil, cfg, true); err != nil {
		t.Fatalf("status: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "gw (openai, default): stored key") || !strings.Contains(out.String(), "key "+keyStore().KeyID(cliTestKey)) {
		t.Fatalf("status text:\n%s", out.String())
	}
	out.Reset()
	_ = authStatus(ctx, &out, nil, cfg, false)
	var js struct {
		LoggedIn   bool   `json:"loggedIn"`
		AuthMethod string `json:"authMethod"`
		Providers  []struct {
			KeySource string `json:"keySource"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(out.Bytes(), &js); err != nil || !js.LoggedIn || js.AuthMethod != "stored_api_key" || js.Providers[0].KeySource != "stored" {
		t.Fatalf("status json: %v\n%s", err, out.String())
	}
	if strings.Contains(out.String(), cliTestKey) {
		t.Fatal("status printed the key")
	}

	out.Reset()
	if err := authRemove(ctx, &out, "gw"); err != nil || !strings.Contains(out.String(), "Removed the API key stored for gw") {
		t.Fatalf("remove: %v %s", err, out.String())
	}
	out.Reset()
	if err := authStatus(ctx, &out, nil, cfg, true); err == nil || !strings.Contains(out.String(), "no key · fix: export GW_KEY=… and start sxh from that shell, or sxh auth set gw") {
		t.Fatalf("status without a key: %v\n%s", err, out.String())
	}
}

func TestAuthSetRefusals(t *testing.T) {
	keysHome(t)
	ctx := context.Background()
	var out bytes.Buffer
	if err := authSet(ctx, &out, "nope", pipeWith(t, cliTestKey)); err == nil || !strings.Contains(err.Error(), `no provider named "nope" is configured (providers: gw)`) {
		t.Fatalf("unknown provider: %v", err)
	}
	if err := authSet(ctx, &out, "gw", pipeWith(t, "  \n")); err == nil || !strings.Contains(err.Error(), "No key stored") {
		t.Fatalf("empty key: %v", err)
	}
	if _, err := os.Stat(credstore.FilePath()); err == nil {
		t.Fatal("a refused key was stored")
	}
}

// AUTH-03, AUTH-05: with a daemon, status and doctor tell whether
// sxh-daemon has the key variable and whether this shell's value is the
// same (compared by salted hash), with the fix.
func TestAuthStatusAndDoctorWithDaemon(t *testing.T) {
	keysHome(t)
	t.Setenv("GW_KEY", "sk-test-daemon-value")
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Providers.Default = "gw"
		c.Providers.Registry["gw"] = config.ProviderConfig{Type: "openai", Model: "m", BaseURL: "http://127.0.0.1:9/v1", APIKeyEnv: "GW_KEY"}
	}})
	c := d.Client(t)
	ctx := context.Background()
	// The test daemon runs in this process: this shell's value is the
	// daemon's, compared by salted hash.
	var out bytes.Buffer
	cfg, _ := config.LoadRuntime("", nil)
	if err := authStatus(ctx, &out, c, cfg, true); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`gw \(openai, default\): key from \$GW_KEY in sxh-daemon's environment \(same value as this shell\) · key [0-9a-f]{8}`).MatchString(out.String()) ||
		strings.Contains(out.String(), "key "+credstore.KeyID("", "sk-test-daemon-value")) {
		t.Fatalf("status:\n%s", out.String())
	}
	if strings.Contains(out.String(), "sk-test-daemon-value") {
		t.Fatal("status printed a key")
	}
	rows, _, err := keyRows(ctx, c, cfg)
	if err != nil || len(rows) != 1 || !rows[0].Daemon || rows[0].SameAsShell == nil || !*rows[0].SameAsShell {
		t.Fatalf("rows: %+v %v", rows, err)
	}
	// Another value in the shell, and a variable only the shell has.
	no := false
	r := rows[0]
	r.SameAsShell = &no
	if l := keyLine(r); !strings.Contains(l, "(this shell has another value: sessions started from this shell use it)") {
		t.Fatalf("keyLine = %s", l)
	}
	r = keyRow{Name: "gw", Type: "openai", Source: "stored", Env: "GW_KEY", InShell: true, Daemon: true, Stored: true, StoredIn: credstore.NameFile}
	if l := keyLine(r); !strings.Contains(l, "this shell has $GW_KEY: sessions started from this shell use it instead") {
		t.Fatalf("keyLine = %s", l)
	}
}

// AUTH-05: doctor lists each provider's key and warns with the fix when
// a provider has none.
func TestDoctorReportsMissingKey(t *testing.T) {
	keysHome(t)
	old := doctorSettingsView
	t.Cleanup(func() { doctorSettingsView = old })
	doctorSettingsView = func(context.Context, string) (*doctorView, error) { return &doctorView{}, nil }
	var out bytes.Buffer
	doctor(context.Background(), &out)
	for _, want := range []string{"API keys\n- gw (openai, default): no key", "provider gw has no API key\n  Fix: export GW_KEY=… and start sxh from that shell, or sxh auth set gw"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("doctor lacks %q:\n%s", want, out.String())
		}
	}
}

// AUTH-09 (security review 2026-12-11): inside an sxh session (a
// command the model runs, or a person in a session's shell) `sxh auth
// set` and `remove` refuse, and nothing is stored or read from stdin.
func TestAuthRefusedInsideSession(t *testing.T) {
	keysHome(t)
	ctx := context.Background()
	for _, env := range [][2]string{{"SXH_SESSION_ID", "ses-1"}, {"SXHCODE", "1"}, {"CLAUDECODE", "1"}} {
		t.Setenv(env[0], env[1])
		var out bytes.Buffer
		if err := authSet(ctx, &out, "gw", pipeWith(t, cliTestKey)); err == nil || !strings.Contains(err.Error(), "refused inside an sxh session") {
			t.Fatalf("%s: set = %v", env[0], err)
		}
		if err := authRemove(ctx, &out, "gw"); err == nil || !strings.Contains(err.Error(), "outside sxh") {
			t.Fatalf("%s: remove = %v", env[0], err)
		}
		t.Setenv(env[0], "")
	}
	if _, err := os.Stat(credstore.FilePath()); err == nil {
		t.Fatal("a key was stored from inside a session")
	}
}

// AUTH-10: a stored key is bound to the origin of the provider's base URL
// when stored; status and doctor say when the provider now points
// elsewhere (the daemon does not send it there).
func TestStoredKeyHostMismatch(t *testing.T) {
	keysHome(t)
	ctx := context.Background()
	var out bytes.Buffer
	if err := authSet(ctx, &out, "gw", pipeWith(t, cliTestKey)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "It is sent only to http://127.0.0.1:9,") {
		t.Fatalf("set output:\n%s", out.String())
	}
	// The provider now points at another host.
	body := `{"providers": {"gw": {"type": "openai", "model": "m", "baseUrl": "https://elsewhere.example.net/v1", "apiKeyEnv": "GW_KEY"}}}`
	if err := os.WriteFile(filepath.Join(os.Getenv("SXH_CONFIG_DIR"), "settings.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _ := config.LoadRuntime("", nil)
	out.Reset()
	if err := authStatus(ctx, &out, nil, cfg, true); err == nil {
		t.Fatal("status: a key withheld from its new host counts as present")
	}
	if !strings.Contains(out.String(), "the stored key was stored for http://127.0.0.1:9 and the provider now sends to https://elsewhere.example.net: it is not sent") {
		t.Fatalf("status:\n%s", out.String())
	}
	old := doctorSettingsView
	t.Cleanup(func() { doctorSettingsView = old })
	doctorSettingsView = func(context.Context, string) (*doctorView, error) { return &doctorView{}, nil }
	out.Reset()
	doctor(ctx, &out)
	if !strings.Contains(out.String(), "the key stored for gw was stored for http://127.0.0.1:9, but the provider now sends to https://elsewhere.example.net") {
		t.Fatalf("doctor:\n%s", out.String())
	}
	if strings.Contains(out.String(), cliTestKey) {
		t.Fatal("doctor printed the key")
	}

	// The same host over http: refused too (the origin includes the
	// scheme and port).
	body = `{"providers": {"gw": {"type": "openai", "model": "m", "baseUrl": "https://127.0.0.1:9/v1", "apiKeyEnv": "GW_KEY"}}}`
	if err := os.WriteFile(filepath.Join(os.Getenv("SXH_CONFIG_DIR"), "settings.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _ = config.LoadRuntime("", nil)
	out.Reset()
	if err := authStatus(ctx, &out, nil, cfg, true); err == nil || !strings.Contains(out.String(), "now sends to https://127.0.0.1:9: it is not sent") {
		t.Fatalf("scheme change: %v\n%s", err, out.String())
	}

	// A key stored before origins were recorded: sent, with a warning.
	if err := os.Remove(credstore.MetaPath()); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := authStatus(ctx, &out, nil, cfg, true); err != nil || !strings.Contains(out.String(), "bound to no endpoint") {
		t.Fatalf("unbound key: %v\n%s", err, out.String())
	}
	out.Reset()
	doctor(ctx, &out)
	if !strings.Contains(out.String(), "the key stored for gw is bound to no endpoint") {
		t.Fatalf("doctor, unbound:\n%s", out.String())
	}
}

// Third review (2026-12-11): `sxh auth set` never stores a key bound to
// no endpoint: it refuses when the settings do not load or the base URL
// cannot be parsed, before reading the key.
func TestAuthSetRefusesUnboundKey(t *testing.T) {
	keysHome(t)
	ctx := context.Background()
	settings := filepath.Join(os.Getenv("SXH_CONFIG_DIR"), "settings.json")
	for name, body := range map[string]string{
		"unparseable base URL":      `{"providers": {"gw": {"type": "openai", "model": "m", "baseUrl": "::not a url", "apiKeyEnv": "GW_KEY"}}}`,
		"settings that do not load": `{"providers": {"gw": `,
	} {
		if err := os.WriteFile(settings, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err := authSet(ctx, &out, "gw", pipeWith(t, cliTestKey))
		if err == nil || !strings.Contains(err.Error(), "No key stored") || !strings.Contains(err.Error(), "bind the key") {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(credstore.FilePath()); err == nil {
			t.Fatalf("%s: a key was stored", name)
		}
		if strings.Contains(out.String()+fmt.Sprint(err), cliTestKey) {
			t.Fatalf("%s: the key was printed", name)
		}
	}
}
