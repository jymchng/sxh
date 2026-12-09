package daemonlink

import "testing"

// An internal error shows its cause, not the bare "internal error".
func TestRPCErrorShowsInternalCause(t *testing.T) {
	e := &RPCError{Code: CodeInternal, Message: "internal error", Data: "provider: 400 bad request"}
	if got := e.Error(); got != "internal error: provider: 400 bad request" {
		t.Fatalf("Error() = %q", got)
	}
	e = &RPCError{Code: CodeConflict, Message: "cancelled", Data: "x"}
	if got := e.Error(); got != "cancelled" {
		t.Fatalf("other codes keep the message: %q", got)
	}
	e = &RPCError{Code: CodeInternal, Message: "internal error"}
	if got := e.Error(); got != "internal error" {
		t.Fatalf("no data: %q", got)
	}
}
