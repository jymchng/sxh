package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/netx"
)

// KeyFunc supplies the API key of a request when it does not come from
// the environment (a provider's apiKeyHelper, then the key stored with
// `sxh auth set`). refresh asks for a new key: the endpoint refused the
// last one. A *NoKeyError says that there is none.
type KeyFunc func(ctx context.Context, refresh bool) (string, error)

// KeySource says where a request's key came from.
type KeySource int

const (
	// KeyFromEnv: the provider's key variable (or no key).
	KeyFromEnv KeySource = iota
	// KeyFromHelper: an apiKeyHelper's output.
	KeyFromHelper
	// KeyStored: the key stored with `sxh auth set`.
	KeyStored
)

type keySourceKey struct{}

// WithKeySource returns ctx with a place where the KeyFunc of the
// request notes its key's source, and that place (KeyFromEnv until a
// KeyFunc says otherwise). An adapter whose headers depend on the
// source passes the ctx to SendWithKey and reads the place in build.
func WithKeySource(ctx context.Context) (context.Context, *KeySource) {
	src := new(KeySource)
	return context.WithValue(ctx, keySourceKey{}, src), src
}

// NoteKeySource records the source of the key a KeyFunc returns.
func NoteKeySource(ctx context.Context, s KeySource) {
	if p, ok := ctx.Value(keySourceKey{}).(*KeySource); ok && p != nil {
		*p = s
	}
}

type keyHelperFailureKey struct{}

// WithKeyHelperFailure returns ctx with fn, which is told when the
// apiKeyHelper of a request under ctx failed (the text after Claude
// Code's "apiKeyHelper failed: ").
func WithKeyHelperFailure(ctx context.Context, fn func(msg string)) context.Context {
	return context.WithValue(ctx, keyHelperFailureKey{}, fn)
}

func noteKeyHelperFailure(ctx context.Context, err error) {
	slog.Warn("apiKeyHelper failed: " + err.Error())
	if fn, ok := ctx.Value(keyHelperFailureKey{}).(func(string)); ok && fn != nil {
		fn(err.Error())
	}
}

// SendWithKey sends the request build makes for a key. A key from the
// environment (static) is used when there is one, as Claude Code prefers
// ANTHROPIC_API_KEY to apiKeyHelper; otherwise the key comes from the
// KeyFunc. A 401 answer is retried once with the KeyFunc's refreshed key
// when that key is another one: for a key from the environment too
// (OWN-101 row 6), whose refusal then checks the helper and the stored
// key again before it fails (Claude Code's "Invalid API key · Fix
// external API key").
func SendWithKey(ctx context.Context, hopts HTTPOptions, key KeyFunc, static string, build func(key string) (*http.Request, error)) (*http.Response, error) {
	if hopts.BearerHelper != nil {
		inner := build
		build = func(k string) (*http.Request, error) {
			req, err := inner(k)
			if err != nil || req == nil || req.Header.Get("Authorization") != "" {
				return req, err
			}
			// The helper's key is kept between requests (its TTL), so
			// this runs the command only when the key is due.
			token, herr := hopts.BearerHelper(ctx, false)
			if herr != nil {
				noteKeyHelperFailure(ctx, herr)
				token = ""
			}
			req.Header.Set("Authorization", strings.TrimSpace("Bearer "+token))
			return req, nil
		}
	}
	if hopts.HeaderHelper != nil {
		inner := build
		var extra http.Header
		// A failed run sends the request without the helper's headers.
		helped := func(refresh bool) {
			h, err := hopts.HeaderHelper(ctx, refresh)
			if err != nil {
				slog.Warn(err.Error())
			}
			extra = h
		}
		helped(false)
		build = func(k string) (*http.Request, error) {
			req, err := inner(k)
			if err != nil || len(extra) == 0 {
				return req, err
			}
			for n, vs := range extra {
				req.Header[n] = append([]string(nil), vs...)
			}
			return req, nil
		}
		// Requests that carry the headers follow no redirect.
		c := hopts.Client
		if c == nil {
			c = netx.ClientFor(ctx, 0)
		}
		cc := *c
		cc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		hopts.Client = &cc
		resp, err := sendWithKey(ctx, hopts, key, static, build)
		if err != nil || (resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden) {
			return noRedirect(resp, err, len(extra) > 0)
		}
		// 401 or 403: the helper runs again, and the request is sent
		// once more with its new headers.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
		resp.Body.Close()
		helped(true)
		resp, err = sendWithKey(ctx, hopts, key, static, build)
		return noRedirect(resp, err, len(extra) > 0)
	}
	return sendWithKey(ctx, hopts, key, static, build)
}

func sendWithKey(ctx context.Context, hopts HTTPOptions, key KeyFunc, static string, build func(key string) (*http.Request, error)) (*http.Response, error) {
	if _, ok := ctx.Value(keySourceKey{}).(*KeySource); !ok {
		ctx, _ = WithKeySource(ctx)
	}
	// Each request is checked before it is sent: a header value the
	// HTTP runtime refuses fails with Claude Code's message instead of
	// a transport error that would be retried.
	inner := build
	build = func(key string) (*http.Request, error) {
		req, err := inner(key)
		if err != nil || req == nil {
			return req, err
		}
		if err := checkRequestHeaders(ctx, req, key, hopts.KeyEnv); err != nil {
			return nil, err
		}
		return req, nil
	}
	k := static
	// fallback is the KeyFunc a refused environment key falls back to.
	var fallback KeyFunc
	if k != "" {
		fallback, key = key, nil
	}
	hopts.Client = sameOriginClient(ctx, hopts.Client)
	var noKey *NoKeyError
	if fallback != nil {
		probe, err := build("")
		if err != nil {
			return nil, err
		}
		ctx = WithKeyTarget(ctx, probe.URL.String())
	}
	if key != nil {
		// The key function sees where the request goes: a stored key is
		// bound to the origin it was stored for (security review
		// 2026-12-11), and a session's settings env may move the base
		// URL of its requests.
		probe, err := build("")
		if err != nil {
			return nil, err
		}
		ctx = WithKeyTarget(ctx, probe.URL.String())
		if k, err = key(ctx, false); err != nil {
			if nk, ok := AsNoKey(err); ok {
				if !nk.Keyless {
					return nil, nk
				}
				// Sent without a key; a refusal is reported as the
				// missing key.
				noKey, k, key = nk, "", nil
			} else {
				noteKeyHelperFailure(ctx, err)
				return nil, fmt.Errorf("apiKeyHelper failed: %w", err)
			}
		}
	}
	req, err := build(k)
	if err != nil {
		return nil, err
	}
	resp, err := hopts.Send(req)
	if err == nil && noKey != nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
		resp.Body.Close()
		e := *noKey
		e.Status = resp.StatusCode
		return nil, &e
	}
	if err == nil && fallback != nil && resp.StatusCode == http.StatusUnauthorized {
		// The environment's key was refused: the helper or the stored
		// key, read again, is tried once when it is another key.
		fresh, kerr := fallback(ctx, true)
		if kerr != nil || fresh == "" || fresh == k {
			NoteKeySource(ctx, KeyFromEnv)
			return resp, nil
		}
		req, err = build(fresh)
		if err != nil {
			NoteKeySource(ctx, KeyFromEnv)
			return resp, nil
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
		resp.Body.Close()
		return hopts.Send(req)
	}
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

// ErrHelperRedirect is the error of a redirect answer to a request that
// carries a customHeadersHelper's headers (Claude Code 2.1.341: such
// requests follow no redirect).
var ErrHelperRedirect = errors.New("Redirects are not followed with customHeadersHelper set")

// noRedirect refuses a redirect answer when the request carried the
// helper's headers.
func noRedirect(resp *http.Response, err error, helped bool) (*http.Response, error) {
	if err == nil && helped && resp.StatusCode >= 300 && resp.StatusCode < 400 {
		resp.Body.Close()
		return nil, ErrHelperRedirect
	}
	return resp, err
}

type keyTargetKey struct{}

// WithKeyTarget returns ctx telling a KeyFunc the URL its key is for.
func WithKeyTarget(ctx context.Context, target string) context.Context {
	return context.WithValue(ctx, keyTargetKey{}, target)
}

// KeyTarget is the URL a KeyFunc's key is for ("" when the caller did
// not say).
func KeyTarget(ctx context.Context) string {
	s, _ := ctx.Value(keyTargetKey{}).(string)
	return s
}

// ErrCrossOriginRedirect is the error of a redirect to another scheme,
// host or port: a request that may carry an API key (in Authorization,
// x-api-key or a custom header) never follows one there.
var ErrCrossOriginRedirect = errors.New("redirect to another host refused: a request that carries an API key follows redirects only on its own scheme, host and port")

// sameOriginClient is c (else the network's client for ctx) refusing
// redirects off the first request's origin.
func sameOriginClient(ctx context.Context, c *http.Client) *http.Client {
	if c == nil {
		c = netx.ClientFor(ctx, 0)
	}
	cc := *c
	prev := c.CheckRedirect
	cc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 0 {
			first := via[0].URL
			if !strings.EqualFold(req.URL.Scheme, first.Scheme) || !strings.EqualFold(req.URL.Host, first.Host) {
				return ErrCrossOriginRedirect
			}
		}
		if prev != nil {
			return prev(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &cc
}

// checkRequestHeaders trims the header values of req (as the fetch
// Headers of Claude Code's runtime do) and refuses one the HTTP
// runtime cannot send with a *netx.HeaderValueError naming where it
// came from: key is the request's key, keyEnv the variable of a key
// from the environment (Claude Code 2.1.337 rws: "Invalid X-Api-Key
// header value from ANTHROPIC_API_KEY: it contains a line break at
// character 41 (52 characters on 2 lines).").
func checkRequestHeaders(ctx context.Context, req *http.Request, key, keyEnv string) error {
	key = netx.TrimHeaderValue(key)
	var bad []string
	for n, vs := range req.Header {
		for i, v := range vs {
			if t := netx.TrimHeaderValue(v); t != v {
				vs[i] = t
			}
			if !netx.ValidHeaderValue(vs[i]) {
				bad = append(bad, n)
				break
			}
		}
	}
	if len(bad) == 0 {
		return nil
	}
	// Claude Code checks the key first, then the other headers, then
	// the auth token.
	sort.Slice(bad, func(i, j int) bool {
		return headerRank(bad[i]) < headerRank(bad[j]) || headerRank(bad[i]) == headerRank(bad[j]) && bad[i] < bad[j]
	})
	n := bad[0]
	v := req.Header.Get(n)
	keySource := func() string {
		if p, ok := ctx.Value(keySourceKey{}).(*KeySource); ok && p != nil {
			switch *p {
			case KeyFromHelper:
				return "apiKeyHelper"
			case KeyStored:
				return "stored"
			}
		}
		if keyEnv == "" {
			return "unknown"
		}
		return keyEnv
	}
	switch http.CanonicalHeaderKey(n) {
	case "X-Api-Key":
		src := "unknown"
		if key != "" && v == key {
			src = keySource()
		}
		return &netx.HeaderValueError{Header: "X-Api-Key", Source: src,
			Msg: fmt.Sprintf("Invalid X-Api-Key header value%s: %s.", netx.SourceSuffix(src), netx.HeaderValueProblem(v))}
	case "Authorization":
		tok, bearer := strings.CutPrefix(v, "Bearer ")
		src := "unknown"
		switch {
		case bearer && key != "" && tok == key:
			src = keySource()
		case bearer && tok == authTokenOf(ctx):
			src = "ANTHROPIC_AUTH_TOKEN"
		default:
			tok = v
		}
		return &netx.HeaderValueError{Header: "Authorization", Source: src,
			Msg: fmt.Sprintf("Invalid Authorization header value%s: %s.", netx.SourceSuffix(src), netx.HeaderValueProblem(tok))}
	}
	return &netx.HeaderValueError{Header: "other", Source: "sxh",
		Msg: fmt.Sprintf("Invalid request header value: %s.", netx.HeaderValueProblem(v))}
}

func headerRank(n string) int {
	switch http.CanonicalHeaderKey(n) {
	case "X-Api-Key":
		return 0
	case "Authorization":
		return 2
	}
	return 1
}

// authTokenOf is ANTHROPIC_AUTH_TOKEN in the request's environment.
func authTokenOf(ctx context.Context) string {
	lookup := netx.Lookup(nil)
	if e := netx.EnvFrom(ctx); e != nil {
		lookup = e.Lookup()
	}
	v, _ := netx.Aliased(lookup)("ANTHROPIC_AUTH_TOKEN")
	return netx.TrimHeaderValue(v)
}
