package mcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// D354-68: a web page answered to client registration, or by the token
// endpoint, is named instead of shown (Claude Code 2.1.354, live, capture
// cc-2.1.354/mcp-sign-in).
func TestSignInWebPage(t *testing.T) {
	const page = "<!DOCTYPE html>\n<html><head><title>Access denied</title></head></html>"
	status, ctype, body := 0, "", ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", ctype)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	const owner = "Check your proxy or firewall, or ask the server's owner."
	const later = "Check your proxy or firewall, or try again later."
	const web = "Sign-in returned a web page. Check your proxy, and the URL and any API key in this server's config."
	for _, tc := range []struct {
		status      int
		ctype, body string
		want, token string // token: "" as want
	}{
		{403, "text/html", page, "Sign-in unavailable (HTTP 403). " + owner, ""},
		{401, "text/html", page, "Sign-in unavailable (HTTP 401). " + owner, ""},
		{404, "text/html; charset=utf-8", page, "Sign-in unavailable (HTTP 404). " + owner, ""},
		{403, "text/plain", page, "Sign-in unavailable (HTTP 403). " + owner, ""},
		{429, "text/html", page, "Sign-in unavailable (HTTP 429). " + later, ""},
		{502, "text/html", page, "Sign-in unavailable (HTTP 502). " + later, ""},
		{200, "text/html", page, web, ""},
		{403, "application/json", "plain refusal text", "Dynamic Client Registration rejected (HTTP 403): plain refusal text", "token endpoint: HTTP 403: plain refusal text"},
		{400, "application/json", `{"error":"invalid_client_metadata","error_description":"<b>no</b>"}`,
			`Dynamic Client Registration rejected (HTTP 400): {"error":"invalid_client_metadata","error_description":"<b>no</b>"}`,
			"token endpoint: HTTP 400: invalid_client_metadata: <b>no</b>"},
	} {
		status, ctype, body = tc.status, tc.ctype, tc.body
		if _, _, err := register(context.Background(), srv.Client(), srv.URL, "sxh", "http://localhost/callback"); err == nil || err.Error() != tc.want {
			t.Errorf("register %d %s: %v\nwant %s", tc.status, tc.ctype, err, tc.want)
		}
		if tc.token == "" {
			tc.token = tc.want
		}
		if _, err := tokenRequest(context.Background(), srv.Client(), srv.URL, url.Values{}, ""); err == nil || err.Error() != tc.token {
			t.Errorf("token %d %s: %v\nwant %s", tc.status, tc.ctype, err, tc.token)
		}
	}
}
