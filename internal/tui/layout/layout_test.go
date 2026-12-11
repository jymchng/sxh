package layout

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

const (
	family = "\U0001F468‍\U0001F469‍\U0001F467"
	eAcute = "é"
)

func w(s string) int { return ansi.StringWidth(s) }

func TestTooSmall(t *testing.T) {
	cases := []struct {
		s    Size
		want bool
	}{
		{Size{40, 12}, false}, {Size{20, 1}, false}, {Size{1, 1}, false}, {Size{200, 60}, false}, {Size{0, 0}, true}, {Size{10, 0}, true},
	}
	for _, c := range cases {
		if got := c.s.TooSmall(); got != c.want {
			t.Errorf("%+v.TooSmall() = %v", c.s, got)
		}
	}
}

// The conversation screen: header, flexible transcript, composer, footer.
func screen() []Region {
	return []Region{
		{Name: "header", Min: 1, Want: 1},
		{Name: "transcript", Min: 0, Flex: true},
		{Name: "composer", Min: 3, Want: 5},
		{Name: "footer", Min: 1, Want: 2, ShedPri: 2},
	}
}

func sum(xs []int) int {
	n := 0
	for _, x := range xs {
		n += x
	}
	return n
}

func TestAllocate(t *testing.T) {
	cases := []struct {
		name    string
		total   int
		regions []Region
		want    []int
	}{
		{"ample: flex takes the rest", 30, screen(), []int{1, 22, 5, 2}},
		{"exactly the wants", 8, screen(), []int{1, 0, 5, 2}},
		{"short: high ShedPri sheds first", 7, screen(), []int{1, 0, 5, 1}},
		{"shorter: composer loses its want next", 6, screen(), []int{1, 0, 4, 1}},
		{"only the mins", 5, screen(), []int{1, 0, 3, 1}},
		{"below the mins: earlier regions keep theirs", 3, screen(), []int{1, 0, 2, 0}},
		{"zero rows", 0, screen(), []int{0, 0, 0, 0}},
		{"negative rows clamp to zero", -4, screen(), []int{0, 0, 0, 0}},
		{"two flex split evenly, remainder last", 11, []Region{{Flex: true}, {Flex: true}}, []int{5, 6}},
		{"flex with a min", 10, []Region{{Min: 4, Flex: true}, {Min: 1, Want: 3}}, []int{7, 3}},
		{"no flex leaves rows unused", 10, []Region{{Min: 1, Want: 2}, {Want: 3}}, []int{2, 3}},
		{"want below min is ignored", 10, []Region{{Min: 4, Want: 2}}, []int{4}},
		{"stable order within a shed priority", 3, []Region{{Want: 2, ShedPri: 1}, {Want: 2, ShedPri: 1}}, []int{2, 1}},
		{"lower ShedPri wins even when listed later", 3, []Region{{Want: 2, ShedPri: 5}, {Want: 2, ShedPri: 1}}, []int{1, 2}},
		{"no regions", 10, nil, []int{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Allocate(c.total, c.regions)
			if !slices.Equal(got, c.want) {
				t.Errorf("Allocate(%d) = %v, want %v", c.total, got, c.want)
			}
		})
	}
}

func TestAllocateInvariants(t *testing.T) {
	for total := -2; total <= 40; total++ {
		got := Allocate(total, screen())
		if s := sum(got); s > max(total, 0) {
			t.Errorf("Allocate(%d) sums to %d", total, s)
		}
		for i, h := range got {
			if h < 0 {
				t.Errorf("Allocate(%d)[%d] = %d", total, i, h)
			}
		}
		// With a flex region every row is used.
		if total >= 0 && sum(got) != total {
			t.Errorf("Allocate(%d) with a flex region left rows unused: %v", total, got)
		}
		// Growing the screen never shrinks a region.
		if total > 0 {
			prev := Allocate(total-1, screen())
			for i := range got {
				if got[i] < prev[i] {
					t.Errorf("region %d shrank from %d to %d when total grew to %d", i, prev[i], got[i], total)
				}
			}
		}
	}
}

func TestRule(t *testing.T) {
	for _, width := range []int{1, 40, 80, 120} {
		r := Rule(width, "─")
		if w(r) != width || strings.Trim(r, "─") != "" {
			t.Errorf("Rule(%d) = %q (%d cells)", width, r, w(r))
		}
	}
	if Rule(0, "─") != "" || Rule(-1, "─") != "" {
		t.Error("Rule of no width should be empty")
	}
	// A two-cell glyph pads the odd cell with a space.
	if r := Rule(5, "══"); w(r) != 5 || r != "════ " {
		t.Errorf("Rule(5, wide) = %q", r)
	}
	if r := Rule(3, ""); w(r) != 0 && w(r) != 3 {
		t.Errorf("Rule with empty glyph = %q", r)
	}
}

func TestTitledRule(t *testing.T) {
	long := strings.Repeat("very-long-session-title-", 10)
	for _, width := range []int{40, 80, 120} {
		for _, title := range []string{"calc-mod", long, "漢字のセッション名", family + " family"} {
			r := TitledRule(width, "─", title)
			if w(r) != width {
				t.Errorf("TitledRule(%d, %q) is %d cells: %q", width, title, w(r), r)
			}
			if !strings.HasSuffix(r, " ─") || !strings.HasPrefix(r, "───") {
				t.Errorf("TitledRule(%d, %q) shape = %q", width, title, r)
			}
			if w(title) > width-6 && !strings.Contains(r, "…") {
				t.Errorf("TitledRule(%d) long title not truncated with …: %q", width, r)
			}
		}
	}
	if got := TitledRule(20, "─", "calc-mod"); got != "───────── calc-mod ─" {
		t.Errorf("TitledRule(20) = %q", got)
	}
	// Too narrow for a title: a plain rule.
	if got := TitledRule(7, "─", "x"); got != "───────" {
		t.Errorf("TitledRule(7) = %q", got)
	}
	if got := TitledRule(8, "─", "abcdef"); w(got) != 8 || !strings.Contains(got, "…") {
		t.Errorf("TitledRule(8) = %q", got)
	}
	if got := TitledRule(30, "─", ""); got != Rule(30, "─") {
		t.Errorf("empty title = %q", got)
	}
}

// samples mixes ASCII, CJK, emoji clusters, combining marks and SGR.
var samples = []string{
	"", "a", "hello world", "漢字漢字漢字漢字漢字", family + family + family, "caf" + eAcute + " au lait",
	"\x1b[1mbold\x1b[0m and plain", "🇯🇵 flag " + strings.Repeat("x", 50), strings.Repeat("─", 90),
}

func TestFit(t *testing.T) {
	for _, width := range []int{1, 5, 13, 40} {
		for _, h := range []int{-1, 0, 3, 20} {
			out := Fit(samples, width, h)
			wantLen := h
			if h < 0 {
				wantLen = len(samples)
			}
			if len(out) != wantLen {
				t.Errorf("Fit(w=%d,h=%d) has %d lines", width, h, len(out))
			}
			for i, l := range out {
				if w(l) > width {
					t.Errorf("Fit(w=%d) line %d is %d cells: %q", width, i, w(l), l)
				}
				if i < len(samples) && w(samples[i]) <= width && l != samples[i] {
					t.Errorf("Fit changed a line that fits: %q -> %q", samples[i], l)
				}
				if i >= len(samples) && l != "" {
					t.Errorf("Fit padding line %d = %q", i, l)
				}
			}
		}
	}
	if got := Fit([]string{"a", "b", "c"}, 10, 2); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("Fit trims from the bottom: %q", got)
	}
}

func TestTail(t *testing.T) {
	lines := []string{"1", "2", "3", "4"}
	if got := Tail(lines, 2); !slices.Equal(got, []string{"3", "4"}) {
		t.Errorf("Tail 2 = %q", got)
	}
	if got := Tail(lines, 6); !slices.Equal(got, []string{"", "", "1", "2", "3", "4"}) {
		t.Errorf("Tail 6 = %q", got)
	}
	if got := Tail(lines, 4); !slices.Equal(got, lines) {
		t.Errorf("Tail 4 = %q", got)
	}
	if Tail(lines, 0) != nil || Tail(lines, -1) != nil {
		t.Error("Tail of no height should be nil")
	}
	if got := Tail(nil, 2); !slices.Equal(got, []string{"", ""}) {
		t.Errorf("Tail(nil, 2) = %q", got)
	}
}

func TestSplitLines(t *testing.T) {
	if SplitLines("") != nil {
		t.Error("empty block should be no lines")
	}
	if got := SplitLines("a\nb\n"); !slices.Equal(got, []string{"a", "b", ""}) {
		t.Errorf("SplitLines = %q", got)
	}
}

func TestJoinRight(t *testing.T) {
	if got := JoinRight("left", "right", 20, 1, 2); got != "left          right" || w(got) != 19 {
		t.Errorf("JoinRight = %q (%d)", got, w(got))
	}
	// Not enough room for the gap: right is dropped.
	if got := JoinRight("0123456789", "abcde", 16, 0, 2); got != "0123456789" {
		t.Errorf("JoinRight no room = %q", got)
	}
	// Exactly enough room.
	if got := JoinRight("0123456789", "abcde", 17, 0, 2); got != "0123456789  abcde" {
		t.Errorf("JoinRight exact = %q", got)
	}
	// Left wider than the line is truncated.
	if got := JoinRight(strings.Repeat("x", 30), "r", 10, 0, 1); w(got) != 10 || !strings.HasSuffix(got, "…") {
		t.Errorf("JoinRight wide left = %q", got)
	}
	if got := JoinRight("only", "", 10, 0, 1); got != "only" {
		t.Errorf("JoinRight empty right = %q", got)
	}
	// Width invariant across samples.
	for _, width := range []int{1, 10, 40, 80} {
		for _, l := range samples {
			for _, r := range samples {
				for _, margin := range []int{0, 1, 2} {
					got := JoinRight(l, r, width, margin, 2)
					if w(got) > width {
						t.Fatalf("JoinRight(%q, %q, %d, %d) is %d cells", l, r, width, margin, w(got))
					}
					if r != "" && strings.HasSuffix(got, r) && w(l)+2+w(r)+margin <= width && w(got) != width-margin {
						t.Errorf("JoinRight(%q, %q, %d, %d) does not end at the margin: %d cells", l, r, width, margin, w(got))
					}
				}
			}
		}
	}
}

func TestCenter(t *testing.T) {
	if got := Center("ab", 6); got != "  ab" {
		t.Errorf("Center = %q", got)
	}
	if got := Center("abc", 6); got != " abc" {
		t.Errorf("Center odd = %q", got)
	}
	if got := Center("toolong", 3); got != "toolong" {
		t.Errorf("Center wider = %q", got)
	}
	for _, width := range []int{10, 40, 80} {
		for _, s := range samples {
			got := Center(s, width)
			if w(s) <= width && w(got) > width {
				t.Errorf("Center(%q, %d) is %d cells", s, width, w(got))
			}
			if w(s) < width {
				left := w(got) - w(s)
				if right := width - w(got); left < 0 || right < left || right-left > 1 {
					t.Errorf("Center(%q, %d) not centred: left %d right %d", s, width, left, right)
				}
			}
		}
	}
}

func TestOverlay(t *testing.T) {
	base := strings.Repeat(".", 20)
	if got := Overlay(base, "[pill]", 20, "right"); got != "............[pill]" {
		t.Errorf("Overlay right = %q", got)
	}
	if got := Overlay(base, "[pill]", 20, "center"); got != ".......[pill]" {
		t.Errorf("Overlay center = %q", got)
	}
	// Short base is padded up to the overlay column.
	if got := Overlay("ab", "[p]", 10, "right"); got != "ab   [p]" {
		t.Errorf("Overlay short base = %q", got)
	}
	// Overlay wider than the line is truncated to it.
	if got := Overlay(base, strings.Repeat("o", 30), 10, "right"); got != strings.Repeat("o", 10) {
		t.Errorf("Overlay wide = %q", got)
	}
	// Width invariant, including wide runes cut at the overlay column.
	for _, width := range []int{8, 12, 40, 80} {
		for _, b := range samples {
			for _, o := range []string{"↓ 3 new messages", "[1]", "漢字", family} {
				for _, align := range []string{"right", "center"} {
					got := Overlay(b, o, width, align)
					if w(got) > width {
						t.Errorf("Overlay(%q, %q, %d, %s) is %d cells", b, o, width, align, w(got))
					}
					if w(o) < width && !strings.HasSuffix(got, o) {
						t.Errorf("Overlay(%q, %q, %d, %s) lost the overlay: %q", b, o, width, align, got)
					}
				}
			}
		}
	}
}

func ExampleTitledRule() {
	fmt.Println(TitledRule(24, "─", "calc-mod"))
	// Output: ───────────── calc-mod ─
}
