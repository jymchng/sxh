package app

import (
	"fmt"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// After a turn fails on an API error, Claude Code 2.1.339 puts what to
// do next in the empty prompt as its placeholder (ZCo/eRo): try again,
// fix something first, or "Run /rewind to go back"; nothing when the
// remedy is to wait or nothing helps. The next prompt (or turn) takes
// it away. The first two read "Send a message to try again" and "Once
// fixed, send a message" since 2.1.352 (the parity run errors/credit.tui
// of 2.1.353; bundle counts 351/352/353: "Resend your message to try
// again" 1/0/0, "Once fixed, resend your message" 1/0/0, "Once fixed,
// send a message" 0/1/1).

const (
	placeholderTryAgain = "Send a message to try again"
	placeholderFixed    = "Once fixed, send a message"
	placeholderRewind   = "Run /rewind to go back"
)

// errorRemedy is Claude Code's YCo (by apiError) and JCo (by error
// class) folded into the placeholder text ("" = none: wait, blocked).
var (
	remedyByAPIError = map[string]string{
		"max_output_tokens": placeholderTryAgain, "no_response": placeholderTryAgain, "connection_failed": placeholderTryAgain,
		"request_timeout": placeholderTryAgain, "stream_idle_timeout": placeholderTryAgain, "computer_slept": placeholderTryAgain,
		"empty_completion": placeholderTryAgain, "malformed_tool_use_exhausted": placeholderTryAgain, "unexpected_response": placeholderTryAgain,
		"media_removed": placeholderTryAgain, "pdf_too_large": placeholderTryAgain, "pdf_password_protected": placeholderTryAgain,
		"effort_requires_thinking": placeholderFixed, "tls_untrusted_ca": placeholderFixed, "tls_cert_signature_failure": placeholderFixed,
		"client_certificate": placeholderFixed, "tls_cert_invalid": placeholderFixed, "gateway_content_type": placeholderFixed,
		"provider_credentials": placeholderFixed, "api_key_auth_disabled": placeholderFixed, "org_disabled_credential": placeholderFixed,
		"invalid_credential_header": placeholderFixed, "no_credential": placeholderFixed, "token_revoked": placeholderFixed,
		"model_requires_usage_credits": placeholderFixed, "long_context_credits_required": placeholderFixed, "no_allowed_fallback": placeholderFixed,
		"autocompact_thrashing": placeholderFixed, "prompt_too_long": placeholderFixed, "blocking_limit": placeholderFixed,
		"tool_history_mismatch": placeholderRewind, "message_over_context_limit": placeholderRewind,
		"usage_limit_reached": "", "hook_denied": "", "dlp_request_denied": "", "safety_monitor_blocked": "",
	}
	remedyByClass = map[string]string{
		"overloaded": placeholderTryAgain, "server_error": placeholderTryAgain, "max_output_tokens": placeholderTryAgain,
		"rate_limit": placeholderTryAgain, "unknown": placeholderTryAgain,
		"authentication_failed": placeholderFixed, "oauth_org_not_allowed": placeholderFixed, "account_on_hold": placeholderFixed,
		"verification_required": placeholderFixed, "billing_error": placeholderFixed, "cloud_credential_error": placeholderFixed,
		"invalid_request": placeholderFixed, "model_not_found": placeholderFixed,
	}
	// remedyByCode reads sxh-daemon's error_code when the turn record
	// carries no Claude Code class (an older daemon).
	remedyByCode = map[string]string{
		"rate_limit": placeholderTryAgain, "overloaded": placeholderTryAgain, "timeout": placeholderTryAgain,
		"network": placeholderTryAgain, "server": placeholderTryAgain, "auth": placeholderFixed,
	}
)

// errorRemedy picks the placeholder of a failed turn from its metadata
// (error_api, error_class, error_status: turn.failed carries them,
// feature turn_error_class) or, failing that, its error_code. It never
// reads the message text.
func errorRemedy(meta map[string]string, code string) string {
	status, _ := strconv.Atoi(meta["error_status"])
	if status == 451 {
		return ""
	}
	if api := meta["error_api"]; api != "" && api != "request_too_large" {
		return remedyByAPIError[api]
	}
	class := meta["error_class"]
	if class == "" {
		if meta["error_message"] == "" && code == "" {
			return ""
		}
		if r, ok := remedyByCode[code]; ok {
			return r
		}
		class = "unknown"
	}
	switch {
	case status == 413:
		return placeholderRewind
	case class == "unknown" && status == 400:
		return ""
	}
	return remedyByClass[class]
}

type errorPlaceholderState struct{ shown string }

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		switch ev.Type {
		case "turn.failed":
			var p struct {
				TurnID       string `json:"turn_id"`
				ErrorCode    string `json:"error_code"`
				ErrorMessage string `json:"error_message"`
				ErrorAPI     string `json:"error_api"`
				ErrorClass   string `json:"error_class"`
				ErrorStatus  any    `json:"error_status"`
			}
			if ev.Decode(&p) != nil || p.ErrorMessage == "" {
				return nil
			}
			meta := map[string]string{"error_message": p.ErrorMessage}
			if t := m.s.Turn(p.TurnID); t != nil {
				if src := t.Metadata["source"]; src != "" && src != "user" {
					// A turn a background notice, a schedule or a
					// message started: there is no message of the
					// user's to resend, and Claude Code 2.1.351 leaves
					// the prompt as it is (live capture, D348-09).
					return nil
				}
				for k, v := range t.Metadata {
					meta[k] = v
				}
			}
			// turn.failed carries the turn's error_api and error_status
			// (docs/protocol/turns.md §5.1).
			for k, v := range map[string]string{"error_api": p.ErrorAPI, "error_class": p.ErrorClass, "error_status": fmt.Sprint(p.ErrorStatus)} {
				if v != "" && v != "<nil>" {
					meta[k] = v
				}
			}
			text := errorRemedy(meta, p.ErrorCode)
			if text == "" || m.comp.Value() != "" || m.comp.Placeholder() != "" {
				return nil
			}
			m.comp.SetPlaceholder(text)
			feature[errorPlaceholderState](m, "error_placeholder").shown = text
		case "turn.started":
			m.clearErrorPlaceholder()
		}
		return nil
	})
	RegisterSubmitHook(func(m *Model, _ composer.Submission) (tea.Cmd, bool) {
		m.clearErrorPlaceholder()
		return nil, false
	})
}

func (m *Model) clearErrorPlaceholder() {
	st := feature[errorPlaceholderState](m, "error_placeholder")
	if st.shown != "" && m.comp.Placeholder() == st.shown {
		m.comp.SetPlaceholder("")
	}
	st.shown = ""
}
