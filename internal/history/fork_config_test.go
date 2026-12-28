package history

import "testing"

// OWN-122: a fork of a session that still runs on the key it began with
// does not copy that key's fingerprint (it is salted with the source's
// id): `sxh -p --resume <fork>` was refused as a key switch.
func TestForkConfigDropsTheKeyFingerprint(t *testing.T) {
	src := map[string]string{"api_key_fp": "0123456789ab", "model": "m", "effort": "high"}
	got := forkConfig(src, "0123456789ab")
	if _, ok := got["api_key_fp"]; ok || got["model"] != "m" || got["effort"] != "high" || len(got) != 2 {
		t.Fatalf("fork config %v", got)
	}
	if src["api_key_fp"] == "" {
		t.Fatal("the source's configuration was changed")
	}
	// The source runs on another key now, or its key cannot be read:
	// the fork stays refused, as the source is.
	for _, now := range []string{"ffffffffffff", ""} {
		if got := forkConfig(src, now); got["api_key_fp"] != "0123456789ab" {
			t.Fatalf("key changed (%q): fork config %v", now, got)
		}
	}
}
