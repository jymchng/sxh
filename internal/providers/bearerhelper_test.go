package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Claude Code 2.1.358 (live, a local listener): with an apiKeyHelper
// the helper's key goes in "Authorization: Bearer", beside x-api-key
// with the environment's key; a helper that failed leaves "Bearer"
// alone, the failure is told once a request, and the request is sent.
func TestSendWithKeyBearerHelper(t *testing.T) {
	var auth, key []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, key = append(auth, r.Header.Get("Authorization")), append(key, r.Header.Get("X-Api-Key"))
	}))
	defer srv.Close()
	build := func(k string) (*http.Request, error) {
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/messages", nil)
		if err == nil && k != "" {
			req.Header.Set("X-Api-Key", k)
		}
		return req, err
	}
	fail := false
	hopts := HTTPOptions{Client: srv.Client(), BearerHelper: func(context.Context, bool) (string, error) {
		if fail {
			return "", errors.New("exited 3: oops")
		}
		return "helper-key", nil
	}}
	var told []string
	ctx := WithKeyHelperFailure(context.Background(), func(msg string) { told = append(told, msg) })
	for _, failing := range []bool{false, true} {
		fail = failing
		resp, err := SendWithKey(ctx, hopts, nil, "env-key", build)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if len(auth) != 2 || auth[0] != "Bearer helper-key" || auth[1] != "Bearer" || key[0] != "env-key" || key[1] != "env-key" {
		t.Fatalf("Authorization %q, x-api-key %q", auth, key)
	}
	if len(told) != 1 || told[0] != "exited 3: oops" {
		t.Fatalf("told %q", told)
	}
	// An Authorization header the request already has stays.
	resp, err := SendWithKey(ctx, hopts, nil, "env-key", func(k string) (*http.Request, error) {
		req, err := build(k)
		if err == nil {
			req.Header.Set("Authorization", "Bearer from-auth-token")
		}
		return req, err
	})
	if err != nil || auth[2] != "Bearer from-auth-token" {
		t.Fatalf("%v %q", err, auth)
	}
	resp.Body.Close()
}
