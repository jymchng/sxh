package envx

import (
	"slices"
	"testing"
)

// CLAUDE_CODE_SUBPROCESS_ENV_SCRUB strips the model and cloud provider
// credentials from subprocess environments, and nothing else.
func TestScrub(t *testing.T) {
	env := []string{"PATH=/bin", "ANTHROPIC_API_KEY=k", "SXH_ANTHROPIC_API_KEY=k", "AWS_SECRET_ACCESS_KEY=s", "OPENAI_API_KEY=o",
		"MY_PROVIDER_KEY=x", "GITHUB_TOKEN=g", "ANTHROPIC_BASE_URL=http://localhost"}
	t.Setenv(EnvScrub, "")
	t.Setenv("SXH_SUBPROCESS_ENV_SCRUB", "")
	if got := Scrub(env); !slices.Equal(got, env) {
		t.Fatalf("the environment changed without the switch: %v", got)
	}
	t.Setenv(EnvScrub, "1")
	AddScrubbed("MY_PROVIDER_KEY")
	want := []string{"PATH=/bin", "GITHUB_TOKEN=g", "ANTHROPIC_BASE_URL=http://localhost"}
	if got := Scrub(env); !slices.Equal(got, want) {
		t.Fatalf("scrubbed = %v, want %v", got, want)
	}
	// The SXH_ name of the switch works, and a false value turns it off.
	t.Setenv(EnvScrub, "")
	t.Setenv("SXH_SUBPROCESS_ENV_SCRUB", "true")
	if got := Scrub(env); len(got) != len(want) {
		t.Fatalf("SXH_SUBPROCESS_ENV_SCRUB=true: %v", got)
	}
	t.Setenv("SXH_SUBPROCESS_ENV_SCRUB", "0")
	if got := Scrub(env); len(got) != len(env) {
		t.Fatalf("SXH_SUBPROCESS_ENV_SCRUB=0: %v", got)
	}
}
