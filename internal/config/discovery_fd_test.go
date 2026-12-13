//go:build unix

package config

import (
	"os"
	"strconv"
	"sync"
	"syscall"
	"testing"
)

// Fact 16:36: CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR names a descriptor the
// Anthropic key is read from, and ANTHROPIC_AUTH_TOKEN alone selects the
// anthropic provider.
func TestKeyFromFileDescriptorAndAuthToken(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_API_KEY", "SXH_ANTHROPIC_API_KEY", "OPENAI_API_KEY", "SXH_PROVIDER_TYPE", "SXH_PROVIDER_DEFAULT", "ANTHROPIC_AUTH_TOKEN", "SXH_ANTHROPIC_AUTH_TOKEN"} {
		t.Setenv(k, "")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString("  sk-ant-from-fd\n"); err != nil {
		t.Fatal(err)
	}
	w.Close()
	// readKeyFD takes the descriptor and closes it: hand it a duplicate,
	// so r's own close (or finalizer) never closes a reused number.
	fd, err := syscall.Dup(int(r.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	t.Setenv(EnvAPIKeyFileDescriptor, strconv.Itoa(fd))
	keyFDOnce = sync.Once{}
	c := Default()
	c.Providers = Providers{Registry: map[string]ProviderConfig{}}
	resolveProviders(&c)
	if got := os.Getenv("ANTHROPIC_API_KEY"); got != "sk-ant-from-fd" {
		t.Fatalf("ANTHROPIC_API_KEY = %q", got)
	}
	if c.Providers.Default != "anthropic" || c.Providers.Registry["anthropic"].APIKeyEnv != EnvAnthropicKey {
		t.Fatalf("providers = %+v", c.Providers)
	}

	// The token alone.
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv(EnvAPIKeyFileDescriptor, "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "tok")
	c = Default()
	c.Providers = Providers{Registry: map[string]ProviderConfig{}}
	resolveProviders(&c)
	if c.Providers.Default != "anthropic" {
		t.Fatalf("ANTHROPIC_AUTH_TOKEN alone: providers = %+v", c.Providers)
	}
	// A bad number changes nothing.
	t.Setenv(EnvAPIKeyFileDescriptor, "not-a-number")
	keyFDOnce = sync.Once{}
	keyFromFileDescriptor()
	if got := os.Getenv("ANTHROPIC_API_KEY"); got != "" {
		t.Fatalf("a bad descriptor set the key: %q", got)
	}
}
