package providers

import (
	"context"
	"errors"
)

// TokenCounter is a provider that counts the tokens of a text as model
// reads it: Anthropic's POST /v1/messages/count_tokens, which Claude
// Code's Read calls to size a large file (TOOL-20). OpenAI-compatible
// providers have no such endpoint and do not implement it.
type TokenCounter interface {
	CountTokens(ctx context.Context, model, text string) (int, error)
}

// ErrNoTokenCount reports a provider that cannot count tokens.
var ErrNoTokenCount = errors.New("providers: the provider does not count tokens")

// CountTokens counts text with p when p is a TokenCounter (ok=false
// otherwise, or when the count failed: Claude Code then falls back to
// its rough estimate).
func CountTokens(ctx context.Context, p Provider, model, text string) (int, bool) {
	tc, ok := p.(TokenCounter)
	if !ok || p == nil {
		return 0, false
	}
	n, err := tc.CountTokens(ctx, model, text)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// CountTokens implements TokenCounter with the provider that answers
// the turn's requests now: the fallback once it took over, else the
// primary (with the fallback's model rewrite).
func (w *WithFallback) CountTokens(ctx context.Context, model, text string) (int, error) {
	p := w.Primary
	if w.State != nil && w.State.Active() {
		p = w.Fallback
		if w.Rewrite != nil {
			req := Request{Model: model}
			w.Rewrite(&req)
			model = req.Model
		}
	}
	tc, ok := p.(TokenCounter)
	if !ok {
		return 0, ErrNoTokenCount
	}
	return tc.CountTokens(ctx, model, text)
}

// RequestTokenCounter is a provider that counts a text with tools
// declared (Anthropic's count_tokens with a tools list): Claude Code's
// /context counts each part of the context so (2.1.351).
type RequestTokenCounter interface {
	CountRequestTokens(ctx context.Context, model, text string, tools []ToolDef) (int, error)
}

// CountRequestTokens implements RequestTokenCounter with the provider
// that answers the turn's requests now (see CountTokens).
func (w *WithFallback) CountRequestTokens(ctx context.Context, model, text string, tools []ToolDef) (int, error) {
	p := w.Primary
	if w.State != nil && w.State.Active() {
		p = w.Fallback
		if w.Rewrite != nil {
			req := Request{Model: model}
			w.Rewrite(&req)
			model = req.Model
		}
	}
	tc, ok := p.(RequestTokenCounter)
	if !ok {
		return 0, ErrNoTokenCount
	}
	return tc.CountRequestTokens(ctx, model, text, tools)
}
