package application

import (
	"strings"
	"testing"
)

// LAUNCH-41: the recorded fingerprint of a session's API key is a short
// salted hash: stable for one session and key, different for another
// key or another session, never containing the key, empty without one.
func TestKeyFingerprint(t *testing.T) {
	a := keyFingerprint("ses_1", "sk-ant-api03-secret")
	if len(a) != 12 || strings.Contains(a, "secret") {
		t.Fatalf("fingerprint %q", a)
	}
	if keyFingerprint("ses_1", "sk-ant-api03-secret") != a {
		t.Fatal("not stable")
	}
	if keyFingerprint("ses_1", "sk-ant-api03-other") == a || keyFingerprint("ses_2", "sk-ant-api03-secret") == a {
		t.Fatal("not salted by session and key")
	}
	if keyFingerprint("ses_1", "") != "" {
		t.Fatal("a fingerprint without a key")
	}
}
