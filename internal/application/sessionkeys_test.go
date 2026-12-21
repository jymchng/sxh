package application

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/credstore"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/settings"
)

// keyServices is a daemon whose provider "gw" (openai, key variable
// TEST_SK_KEY, base URL variable TEST_SK_BASE) points at a server that
// records the Authorization header of each request.
func keyServices(t *testing.T) (*Services, func() string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(settings.EnvUserFile, filepath.Join(dir, "user-settings.json"))
	t.Setenv(settings.EnvManagedFile, filepath.Join(dir, "managed-settings.json"))
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Header.Get("Authorization"))
		mu.Unlock()
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)
	cfg := config.Default()
	cfg.DataDir = filepath.Join(dir, "data")
	cfg.DerivePaths()
	cfg.HTTP.Enabled = false
	cfg.Log.Level = "error"
	cfg.Providers.Registry["gw"] = config.ProviderConfig{Type: "openai", Model: "m", BaseURL: srv.URL, APIKeyEnv: "TEST_SK_KEY", BaseURLEnv: "TEST_SK_BASE"}
	f := credstore.NewFile(filepath.Join(dir, "credentials.json"))
	s, err := NewWithOptions(context.Background(), &cfg, observability.NewNopLogger(), Options{
		KeyStore: func() *credstore.Store { return &credstore.Store{Primary: f} },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	return s, func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(got) == 0 {
			return ""
		}
		return got[len(got)-1]
	}
}

// send makes one model request of provider gw as sess's turn does.
func sendAs(t *testing.T, s *Services, ctx context.Context, sessID string) {
	t.Helper()
	sess, err := s.SessionGet(ctx, sessID)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Providers().Get("gw")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = p.CreateResponse(s.WithSessionEnv(ctx, sess), providers.Request{})
}

// OWN-100: a session takes the key variables of the shell that started
// it; they apply to its own requests only, above the daemon's
// environment and below the settings env, and never reach the session's
// records, its events or another session.
func TestSessionKeysFromLaunchingShell(t *testing.T) {
	t.Setenv("TEST_SK_KEY", testEnvKey)
	t.Setenv("TEST_SK_BASE", "")
	s, last := keyServices(t)
	ctx := context.Background()
	mk := func(name, inline string) string {
		t.Helper()
		cfg := map[string]string{}
		if inline != "" {
			cfg[ConfigSettings] = inline
		}
		sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: name, WorkspacePath: t.TempDir(), AllowUntrusted: true, Config: cfg})
		if err != nil {
			t.Fatal(err)
		}
		return sess.ID
	}
	a, b := mk("a", ""), mk("b", "")
	if vars := s.SessionKeyVars(); !strings.Contains(strings.Join(vars, ","), "TEST_SK_KEY") {
		t.Fatalf("key_env = %v", vars)
	}
	res, err := s.SessionSetKeys(ctx, a, map[string]string{"TEST_SK_KEY": testShellKey, "UNRELATED_SECRET": "x", "PATH": "/evil"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Keys, ",") != "TEST_SK_KEY" || strings.Join(res.Ignored, ",") != "PATH,UNRELATED_SECRET" {
		t.Fatalf("kept %v, ignored %v", res.Keys, res.Ignored)
	}
	sendAs(t, s, ctx, a)
	if last() != "Bearer "+testShellKey {
		t.Fatalf("session a sent %q, want the launching shell's key", last())
	}
	// Another session keeps the daemon's key.
	sendAs(t, s, ctx, b)
	if last() != "Bearer "+testEnvKey {
		t.Fatalf("session b sent %q, want the daemon's key", last())
	}
	// The settings env wins over the shell, as Claude Code copies its
	// settings' env over process.env.
	c := mk("c", `{"env": {"TEST_SK_KEY": "sk-test-settings-4444"}}`)
	if _, err := s.SessionSetKeys(ctx, c, map[string]string{"TEST_SK_KEY": testShellKey}); err != nil {
		t.Fatal(err)
	}
	sendAs(t, s, ctx, c)
	if last() != "Bearer sk-test-settings-4444" {
		t.Fatalf("session c sent %q, want the settings env's key", last())
	}
	// A resume from a shell without the key drops it.
	if res, err := s.SessionSetKeys(ctx, a, map[string]string{}); err != nil || len(res.Keys) != 0 {
		t.Fatalf("clear: %+v %v", res, err)
	}
	sendAs(t, s, ctx, a)
	if last() != "Bearer "+testEnvKey {
		t.Fatalf("after the clear session a sent %q", last())
	}
	// Never in the session's record or its events.
	if _, err := s.SessionSetKeys(ctx, a, map[string]string{"TEST_SK_KEY": testShellKey}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a, c} {
		sess, _ := s.SessionGet(ctx, id)
		raw, _ := json.Marshal(sess)
		evs, _ := s.EventsReplay(ctx, id, 0, 10000, nil)
		rawEv, _ := json.Marshal(evs)
		if strings.Contains(string(raw), testShellKey) || strings.Contains(string(rawEv), testShellKey) {
			t.Fatalf("session %s stores the shell's key", id)
		}
	}
	// runtime.keys for the session names the variable, never the value.
	st := s.KeyStatus(ctx, RuntimeKeysParams{SessionID: a})
	raw, _ := json.Marshal(st)
	if strings.Contains(string(raw), testShellKey) {
		t.Fatal("runtime.keys holds the key")
	}
	if len(st.Providers) == 0 || !st.Providers[0].Shell || st.Providers[0].Source != "env" {
		t.Fatalf("runtime.keys for the session: %+v", st.Providers)
	}
	// Deleting the session drops its keys.
	if _, err := s.SessionArchive(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.SessionDelete(ctx, a); err != nil {
		t.Fatal(err)
	}
	s.sessKeys.mu.RLock()
	_, kept := s.sessKeys.byID[a]
	s.sessKeys.mu.RUnlock()
	if kept {
		t.Fatal("the deleted session's keys are kept")
	}
}

// OWN-100: a shell key is bound to the origins its providers had when it
// was set; a settings env that later moves the base URL elsewhere does
// not get it.
func TestSessionKeysBoundToOrigin(t *testing.T) {
	t.Setenv("TEST_SK_KEY", "")
	t.Setenv("TEST_SK_BASE", "")
	s, _ := keyServices(t)
	ctx := context.Background()
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "o", WorkspacePath: t.TempDir(), AllowUntrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionSetKeys(ctx, sess.ID, map[string]string{"TEST_SK_KEY": testShellKey}); err != nil {
		t.Fatal(err)
	}
	same := func(string) (string, bool) { return "", false }
	if got := s.sessionKeyLayer(ctx, sess, same); got["TEST_SK_KEY"] != testShellKey {
		t.Fatalf("same origin: %v", got)
	}
	moved := func(k string) (string, bool) {
		if k == "TEST_SK_BASE" {
			return "https://elsewhere.example/v1", true
		}
		return "", false
	}
	if got := s.sessionKeyLayer(ctx, sess, moved); len(got) != 0 {
		t.Fatalf("moved origin still gets the key: %v", got)
	}
}

// OWN-101 row 5: every settings change clears the credential caches:
// the stored key is read again at once (not after its 10 s cache).
func TestSettingsChangeClearsCredentialCaches(t *testing.T) {
	s, _ := keyServices(t)
	ctx := context.Background()
	f := s.keys.get().Store.Primary
	if err := f.Set(ctx, "gw", testStoredKey); err != nil {
		t.Fatal(err)
	}
	if k, _ := s.keys.Key(ctx, "gw", false); k != testStoredKey {
		t.Fatalf("stored key %q", k)
	}
	if err := f.Set(ctx, "gw", "sk-test-rotated-5555"); err != nil {
		t.Fatal(err)
	}
	if k, _ := s.keys.Key(ctx, "gw", false); k != testStoredKey {
		t.Fatalf("the cache was not used: %q", k)
	}
	s.notifyConfigChange(ConfigChange{SessionID: "x", Reason: "file"})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if k, _ := s.keys.Key(ctx, "gw", false); k == "sk-test-rotated-5555" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the settings change did not clear the stored-key cache")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
