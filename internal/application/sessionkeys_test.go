package application

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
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
	if got := s.sessionKeyLayer(ctx, sess, nil, same); got["TEST_SK_KEY"] != testShellKey {
		t.Fatalf("same origin: %v", got)
	}
	moved := func(k string) (string, bool) {
		if k == "TEST_SK_BASE" {
			return "https://elsewhere.example/v1", true
		}
		return "", false
	}
	if got := s.sessionKeyLayer(ctx, sess, nil, moved); len(got) != 0 {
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

// OWN-100 (coordinator item 3): the shell's base-URL variable applies to
// the session as Claude Code reads ANTHROPIC_BASE_URL from its shell;
// the shell's key goes there, and no credential the shell did not send
// (the daemon's key, a stored key) follows the request to that host.
func TestSessionShellBaseURL(t *testing.T) {
	t.Setenv("TEST_SK_KEY", testEnvKey)
	t.Setenv("TEST_SK_BASE", "")
	s, last := keyServices(t)
	var mu sync.Mutex
	var other []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		other = append(other, r.Header.Get("Authorization"))
		mu.Unlock()
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	lastOther := func() (string, int) {
		mu.Lock()
		defer mu.Unlock()
		if len(other) == 0 {
			return "", 0
		}
		return other[len(other)-1], len(other)
	}
	ctx := context.Background()
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "b", WorkspacePath: t.TempDir(), AllowUntrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	if vars := strings.Join(s.SessionKeyVars(), ","); !strings.Contains(vars, "TEST_SK_BASE") {
		t.Fatalf("key_env = %s", vars)
	}
	// A base URL that is not an http(s) URL is ignored.
	res, err := s.SessionSetKeys(ctx, sess.ID, map[string]string{"TEST_SK_BASE": "file:///etc/passwd"})
	if err != nil || strings.Join(res.Ignored, ",") != "TEST_SK_BASE" {
		t.Fatalf("%+v %v", res, err)
	}
	// The shell's base URL without a key: the daemon's key is not sent
	// there (the provider names a key variable: the request goes
	// without a key).
	if _, err := s.SessionSetKeys(ctx, sess.ID, map[string]string{"TEST_SK_BASE": srv.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	sendAs(t, s, ctx, sess.ID)
	if got, n := lastOther(); n != 1 || got != "" {
		t.Fatalf("the shell's endpoint got %q (%d requests), want no key", got, n)
	}
	// Nor a stored key: one stored without an origin is withheld, one
	// stored for the configured endpoint is bound to it.
	f := s.keys.get().Store.Primary
	if err := f.Set(ctx, "gw", testStoredKey); err != nil {
		t.Fatal(err)
	}
	s.keys.reset()
	sendAs(t, s, ctx, sess.ID)
	if got, n := lastOther(); n != 1 {
		t.Fatalf("an unbound stored key reached the shell's endpoint: %q (%d requests)", got, n)
	}
	if _, _, err := s.keys.get().Store.Set(ctx, "gw", testStoredKey, "http://127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}
	s.keys.reset()
	sendAs(t, s, ctx, sess.ID)
	if got, n := lastOther(); n != 1 {
		t.Fatalf("a stored key bound elsewhere reached the shell's endpoint: %q (%d requests)", got, n)
	}
	if _, err := f.Delete(ctx, "gw"); err != nil {
		t.Fatal(err)
	}
	s.keys.reset()
	// With the shell's key, the shell's endpoint gets it.
	if _, err := s.SessionSetKeys(ctx, sess.ID, map[string]string{"TEST_SK_BASE": srv.URL + "/v1", "TEST_SK_KEY": testShellKey}); err != nil {
		t.Fatal(err)
	}
	sendAs(t, s, ctx, sess.ID)
	if got, n := lastOther(); n != 2 || got != "Bearer "+testShellKey {
		t.Fatalf("the shell's endpoint got %q (%d requests)", got, n)
	}
	if last() != "" {
		t.Fatalf("the configured endpoint was called: %q", last())
	}
	// A settings env that moves the endpoint again withholds the
	// shell's key, which was bound to the shell's endpoint.
	sess2, err := s.SessionCreateWith(ctx, CreateOptions{Name: "c", WorkspacePath: t.TempDir(), AllowUntrusted: true,
		Config: map[string]string{ConfigSettings: `{"env": {"TEST_SK_BASE": "https://elsewhere.example/v1"}}`}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionSetKeys(ctx, sess2.ID, map[string]string{"TEST_SK_BASE": srv.URL + "/v1", "TEST_SK_KEY": testShellKey}); err != nil {
		t.Fatal(err)
	}
	if e := s.SessionNetEnv(ctx, sess2); e == nil {
		t.Fatal("no env")
	} else if v, _ := e.Lookup()("TEST_SK_BASE"); v != "https://elsewhere.example/v1" {
		t.Fatalf("base %q: the settings env wins", v)
	}
}

// OWN-100 (coordinator item 1): the store is handed to the next daemon
// (export, import); without the hand-over the names in the marker make a
// session's request wait for its keys, never longer than the bound.
func TestSessionKeysAcrossRestart(t *testing.T) {
	t.Setenv("TEST_SK_KEY", testEnvKey)
	t.Setenv("TEST_SK_BASE", "")
	s, last := keyServices(t)
	ctx := context.Background()
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "r", WorkspacePath: t.TempDir(), AllowUntrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.SessionCreateWith(ctx, CreateOptions{Name: "o", WorkspacePath: t.TempDir(), AllowUntrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	s.loadSessionKeysMarker()
	marker := s.sessionKeysMarker()
	if _, err := s.SessionSetKeys(ctx, sess.ID, map[string]string{"TEST_SK_KEY": testShellKey}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(marker)
	if err != nil || !strings.Contains(string(raw), "TEST_SK_KEY") || strings.Contains(string(raw), testShellKey) {
		t.Fatalf("marker %q: %v", raw, err)
	}
	if fi, err := os.Stat(marker); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("marker mode: %v %v", fi, err)
	}
	exported := s.ExportSessionKeys()
	if !strings.Contains(string(exported), testShellKey) {
		t.Fatal("the export holds no key")
	}
	forget := func() {
		s.sessKeys.mu.Lock()
		s.sessKeys.byID, s.sessKeys.pending = nil, nil
		s.sessKeys.mu.Unlock()
	}
	// The next daemon imports it.
	forget()
	if err := s.ImportSessionKeys(exported); err != nil {
		t.Fatal(err)
	}
	sendAs(t, s, ctx, sess.ID)
	if last() != "Bearer "+testShellKey {
		t.Fatalf("after the import %q", last())
	}
	// A crash: only the marker. The session's request waits until its
	// client sends the keys again.
	forget()
	s.loadSessionKeysMarker()
	if !s.sessKeys.isPending(sess.ID) || s.sessKeys.isPending(other.ID) {
		t.Fatal("pending sessions are wrong")
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		_, _ = s.SessionSetKeys(context.Background(), sess.ID, map[string]string{"TEST_SK_KEY": testShellKey})
	}()
	start := time.Now()
	sendAs(t, s, ctx, sess.ID)
	if last() != "Bearer "+testShellKey || time.Since(start) < 250*time.Millisecond {
		t.Fatalf("after the wait %q (%s)", last(), time.Since(start))
	}
	// Another session does not wait.
	start = time.Now()
	sendAs(t, s, ctx, other.ID)
	if last() != "Bearer "+testEnvKey || time.Since(start) > 2*time.Second {
		t.Fatalf("other session %q (%s)", last(), time.Since(start))
	}
	// Keys that do not come: the wait ends at the bound, then the
	// daemon's key is used.
	old := sessionKeysWait
	sessionKeysWait = 400 * time.Millisecond
	defer func() { sessionKeysWait = old }()
	forget()
	s.loadSessionKeysMarker()
	start = time.Now()
	sendAs(t, s, ctx, sess.ID)
	if d := time.Since(start); last() != "Bearer "+testEnvKey || d < 300*time.Millisecond || d > 5*time.Second {
		t.Fatalf("no keys: %q after %s", last(), d)
	}
}
