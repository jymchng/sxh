package providers

import (
	"net/http"
	"testing"
)

func TestApplyHeaders(t *testing.T) {
	r, _ := http.NewRequest(http.MethodPost, "http://x", nil)
	r.Header.Set("Authorization", "Bearer from-key")
	r.Header.Set("Content-Type", "application/json")
	ApplyHeaders(r, http.Header{"X-Team": {"core"}}, "Authorization", "Authorization")
	if r.Header.Get("Authorization") != "Bearer from-key" || r.Header.Get("X-Team") != "core" {
		t.Fatalf("plain header: %v", r.Header)
	}
	ApplyHeaders(r, http.Header{"Authorization": {"Bearer custom"}}, "Authorization", "Authorization")
	if v := r.Header.Values("Authorization"); len(v) != 1 || v[0] != "Bearer custom" {
		t.Fatalf("credential replaced: %v", v)
	}
	a, _ := http.NewRequest(http.MethodPost, "http://x", nil)
	a.Header.Set("x-api-key", "sk-ant")
	ApplyHeaders(a, http.Header{"Authorization": {"Bearer gw"}}, "x-api-key", "x-api-key", "Authorization")
	if a.Header.Get("x-api-key") != "" || a.Header.Get("Authorization") != "Bearer gw" {
		t.Fatalf("anthropic credential: %v", a.Header)
	}
}
