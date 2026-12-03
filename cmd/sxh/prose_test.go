package main

import (
	"os"
	"path/filepath"
	"testing"
)

// REND-22: tui.json maxProseWidth reaches the app; Claude Code's schema
// (an integer of at least 40, anything else dropped) applies.
func TestMaxProseWidthSetting(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tui.json")
	if err := os.WriteFile(p, []byte(`{"maxProseWidth": 100}`), 0o644); err != nil {
		t.Fatal(err)
	}
	tc, err := loadTUIConfig(p)
	if err != nil || proseWidth(tc.MaxProseWidth) != 100 {
		t.Fatalf("maxProseWidth 100: %v %+v", err, tc)
	}
	for in, want := range map[int]int{0: 0, 39: 0, 40: 40, -5: 0} {
		if got := proseWidth(in); got != want {
			t.Errorf("proseWidth(%d) = %d, want %d", in, got, want)
		}
	}
}
