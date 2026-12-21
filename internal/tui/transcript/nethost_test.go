package transcript

import "testing"

func TestNetHostDropsThePort(t *testing.T) {
	for in, want := range map[string]string{
		"example.com:80": "example.com",
		"example.com":    "example.com",
		"[::1]:443":      "::1",
		"::1":            "::1",
		"host:http":      "host:http",
		"10.0.0.1:8080":  "10.0.0.1",
		"[fe80::1]":      "[fe80::1]",
	} {
		if got := netHost(in); got != want {
			t.Errorf("netHost(%q) = %q, want %q", in, got, want)
		}
	}
}
