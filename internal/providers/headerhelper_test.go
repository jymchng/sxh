package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A customHeadersHelper's headers go with every request; a 401 or 403
// runs the helper again and resends; a redirect is not followed.
func TestSendWithKeyHeaderHelper(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("X-Team"))
		switch {
		case r.URL.Path == "/redirect":
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
		case r.Header.Get("X-Team") == "old":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()
	refreshed := false
	hopts := HTTPOptions{Client: srv.Client(), HeaderHelper: func(_ context.Context, refresh bool) (http.Header, error) {
		h := http.Header{}
		if refresh {
			refreshed = true
			h.Set("X-Team", "new")
		} else {
			h.Set("X-Team", "old")
		}
		return h, nil
	}}
	build := func(path string) func(string) (*http.Request, error) {
		return func(string) (*http.Request, error) {
			req, err := http.NewRequest(http.MethodPost, srv.URL+path, nil)
			if err == nil {
				req.Header.Set("X-Team", "from-custom-headers")
			}
			return req, err
		}
	}
	resp, err := SendWithKey(context.Background(), hopts, nil, "k", build("/v1"))
	if err != nil || resp.StatusCode != http.StatusOK || !refreshed || len(seen) != 2 || seen[0] != "old" || seen[1] != "new" {
		t.Fatalf("resp=%v err=%v refreshed=%v seen=%v", resp, err, refreshed, seen)
	}
	resp.Body.Close()
	if _, err := SendWithKey(context.Background(), hopts, nil, "k", build("/redirect")); !errors.Is(err, ErrHelperRedirect) {
		t.Fatalf("redirect: %v", err)
	}
	// Without the helper the redirect is the client's business.
	seen = nil
	resp, err = SendWithKey(context.Background(), HTTPOptions{Client: srv.Client()}, nil, "k", build("/v1"))
	if err != nil || seen[0] != "from-custom-headers" {
		t.Fatalf("no helper: %v %v", err, seen)
	}
	resp.Body.Close()
}
