package config

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// CACHE-16: the prompt caching keys of a provider: cacheControl
// (provider and model), promptCacheKey, promptCacheRetention.
func TestPromptCacheSettings(t *testing.T) {
	dir := isolate(t)
	writeFile(t, filepath.Join(dir, "settings.json"), `{
	  "providers": {
	    "gw": {
	      "type": "openai", "baseUrl": "http://localhost:4000/v1", "apiKeyEnv": "GW_KEY",
	      "cacheControl": "auto", "promptCacheKey": false,
	      "models": [{"id": "anthropic/claude-opus-5-5", "aliases": ["opus"]}, {"id": "gemini-2.5-pro", "cacheControl": true}, {"id": "claude-x", "cacheControl": false}]
	    },
	    "oai": {"type": "openai", "apiKeyEnv": "OPENAI_API_KEY", "model": "gpt-6-luna", "cacheControl": true, "promptCacheKey": true, "promptCacheRetention": "24h"}
	  }
	}`)
	cfg, err := LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	gw, oai := cfg.Providers.Registry["gw"], cfg.Providers.Registry["oai"]
	if !gw.CacheControl.IsAuto() || gw.CacheControl.Ptr() != nil || *gw.PromptCacheKey.Ptr() != false {
		t.Fatalf("gw = %+v", gw)
	}
	if m := gw.ModelCacheControl(); len(m) != 2 || !m["gemini-2.5-pro"] || m["claude-x"] {
		t.Fatalf("gw model cacheControl = %v", m)
	}
	if *oai.CacheControl.Ptr() != true || *oai.PromptCacheKey.Ptr() != true || oai.PromptCacheRetention != "24h" {
		t.Fatalf("oai = %+v", oai)
	}
	// Absent keys are "auto".
	var pc ProviderConfig
	if !pc.CacheControl.IsAuto() || !pc.PromptCacheKey.IsAuto() || pc.CacheControl.Ptr() != nil {
		t.Fatal("zero value is not auto")
	}
	for v, want := range map[AutoBool]string{"": `"auto"`, AutoBoolAuto: `"auto"`, AutoBoolTrue: "true", AutoBoolFalse: "false"} {
		if b, _ := json.Marshal(v); string(b) != want {
			t.Errorf("marshal %q = %s", v, b)
		}
	}
}

func TestPromptCacheSettingsErrors(t *testing.T) {
	for body, want := range map[string]string{
		`{"providers": {"p": {"type": "openai", "model": "m", "apiKeyEnv": "K", "cacheControl": "yes"}}}`:                    `provider "p": cacheControl must be "auto", true or false, not "yes"`,
		`{"providers": {"p": {"type": "openai", "model": "m", "apiKeyEnv": "K", "promptCacheKey": 1}}}`:                      `promptCacheKey must be "auto", true or false, not 1`,
		`{"providers": {"p": {"type": "openai", "model": "m", "apiKeyEnv": "K", "cacheControl": "true"}}}`:                   `cacheControl must be "auto", true or false`,
		`{"providers": {"p": {"type": "openai", "model": "m", "apiKeyEnv": "K", "promptCacheRetention": "1h"}}}`:             `promptCacheRetention must be "in_memory" or "24h", not "1h"`,
		`{"providers": {"p": {"type": "openai", "apiKeyEnv": "K", "models": [{"id": "m", "cacheControl": "on"}]}}}`:          `model "m": cacheControl must be "auto", true or false`,
		`{"providers": {"p": {"type": "anthropic", "model": "m", "apiKeyEnv": "K", "cacheControl": false}}}`:                 `cacheControl needs an openai provider`,
		`{"providers": {"p": {"type": "anthropic", "model": "m", "apiKeyEnv": "K", "promptCacheKey": true}}}`:                `promptCacheKey needs an openai provider`,
		`{"providers": {"p": {"type": "fake", "model": "m", "promptCacheRetention": "24h"}}}`:                                `promptCacheRetention needs an openai provider`,
		`{"providers": {"p": {"type": "anthropic", "apiKeyEnv": "K", "models": [{"id": "m", "cacheControl": true}]}}}`:       `model "m": cacheControl needs an openai provider`,
		`{"providers": {"p": {"type": "openai", "model": "m", "apiKeyEnv": "K", "cache_control": true, "cacheControl": 1}}}`: `set twice`,
	} {
		dir := isolate(t)
		writeFile(t, filepath.Join(dir, "settings.json"), body)
		_, err := LoadRuntime("", nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s:\n  err  = %v\n  want %q", body, err, want)
		}
	}
}
