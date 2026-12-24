package server

import "testing"

// The registry names what a waiting session waits for with Claude
// Code's words (2.1.337, table dxn). An MCP server's input request is
// "input needed", not "permission prompt" (it was written as the
// latter for every wait but the sandbox's).
func TestRegistryWaitingFor(t *testing.T) {
	for _, tc := range []struct{ in, sxh, cc string }{
		{"approval", "approval", "permission prompt"},
		{"sandbox", "approval", "sandbox request"},
		{"input needed", "input needed", "input needed"},
	} {
		if s, c := registryWaitingFor(tc.in); s != tc.sxh || c != tc.cc {
			t.Errorf("registryWaitingFor(%q) = %q, %q; want %q, %q", tc.in, s, c, tc.sxh, tc.cc)
		}
	}
}
