package providers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
)

// ErrorKind classifies provider failures. Classification drives the
// agent loop's retry decisions and observability.
type ErrorKind string

const (
	ErrAuth       ErrorKind = "auth"
	ErrRateLimit  ErrorKind = "rate_limit"
	ErrTimeout    ErrorKind = "timeout"
	ErrCancelled  ErrorKind = "cancelled"
	ErrBadRequest ErrorKind = "bad_request"
	ErrServer     ErrorKind = "server"
	// ErrOverloaded marks a provider that is temporarily overloaded or
	// unavailable (HTTP 503/529, Anthropic overloaded_error). It is
	// retryable and triggers the configured fallback model.
	ErrOverloaded ErrorKind = "overloaded"
	ErrNetwork    ErrorKind = "network"
	ErrUnknown    ErrorKind = "unknown"
)

// Error is the normalised provider failure. Retryable reports whether the
// caller may retry the same request after a backoff.
type Error struct {
	Provider   string
	Kind       ErrorKind
	StatusCode int
	Retryable  bool
	Msg        string
}

func (e *Error) Error() string {
	return fmt.Sprintf("provider %s: %s: %s", e.Provider, e.Kind, e.Msg)
}

// AsError extracts a *Error from an error chain.
func AsError(err error) (*Error, bool) {
	var pe *Error
	if errors.As(err, &pe) {
		return pe, true
	}
	return nil, false
}

// Classify maps an HTTP status or transport error onto a normalised
// *Error for the named provider.
func Classify(provider string, statusCode int, err error) *Error {
	pe := &Error{Provider: provider, StatusCode: statusCode}
	switch {
	case errors.Is(err, context.Canceled):
		pe.Kind, pe.Retryable, pe.Msg = ErrCancelled, false, "request cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		pe.Kind, pe.Retryable, pe.Msg = ErrTimeout, true, "request timed out"
	case err != nil:
		var ne net.Error
		if errors.As(err, &ne) {
			pe.Kind, pe.Retryable, pe.Msg = ErrNetwork, true, ne.Error()
			return pe
		}
		pe.Kind, pe.Retryable, pe.Msg = ErrNetwork, true, err.Error()
		return pe
	}
	if err == nil && statusCode != 0 {
		pe.Msg = fmt.Sprintf("http %d", statusCode)
		switch {
		case statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden:
			pe.Kind, pe.Retryable = ErrAuth, false
		case statusCode == http.StatusTooManyRequests:
			pe.Kind, pe.Retryable = ErrRateLimit, true
		case statusCode == http.StatusRequestTimeout:
			pe.Kind, pe.Retryable = ErrTimeout, true
		case statusCode >= 400 && statusCode < 500:
			pe.Kind, pe.Retryable = ErrBadRequest, false
		case statusCode == http.StatusServiceUnavailable || statusCode == 529:
			pe.Kind, pe.Retryable = ErrOverloaded, true
		case statusCode >= 500:
			pe.Kind, pe.Retryable = ErrServer, true
		default:
			pe.Kind, pe.Retryable = ErrUnknown, false
		}
	}
	if pe.Kind == "" {
		pe.Kind, pe.Msg = ErrUnknown, "unknown provider error"
	}
	return pe
}

// IsOverloaded reports whether err is a provider failure meaning the
// model is overloaded or temporarily unavailable.
func IsOverloaded(err error) bool {
	pe, ok := AsError(err)
	return ok && pe.Kind == ErrOverloaded
}

// Sanitize truncates provider error bodies so prompt content never leaks
// into logs at full length.
func Sanitize(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
