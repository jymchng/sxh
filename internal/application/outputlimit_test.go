package application

import (
	"testing"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/providers"
)

// OUT-01, OUT-02: the session's output limit, and both names of the
// variable (SXH_MAX_OUTPUT_TOKENS wins over CLAUDE_CODE_MAX_OUTPUT_TOKENS).
func TestOutputLimitEnvNames(t *testing.T) {
	providers.ForgetMaxTokens()
	s := &Services{}
	sess := &session.Session{ID: "ses_x"}
	cases := []struct {
		sxh, cc string
		model   string
		want    int
		assumed bool
	}{
		{"", "", "claude-sonnet-4-5", 32000, false},
		{"", "", "gpt-6-luna", 32000, true},
		{"", "50000", "claude-sonnet-4-5", 50000, false},
		{"20000", "", "claude-sonnet-4-5", 20000, false},
		{"20000", "50000", "claude-sonnet-4-5", 20000, false},
		{"", "100000", "claude-sonnet-4-5", 64000, false},
		{"", "40000", "gpt-6-luna", 40000, false},
	}
	for _, c := range cases {
		t.Setenv("SXH_MAX_OUTPUT_TOKENS", c.sxh)
		t.Setenv("CLAUDE_CODE_MAX_OUTPUT_TOKENS", c.cc)
		got, assumed := s.outputLimit(sess, "p", c.model)
		if got != c.want || assumed != c.assumed {
			t.Errorf("SXH=%q CC=%q %s: %d assumed=%v, want %d %v", c.sxh, c.cc, c.model, got, assumed, c.want, c.assumed)
		}
	}
}
