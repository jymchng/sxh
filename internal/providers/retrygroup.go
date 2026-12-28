package providers

import "context"

// EnvRetryGroupHeader is Claude Code's CLAUDE_CODE_RETRY_GROUP_HEADER: a
// true value adds the header RetryGroupHeader to each request of the
// Anthropic API. Off by default.
const EnvRetryGroupHeader = "CLAUDE_CODE_RETRY_GROUP_HEADER"

// RetryGroupHeader names the group a request belongs to: a UUID that the
// retries of one request share, and that a new request changes (Claude
// Code 2.1.358, live: three tries of a request answered 529 carried one
// value; the next request of the turn another).
const RetryGroupHeader = "anthropic-retry-group-id"

type retryGroupKey struct{}

// WithRetryGroup gives the requests made with ctx a new retry group: the
// caller that retries a request keeps ctx over its tries.
func WithRetryGroup(ctx context.Context) context.Context {
	return context.WithValue(ctx, retryGroupKey{}, newRequestID())
}

// RetryGroup is the retry group of ctx, or a new one for a request whose
// caller does not retry it.
func RetryGroup(ctx context.Context) string {
	if id, _ := ctx.Value(retryGroupKey{}).(string); id != "" {
		return id
	}
	return newRequestID()
}
