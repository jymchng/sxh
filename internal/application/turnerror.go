package application

import (
	"context"
	"errors"
	"strconv"

	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// Error codes of a FAILED turn (HUB-07): turn.failed {error_code,
// retryable}, turn.get metadata and session.overview. Provider failures
// keep the provider's classification (providers.ErrorKind).
const (
	ErrCodeRateLimit      = string(providers.ErrRateLimit)
	ErrCodeOverloaded     = string(providers.ErrOverloaded)
	ErrCodeTimeout        = string(providers.ErrTimeout)
	ErrCodeNetwork        = string(providers.ErrNetwork)
	ErrCodeServer         = string(providers.ErrServer)
	ErrCodeAuth           = string(providers.ErrAuth)
	ErrCodeBadRequest     = string(providers.ErrBadRequest)
	ErrCodeProvider       = "provider"
	ErrCodeIterationLimit = "iteration_limit"
	ErrCodeHook           = "hook"
	ErrCodeInternal       = "internal"
)

// Turn metadata keys holding the classification of a failed turn.
const (
	MetaErrorCode      = "error_code"
	MetaErrorRetryable = "error_retryable"
)

// ClassifyTurnError maps the error that ended a turn onto an error code
// and whether submitting the same prompt again may succeed (the loop has
// already spent its own retries).
func ClassifyTurnError(err error) (code string, retryable bool) {
	if pe, ok := providers.AsError(err); ok {
		switch pe.Kind {
		case providers.ErrRateLimit, providers.ErrOverloaded, providers.ErrTimeout,
			providers.ErrNetwork, providers.ErrServer, providers.ErrAuth, providers.ErrBadRequest:
			return string(pe.Kind), pe.Retryable
		}
		return ErrCodeProvider, pe.Retryable
	}
	switch {
	case errors.Is(err, agent.ErrIterationLimit):
		return ErrCodeIterationLimit, false
	case errors.Is(err, context.DeadlineExceeded):
		return ErrCodeTimeout, true
	}
	return ErrCodeInternal, false
}

// setTurnErrorCode records the classification of a failed turn.
func setTurnErrorCode(tr *turn.Turn, code string, retryable bool) {
	if code == "" {
		code = ErrCodeInternal
	}
	if tr.Metadata == nil {
		tr.Metadata = map[string]string{}
	}
	tr.Metadata[MetaErrorCode] = code
	tr.Metadata[MetaErrorRetryable] = strconv.FormatBool(retryable)
}

// TurnErrorCode reads the classification of a failed turn; ok is false
// for a turn that did not fail or failed before codes were recorded.
func TurnErrorCode(tr *turn.Turn) (code string, retryable, ok bool) {
	if tr == nil || tr.Status != turn.Failed || tr.Metadata[MetaErrorCode] == "" {
		return "", false, false
	}
	return tr.Metadata[MetaErrorCode], tr.Metadata[MetaErrorRetryable] == "true", true
}
