package providers

import (
	"errors"
	"testing"
)

// api_error_type: the body's error.type when it is an identifier, as
// Claude Code 2.1.339 reports it (parity harness, errors/credit and
// errors/auth).
func TestDescribeAPIErrorType(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low"}}`, "invalid_request_error"},
		{`{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, "authentication_error"},
		{`<html>bad gateway</html>`, ""},
		{`{"error":{"type":"not an identifier"}}`, ""},
	} {
		err := &Error{Provider: "anthropic", Kind: ErrBadRequest, StatusCode: 400, Body: tc.body, Msg: "x"}
		m, ok := DescribeAPIError(errors.Join(err))
		if !ok {
			m, ok = DescribeAPIError(err)
		}
		if !ok || m.ErrorType != tc.want {
			t.Errorf("%s: ok %v type %q, want %q", tc.body, ok, m.ErrorType, tc.want)
		}
	}
}
