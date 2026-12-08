package providers

import "testing"

// CACHE-13, CACHE-14: which models get breakpoints and which endpoints
// get prompt_cache_key under "auto".
func TestNeedsCacheControl(t *testing.T) {
	for model, want := range map[string]bool{
		"claude-opus-5-5": true, "anthropic/claude-sonnet-4-6": true, "bedrock/us.anthropic.claude-haiku-4-5-v1:0": true,
		"vertex_ai/claude-opus-5-5@20261101": true, "openrouter/anthropic/claude-fable-5-2": true, "Claude-Sonnet-4-6": true,
		"gpt-6-luna": false, "gpt-4.1": false, "o3": false, "gemini-2.5-pro": false, "google/gemini-3-pro": false,
		"deepseek-chat": false, "": false,
	} {
		if got := NeedsCacheControl(model); got != want {
			t.Errorf("NeedsCacheControl(%q) = %v", model, got)
		}
	}
}

func TestAcceptsPromptCacheKey(t *testing.T) {
	for base, want := range map[string]bool{
		"https://api.openai.com/v1": true, "https://API.OPENAI.COM/v1/": true,
		"https://acme.openai.azure.com/openai/v1": true, "https://acme.cognitiveservices.azure.com/openai/v1": true,
		"https://openrouter.ai/api/v1": true, "https://api.x.ai/v1": true, "https://api.moonshot.ai/v1": true,
		"https://api.fireworks.ai/inference/v1": true,
		"http://localhost:4000/v1":              false, "https://llm.example.com/v1": false, "https://api.openai.com.evil.example/v1": false,
		"https://notopenai.azure.com/v1": false, "https://api.deepseek.com/v1": false, ":bad": false,
	} {
		if got := AcceptsPromptCacheKey(base); got != want {
			t.Errorf("AcceptsPromptCacheKey(%q) = %v", base, got)
		}
	}
}
