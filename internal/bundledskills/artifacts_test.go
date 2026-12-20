package bundledskills

import (
	"io/fs"
	"strings"
	"testing"
)

// design-sync's converter scripts are Claude Code 2.1.351's (D347-44:
// the 2.1.347 fixes that keep every font, component and doc and no
// longer crop toasts and dialogs); its texts are the last claude.ai/design
// flow Claude Code shipped (2.1.348), adapted to the local design store.
// 2.1.349 and later publish to Design System artifacts on claude.ai,
// which sxh does not have (D349-52, n.a.).
func TestDesignSyncIsClaudeCode351(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		b, err := fs.ReadFile(DesignSyncFiles(), name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for name, want := range map[string]string{
		// fonts: a font file named twice keeps one name; dead rules dropped.
		"package-build.mjs": "Font files first, so that they keep their names and no sheet's font is overwritten.",
		// components: names in doubt are kept when typed as components.
		"lib/dts.mjs": "export function isTypedAsComponent(",
		// docs, css and the compare harness's crop of toasts and dialogs.
		"lib/docs.mjs":          "function pastBraces(text, from)",
		"lib/css.mjs":           "@ds-font-face-moved",
		"storybook/compare.mjs": "async function showsPortal()",
		"package-validate.mjs":  "!txt.includes('@ds-font-face-moved')",
	} {
		if !strings.Contains(read(name), want) {
			t.Errorf("%s: no %q (not the 2.1.351 copy)", name, want)
		}
	}
	build := read("package-build.mjs")
	if strings.Contains(build, "an artifact doesn't take files") || strings.Contains(build, "claude.ai/design doesn't take files") {
		t.Error("package-build.mjs: the size message names claude.ai, not the upload to the design store")
	}
	if !strings.Contains(build, "the upload rejects files over ${MAX / 1024 / 1024} MB. Slim it NOW (before grading).") {
		t.Error("package-build.mjs: the adapted size message is missing")
	}
	for _, name := range []string{"SKILL.md", "storybook/SKILL.md", "non-storybook/SKILL.md"} {
		if s := read(name); strings.Contains(s, "Design System artifact") || strings.Contains(s, "https://claude.ai/design/p/") {
			t.Errorf("%s: names claude.ai's design targets", name)
		}
	}
}
