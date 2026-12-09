package state

import (
	"testing"
	"time"
)

// TestCacheMissNeedsConfirm (SESS-22): the daemon-backed gate of the
// warm-cache question: warm cache, output produced, and not already
// acknowledged at this output count; a compaction acknowledges.
func TestCacheMissNeedsConfirm(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s := New()
	s.Load(Snapshot{Session: SessionInfo{ID: "ses-1"}})
	if CacheMissNeedsConfirm(s, now) {
		t.Fatal("asks without cache state")
	}
	exp := now.Unix() + 300
	s.SetExt(ExtPromptCache, &PromptCache{Warm: true, CachingObserved: true, TTL: "5m", ExpiresAt: &exp})
	s.SetExt(ExtUsageTotals, &UsageTotals{Output: 50})
	if !CacheMissNeedsConfirm(s, now) {
		t.Fatal("does not ask with a warm cache and output")
	}
	if CacheMissNeedsConfirm(s, now.Add(6*time.Minute)) {
		t.Fatal("asks after the TTL")
	}
	AckCacheMiss(s)
	if CacheMissNeedsConfirm(s, now) {
		t.Fatal("asks again without new output")
	}
	s.SetExt(ExtUsageTotals, &UsageTotals{Output: 80})
	if !CacheMissNeedsConfirm(s, now) {
		t.Fatal("does not ask after new output")
	}
}
