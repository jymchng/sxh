package providers

import (
	"context"
	"fmt"
	"io"
	"net/http"
)

// KeyFunc supplies the API key of a request when it does not come from
// the environment (a provider's apiKeyHelper). refresh asks for a new
// key: the endpoint refused the last one.
type KeyFunc func(ctx context.Context, refresh bool) (string, error)

// SendWithKey sends the request build makes for a key. A key from the
// environment (static) is used when there is one, as Claude Code prefers
// ANTHROPIC_API_KEY to apiKeyHelper; otherwise the key comes from the
// KeyFunc, and a 401 answer is retried once with a refreshed key when
// that key is another one.
func SendWithKey(ctx context.Context, hopts HTTPOptions, key KeyFunc, static string, build func(key string) (*http.Request, error)) (*http.Response, error) {
	k := static
	if k != "" {
		key = nil
	}
	if key != nil {
		var err error
		if k, err = key(ctx, false); err != nil {
			return nil, fmt.Errorf("apiKeyHelper failed: %w", err)
		}
	}
	req, err := build(k)
	if err != nil {
		return nil, err
	}
	resp, err := hopts.Send(req)
	if err != nil || key == nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	fresh, kerr := key(ctx, true)
	if kerr != nil || fresh == "" || fresh == k {
		return resp, nil
	}
	req, err = build(fresh)
	if err != nil {
		return resp, nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
	resp.Body.Close()
	return hopts.Send(req)
}
