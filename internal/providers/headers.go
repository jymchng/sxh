package providers

import "net/http"

// ApplyHeaders adds a provider's custom headers to a request after the
// adapter set its own. A custom header named in authNames (for example
// Authorization) replaces the adapter's credential header, which is
// removed first, so the configured value is the only credential sent.
func ApplyHeaders(req *http.Request, custom http.Header, credential string, authNames ...string) {
	if len(custom) == 0 {
		return
	}
	for _, n := range authNames {
		if custom.Get(n) != "" {
			req.Header.Del(credential)
			break
		}
	}
	for n, vs := range custom {
		req.Header.Del(n)
		for _, v := range vs {
			req.Header.Add(n, v)
		}
	}
}
