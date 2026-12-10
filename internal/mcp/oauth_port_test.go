package mcp

import (
	"net"
	"testing"
)

// The OAuth redirect listens on the fixed port when one is set, else on
// a port in 49152-65535 (Claude Code 2.1.341).
func TestCallbackListenerPort(t *testing.T) {
	for range 5 {
		ln, err := callbackListener(0)
		if err != nil {
			t.Fatal(err)
		}
		if p := ln.Addr().(*net.TCPAddr).Port; p < 49152 || p > 65535 {
			t.Errorf("port %d", p)
		}
		ln.Close()
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	fixed, err := callbackListener(port)
	if err != nil || fixed.Addr().(*net.TCPAddr).Port != port {
		t.Fatalf("fixed: %v", err)
	}
	fixed.Close()
}
