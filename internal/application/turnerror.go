package application

import (
	"context"
	"encoding/json"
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
	// ErrCodeStructuredOutput: no StructuredOutput call matched the
	// schema within the limit.
	ErrCodeStructuredOutput = "structured_output"
	ErrCodeInternal         = "internal"
)

// Turn metadata keys holding the classification of a failed turn.
const (
	MetaErrorCode      = "error_code"
	MetaErrorRetryable = "error_retryable"
	// Claude Code's API error message of a turn a provider failure
	// ended (providers.DescribeAPIError): the text the user reads
	// (turn.failed error_message), Claude Code's error class and
	// apiError, the HTTP status, the request id and the raw error kept
	// as errorDetails.
	MetaErrorMessage   = "error_message"
	MetaErrorClass     = "error_class"
	MetaErrorAPI       = "error_api"
	MetaErrorStatus    = "error_status"
	MetaErrorRequestID = "error_request_id"
	MetaErrorDetails   = "error_details"
	MetaErrorType      = "error_type"
	MetaErrorModel     = "error_model"
	// MetaErrorResetsAt is when the usage limit that ended the turn
	// resets (Unix seconds).
	MetaErrorResetsAt = "error_resets_at"
)

// setTurnAPIError records Claude Code's API error message of a failed
// turn.
func setTurnAPIError(tr *turn.Turn, m *providers.APIErrorMessage) {
	if m == nil || m.Text == "" {
		return
	}
	if tr.Metadata == nil {
		tr.Metadata = map[string]string{}
	}
	set := func(k, v string) {
		if v != "" {
			tr.Metadata[k] = v
		}
	}
	set(MetaErrorMessage, m.Text)
	set(MetaErrorClass, m.Error)
	set(MetaErrorAPI, m.APIError)
	set(MetaErrorRequestID, m.RequestID)
	set(MetaErrorDetails, m.Details)
	set(MetaErrorType, m.ErrorType)
	set(MetaErrorModel, m.Model)
	if !m.ResetsAt.IsZero() {
		set(MetaErrorResetsAt, strconv.FormatInt(m.ResetsAt.Unix(), 10))
	}
	if r := m.Refusal; r != nil {
		raw, _ := json.Marshal(TurnRefusal{Model: m.Model, Category: r.Category, Explanation: r.Explanation, MessageID: r.MessageID,
			Structured: r.Structured, Replied: r.Replied})
		set(MetaErrorRefusal, string(raw))
	}
	if m.Status != 0 {
		tr.Metadata[MetaErrorStatus] = strconv.Itoa(m.Status)
	}
}

// TurnErrorMessage is Claude Code's API error message of a failed turn
// ("" when a provider failure did not end it).
func TurnErrorMessage(tr *turn.Turn) string {
	if tr == nil || tr.Status != turn.Failed {
		return ""
	}
	return tr.Metadata[MetaErrorMessage]
}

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
	var coded interface{ TurnErrorCode() string }
	if errors.As(err, &coded) {
		// A module's own reason to end the turn (the permission prompt
		// tool that does not exist).
		return coded.TurnErrorCode(), false
	}
	var so *agent.StructuredOutputError
	switch {
	case errors.As(err, &so):
		return ErrCodeStructuredOutput, false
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
