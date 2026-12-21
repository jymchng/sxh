package composer

import "testing"

// Claude Code 2.1.353 (D353-74, captures/cc-2.1.353/vim-cjk): Latin,
// Han, Hiragana, Katakana and Hangul text are separate words for w, b
// and e. The stops are the capture's cursor columns as rune offsets.
func TestVimWordMotionsSplitCJKScripts(t *testing.T) {
	const text = "abc日本語def ひらがなカタカナ漢字한글xyz"
	walk := func(start, key string, n int) []int {
		m := vimModel(t, text)
		vim(m, start)
		var at []int
		for i := 0; i < n; i++ {
			vim(m, key)
			at = append(at, m.cur)
		}
		return at
	}
	eq := func(name string, got, want []int) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: %v, want %v", name, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: %v, want %v", name, got, want)
			}
		}
	}
	eq("w", walk("0", "w", 8), []int{3, 6, 10, 14, 18, 20, 22, 24})
	eq("b", walk("$", "b", 8), []int{22, 20, 18, 14, 10, 6, 3, 0})
	eq("e", walk("0", "e", 8), []int{2, 5, 8, 13, 17, 19, 21, 24})
	// WORD motions still take everything up to the blank.
	eq("W", walk("0", "W", 2), []int{10, 24})
	// dw deletes the Latin word only.
	m := vimModel(t, text)
	vim(m, "0dw")
	if got := m.Value(); got != "日本語def ひらがなカタカナ漢字한글xyz" {
		t.Fatalf("dw: %q", got)
	}
}
