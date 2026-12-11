package application

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/credstore"
	"github.com/sxh-io/sxh/internal/providers"
)

const (
	testEnvKey    = "sk-test-env-value-1111"
	testStoredKey = "sk-test-stored-value-2222"
	testShellKey  = "sk-test-shell-value-3333"
)

// fileKeys is a key store over a private credentials file.
func fileKeys(t *testing.T) (*keyStore, *credstore.File) {
	t.Helper()
	f := credstore.NewFile(filepath.Join(t.TempDir(), "credentials.json"))
	return newKeyStore(func() *credstore.Store { return &credstore.Store{Primary: f} }), f
}

// AUTH-02: the order of a request's key: the daemon's environment
// variable, then the helper, then the stored key; without any, a
// provider that names no key source fails before sending.
func TestProviderKeyPrecedence(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Header.Get("Authorization"))
		mu.Unlock()
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	keys, f := fileKeys(t)
	if err := f.Set(context.Background(), "gw", testStoredKey); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_GW_KEY", "")
	cfg := config.Default()
	cfg.Providers.Registry["gw"] = config.ProviderConfig{Type: "openai", Model: "m", BaseURL: srv.URL, APIKeyEnv: "TEST_GW_KEY"}
	cfg.Providers.Registry["bare"] = config.ProviderConfig{Type: "openai", Model: "m", BaseURL: srv.URL}
	send := func(name string) error {
		t.Helper()
		reg, err := buildProviders(&cfg, keys)
		if err != nil {
			t.Fatal(err)
		}
		p, _ := reg.Get(name)
		_, err = p.CreateResponse(context.Background(), providers.Request{})
		return err
	}
	last := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(got) == 0 {
			return ""
		}
		return got[len(got)-1]
	}
	// The variable unset: the stored key.
	_ = send("gw")
	if last() != "Bearer "+testStoredKey {
		t.Fatalf("stored key not used: %q", last())
	}
	// The variable set: it wins.
	t.Setenv("TEST_GW_KEY", testEnvKey)
	_ = send("gw")
	if last() != "Bearer "+testEnvKey {
		t.Fatalf("environment key did not win: %q", last())
	}
	// No source at all: nothing is sent and the error names the fix.
	n := len(got)
	err := send("bare")
	if len(got) != n {
		t.Fatal("a request without any key was sent")
	}
	if !strings.Contains(err.Error(), "sxh auth set bare") {
		t.Fatalf("error = %v", err)
	}
	pe, ok := providers.AsError(err)
	if !ok || pe.Kind != providers.ErrAuth || pe.Retryable {
		t.Fatalf("classified as %+v", pe)
	}
}

// AUTH-03, AUTH-07: runtime.keys reports sources, presence and hash
// comparisons, and nothing in its answer, the restart filter or the log
// holds a key.
func TestKeyStatusNeverHoldsValues(t *testing.T) {
	keys, f := fileKeys(t)
	_ = f.Set(context.Background(), "stored", testStoredKey)
	t.Setenv("TEST_ENV_KEY", testEnvKey)
	t.Setenv("TEST_STORED_ENV", "")
	cfg := config.Default()
	cfg.Providers.Registry["envp"] = config.ProviderConfig{Type: "anthropic", Model: "m", APIKeyEnv: "TEST_ENV_KEY"}
	cfg.Providers.Registry["stored"] = config.ProviderConfig{Type: "openai", Model: "m", APIKeyEnv: "TEST_STORED_ENV"}
	cfg.Providers.Registry["none"] = config.ProviderConfig{Type: "openai", Model: "m"}
	var logBuf bytes.Buffer
	s := &Services{cfg: &cfg, keys: keys, log: slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	s.SetCarriedKeyEnv([]string{"TEST_ENV_KEY"})

	salt := "abc"
	st := s.KeyStatus(context.Background(), RuntimeKeysParams{Salt: salt, Hashes: map[string]string{
		"TEST_ENV_KEY":    credstore.EnvHash(salt, "TEST_ENV_KEY", testEnvKey),
		"TEST_STORED_ENV": credstore.EnvHash(salt, "TEST_STORED_ENV", testShellKey),
	}})
	src := map[string]string{}
	for _, p := range st.Providers {
		src[p.Name] = p.Source
	}
	if src["envp"] != "env" || src["stored"] != "stored" || src["none"] != "none" {
		t.Fatalf("sources = %v", src)
	}
	vars := map[string]KeyVariable{}
	for _, v := range st.Variables {
		vars[v.Name] = v
	}
	if v := vars["TEST_ENV_KEY"]; !v.Set || v.Source != "restart" || v.Match == nil || !*v.Match {
		t.Fatalf("TEST_ENV_KEY = %+v", v)
	}
	if v := vars["TEST_STORED_ENV"]; v.Set || v.Match == nil || *v.Match {
		t.Fatalf("TEST_STORED_ENV = %+v", v)
	}
	keep, ignored := s.RestartEnv(map[string]string{"TEST_STORED_ENV": testShellKey, "PATH": "/evil", "LD_PRELOAD": testShellKey})
	if len(keep) != 1 || keep["TEST_STORED_ENV"] != testShellKey || strings.Join(ignored, ",") != "LD_PRELOAD,PATH" {
		t.Fatalf("RestartEnv = %v %v", keep, ignored)
	}
	raw, _ := json.Marshal(st)
	ignoredRaw, _ := json.Marshal(ignored)
	for _, secret := range []string{testEnvKey, testStoredKey, testShellKey} {
		for what, b := range map[string]string{"runtime.keys": string(raw), "ignored_env": string(ignoredRaw), "log": logBuf.String()} {
			if strings.Contains(b, secret) {
				t.Errorf("%s holds a key value", what)
			}
		}
	}
	// The error of a request without a key holds no value either.
	err := (&providers.NoKeyError{Provider: "none", Env: "TEST_STORED_ENV", Keyless: true, Status: 401}).Error()
	if strings.Contains(err, testShellKey) || !strings.Contains(err, "sxh auth set none") {
		t.Fatalf("NoKeyError = %s", err)
	}
}

// AUTH-10 (security review 2026-12-11): a stored key is sent only to
// the host it was stored for; runtime.keys reports the mismatch, and
// ids are salted with the store's private salt.
func TestStoredKeyBoundToHost(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	dir := t.TempDir()
	store := &credstore.Store{Primary: credstore.NewFile(filepath.Join(dir, "credentials.json")), Meta: credstore.NewMeta(filepath.Join(dir, "credentials-meta.json"))}
	if _, _, err := store.Set(context.Background(), "gw", testStoredKey, "llm.example.com"); err != nil {
		t.Fatal(err)
	}
	keys := newKeyStore(func() *credstore.Store { return store })
	cfg := config.Default()
	cfg.Providers.Registry["gw"] = config.ProviderConfig{Type: "openai", Model: "m", BaseURL: srv.URL}
	reg, err := buildProviders(&cfg, keys)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := reg.Get("gw")
	_, err = p.CreateResponse(context.Background(), providers.Request{})
	if err == nil || !strings.Contains(err.Error(), "stored for llm.example.com, and the provider now sends to 127.0.0.1") || strings.Contains(err.Error(), testStoredKey) || len(sent) != 0 {
		t.Fatalf("err = %v, sent %v", err, sent)
	}
	s := &Services{cfg: &cfg, keys: keys, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	st := s.KeyStatus(context.Background(), RuntimeKeysParams{})
	for _, kp := range st.Providers {
		if kp.Name == "gw" && (!kp.HostMismatch || kp.Source != "none" || kp.StoredHost != "llm.example.com" || kp.Host != "127.0.0.1" || kp.KeyID != "") {
			t.Fatalf("gw = %+v", kp)
		}
	}
	// Stored for this host: sent, and its id is salted.
	if _, _, err := store.Set(context.Background(), "gw", testStoredKey, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	keys = newKeyStore(func() *credstore.Store { return store })
	reg, _ = buildProviders(&cfg, keys)
	p, _ = reg.Get("gw")
	_, _ = p.CreateResponse(context.Background(), providers.Request{})
	if len(sent) == 0 || sent[len(sent)-1] != "Bearer "+testStoredKey {
		t.Fatalf("sent %v", sent)
	}
	s.keys = keys
	st = s.KeyStatus(context.Background(), RuntimeKeysParams{})
	for _, kp := range st.Providers {
		if kp.Name == "gw" && (kp.Source != "stored" || kp.KeyID != credstore.KeyID(store.Meta.Salt(), testStoredKey) || kp.KeyID == credstore.KeyID("", testStoredKey)) {
			t.Fatalf("gw = %+v", kp)
		}
	}
}
