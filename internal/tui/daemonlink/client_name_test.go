package daemonlink

import (
	"testing"
	"time"
)

func TestIsDefaultSessionName(t *testing.T) {
	now := time.Date(2026, 12, 11, 6, 53, 0, 0, time.UTC)
	if n := DefaultSessionName("/w/sxws", now); !IsDefaultSessionName(n, "/w/sxws") {
		t.Fatalf("%q not recognised", n)
	}
	for _, n := range []string{"sxws", "my-name", "sxws-1211-06x3", "other-1211-0653", "sxws-1211-0653-2"} {
		if IsDefaultSessionName(n, "/w/sxws") {
			t.Errorf("%q taken for a default name", n)
		}
	}
}
