package providers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// AUTH-02: with no key anywhere, a provider that names no key source
// sends nothing and says how to give it one; one whose key variable is
// unset sends without a key, and a refusal becomes the same
// explanation. Neither is retried.
func TestNoKeyError(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	build := func(k string) (*http.Request, error) {
		req, err := http.NewRequest(http.MethodPost, srv.URL, nil)
		if err == nil && k != "" {
			req.Header.Set("Authorization", "Bearer "+k)
		}
		return req, err
	}
	hopts := HTTPOptions{Client: srv.Client()}
	none := func(context.Context, bool) (string, error) { return "", &NoKeyError{Provider: "gw"} }
	if _, err := SendWithKey(context.Background(), hopts, none, "", build); err == nil || len(auth) != 0 {
		t.Fatalf("no key source: err=%v sent=%d", err, len(auth))
	} else if pe := Classify("gw", 0, err); pe.Kind != ErrAuth || pe.Retryable || !pe.NoKey || !strings.Contains(pe.Msg, "sxh auth set gw") {
		t.Fatalf("classified as %+v", pe)
	} else if m, _ := describeAPIError(pe, nil); m.Text != pe.Msg || m.Error != "authentication_failed" {
		t.Fatalf("described as %+v", m)
	}
	keyless := func(context.Context, bool) (string, error) {
		return "", &NoKeyError{Provider: "gw", Env: "GW_KEY", Keyless: true}
	}
	_, err := SendWithKey(context.Background(), hopts, keyless, "", build)
	nk, ok := AsNoKey(err)
	if !ok || nk.Status != http.StatusUnauthorized || len(auth) != 1 || !strings.Contains(err.Error(), "$GW_KEY") {
		t.Fatalf("keyless refusal: %v sent=%d", err, len(auth))
	}
	// A stored key comes from the key function; a refusal asks once more
	// for a fresh one.
	calls := 0
	stored := func(_ context.Context, refresh bool) (string, error) {
		calls++
		return "sk-test-stored", nil
	}
	resp, err := SendWithKey(context.Background(), hopts, stored, "", build)
	if err != nil || resp.StatusCode != http.StatusOK || auth[len(auth)-1] != "Bearer sk-test-stored" || calls != 1 {
		t.Fatalf("stored key: %v %v %v", resp, err, auth)
	}
	resp.Body.Close()
}

// The hint addresses the user at their terminal, not the model, and a
// key stored for another host says why it is not sent (security review
// 2026-12-11).
func TestNoKeyErrorWording(t *testing.T) {
	msg := (&NoKeyError{Provider: "gw", Env: "GW_KEY"}).Error()
	for _, want := range []string{"The user can fix this in their own terminal, outside sxh", "sxh auth set gw", "export GW_KEY there", "do not take keys from inside a session"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q: %s", want, msg)
		}
	}
	msg = (&NoKeyError{Provider: "gw", Withheld: true, StoredOrigin: "https://llm.example.com", Origin: "https://evil.example.net"}).Error()
	if !strings.Contains(msg, "stored for https://llm.example.com") || !strings.Contains(msg, "this request goes to https://evil.example.net") {
		t.Errorf("origin mismatch: %s", msg)
	}
	msg = (&NoKeyError{Provider: "gw", Withheld: true}).Error()
	if !strings.Contains(msg, "base URL cannot be parsed") {
		t.Errorf("unparseable base URL: %s", msg)
	}
}
