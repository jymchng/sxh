package extmodule

import (
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/plugins"
)

// The tests' scripted provider (type "") stands for Anthropic's API in
// the held PostToolUse gate; the environment checks stay.
func init() {
	heldPostGate = func(m *Module, providerName string) bool {
		t := m.app.ProviderType(providerName)
		return plugins.HeldPostToolUseOn(t == "anthropic" || t == "", envx.Lookup)
	}
}
