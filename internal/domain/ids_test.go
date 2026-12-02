// Package ids holds tests for the shared identifier helpers.
package domain

import (
	"strings"
	"testing"
)

func TestNewIDFormat(t *testing.T) {
	for _, p := range []string{PrefixSession, PrefixTurn, PrefixItem, PrefixEvent, PrefixApproval,
		PrefixWorker, PrefixExecution, PrefixLease, PrefixAttachment, PrefixArtifact, PrefixCheckpoint, PrefixIdempotency} {
		id := NewID(p)
		if err := ValidID(p, id); err != nil {
			t.Fatalf("NewID(%s) = %s: %v", p, id, err)
		}
		if !strings.HasPrefix(id, p+"_") {
			t.Fatalf("prefix missing: %s", id)
		}
	}
}

func TestIDsAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		id := NewSessionID()
		if seen[id] {
			t.Fatalf("duplicate id generated: %s", id)
		}
		seen[id] = true
	}
}

func TestValidIDRejects(t *testing.T) {
	cases := []string{
		"", "ses", "ses_", "ses_short", "trn_" + strings.Repeat("z", 24), "wrong_" + strings.Repeat("a", 24),
	}
	for _, id := range cases {
		if err := ValidID(PrefixSession, id); err == nil && id != "" {
			t.Fatalf("ValidID accepted %q", id)
		} else if id == "" && err == nil {
			t.Fatal("empty id must be invalid")
		}
	}
	if err := ValidID(PrefixSession, "ses_"+strings.Repeat("g", 24)); err == nil {
		t.Fatal("non-hex id must be invalid")
	}
}
