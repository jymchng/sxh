package providers

import (
	"errors"
	"testing"
)

// The provider refusals Claude Code's reactive compaction answers
// (COMPACT-12): Anthropic's and the OpenAI-compatible ones, with the
// sizes they give.
func TestPromptTooLong(t *testing.T) {
	cases := []struct {
		err           error
		ok            bool
		actual, limit int64
	}{
		{&Error{Kind: ErrBadRequest, StatusCode: 400, Msg: `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 215000 tokens > 200000 maximum"}}`}, true, 215000, 200000},
		{&Error{Kind: ErrBadRequest, StatusCode: 400, Msg: "input length and `max_tokens` exceed context limit: 190000 + 32000 > 200000"}, true, 222000, 200000},
		{&Error{Kind: ErrBadRequest, StatusCode: 400, Msg: "This model's maximum context length is 128000 tokens. However, your messages resulted in 130500 tokens. Please reduce the length of the messages."}, true, 130500, 128000},
		{&Error{Kind: ErrBadRequest, StatusCode: 400, Msg: `{"error":{"code":"context_length_exceeded","message":"Input exceeds the context window"}}`}, true, 0, 0},
		{&Error{Kind: ErrBadRequest, StatusCode: 413, Msg: "request_too_large"}, true, 0, 0},
		{&Error{Kind: ErrRateLimit, StatusCode: 429, Msg: "prompt is too long"}, false, 0, 0},
		{&Error{Kind: ErrBadRequest, StatusCode: 400, Msg: "invalid tool schema"}, false, 0, 0},
		{errors.New("prompt is too long: 1 tokens > 0 maximum"), false, 0, 0},
	}
	for i, c := range cases {
		tl, ok := PromptTooLong(c.err)
		if ok != c.ok || tl.Actual != c.actual || tl.Limit != c.limit {
			t.Errorf("case %d: got %+v %v, want %d/%d %v", i, tl, ok, c.actual, c.limit, c.ok)
		}
	}
	if g := (TooLong{Actual: 215000, Limit: 200000}).Gap(); g != 15000 {
		t.Fatalf("gap = %d", g)
	}
	if g := (TooLong{}).Gap(); g != 0 {
		t.Fatalf("unknown gap = %d", g)
	}
}
